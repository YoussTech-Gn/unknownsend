// Package app wires the webhook, workflow store, inventory client and dispatch
// into one process.
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/YoussTech-Gn/unknownsend/internal/dispatch"
	"github.com/YoussTech-Gn/unknownsend/internal/inventory"
	"github.com/YoussTech-Gn/unknownsend/internal/provider"
	"github.com/YoussTech-Gn/unknownsend/internal/webhook"
	"github.com/YoussTech-Gn/unknownsend/internal/workflow"
)

type bodyKey struct{}

// errNotOrder marks a message whose text is not a valid order.
var errNotOrder = errors.New("message is not an order")

// App is one running service.
type App struct {
	cfg       Config
	workflows *workflow.Store
	inventory *inventory.Client
	dispatch  *dispatch.Store
	sender    *provider.Sender
	hook      *webhook.Handler
	log       *slog.Logger
}

// Open connects the stores and builds the HTTP handler.
func Open(ctx context.Context, cfg Config, log *slog.Logger) (*App, error) {
	if log == nil {
		log = slog.Default()
	}
	workflows, err := workflow.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	inv, err := inventory.New(cfg.InventoryURL, nil)
	if err != nil {
		_ = workflows.Close()
		return nil, err
	}
	client, err := provider.New(cfg.ProviderURL, cfg.ProviderToken, cfg.ProviderPhone, nil)
	if err != nil {
		_ = workflows.Close()
		return nil, err
	}
	attempts, err := dispatch.Open(cfg.DispatchPath)
	if err != nil {
		_ = workflows.Close()
		return nil, err
	}
	app := &App{
		cfg:       cfg,
		workflows: workflows,
		inventory: inv,
		dispatch:  attempts,
		sender:    provider.NewSender(client),
		log:       log,
	}
	var options []webhook.Option
	if cfg.VerifyToken != "" {
		options = append(options, webhook.WithVerifyToken(cfg.VerifyToken))
	}
	hook, err := webhook.New(cfg.AppSecret, app, log, options...)
	if err != nil {
		_ = workflows.Close()
		return nil, err
	}
	app.hook = hook
	return app, nil
}

// Close releases the workflow database.
func (a *App) Close() error {
	return a.workflows.Close()
}

// Handler serves POST /webhook, and GET /webhook when a verify token is set.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/webhook", http.HandlerFunc(a.serveWebhook))
	return mux
}

func (a *App) serveWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), bodyKey{}, body))
	a.hook.ServeHTTP(w, r)
}

// Start runs one inbound message: persist the workflow, place the order, send the reply.
func (a *App) Start(ctx context.Context, messageID string) error {
	body, _ := ctx.Value(bodyKey{}).([]byte)
	inbound, err := parseInbound(body, messageID)
	if errors.Is(err, errNotOrder) {
		// Text that is not an order is not an error the provider can fix by
		// sending it again, so it is acknowledged and ignored.
		a.log.Info("message is not an order", "message_id", messageID)
		return nil
	}
	if err != nil {
		return err
	}
	if err := a.workflows.Start(ctx, messageID); err != nil {
		return err
	}
	current, err := a.workflows.Get(ctx, messageID)
	if err != nil {
		return err
	}
	switch current.State {
	case workflow.Done:
		// A redelivery of a message that is already handled.
		return nil
	case workflow.Received:
		if err := a.workflows.Transition(ctx, messageID, workflow.InProgress); err != nil {
			return err
		}
	case workflow.InProgress:
		// An earlier attempt stopped part way. The order key and the saved
		// send reference make each remaining step safe to repeat.
	}
	result, err := a.inventory.PlaceOrder(ctx, messageID, inbound.item, int64(inbound.quantity))
	if err != nil {
		return err
	}
	// A refused order was not recorded. Telling the customer it was received
	// would be false, so no reply is sent.
	if result.Outcome == inventory.Received {
		order := messageID
		a.sender.Prepare(order, inbound.from, Reply)
		if _, err := a.dispatch.Send(order, a.sender); err != nil {
			return err
		}
	}
	if err := a.workflows.Transition(ctx, messageID, workflow.Done); err != nil {
		return err
	}
	a.log.Info("order handled", "message_id", messageID, "outcome", string(result.Outcome))
	return nil
}

type inboundMessage struct {
	from     string
	item     int64
	quantity int
}

func parseInbound(body []byte, messageID string) (inboundMessage, error) {
	var parsed struct {
		Entry []struct {
			Changes []struct {
				Value struct {
					Messages []struct {
						ID   string `json:"id"`
						From string `json:"from"`
						Text struct {
							Body string `json:"body"`
						} `json:"text"`
					} `json:"messages"`
				} `json:"value"`
			} `json:"changes"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return inboundMessage{}, err
	}
	for _, entry := range parsed.Entry {
		for _, change := range entry.Changes {
			for _, message := range change.Value.Messages {
				if message.ID != messageID {
					continue
				}
				item, quantity, err := parseOrder(message.Text.Body)
				if err != nil {
					return inboundMessage{}, err
				}
				if message.From == "" {
					return inboundMessage{}, fmt.Errorf("inbound message %s has no sender", messageID)
				}
				return inboundMessage{from: message.From, item: item, quantity: quantity}, nil
			}
		}
	}
	return inboundMessage{}, fmt.Errorf("inbound message %s is not in the webhook body", messageID)
}

// parseOrder reads "order <item> <quantity>". Item is the integer id in the
// SaleFacts contract.
func parseOrder(text string) (int64, int, error) {
	fields := strings.Fields(text)
	if len(fields) != 3 || fields[0] != "order" {
		return 0, 0, fmt.Errorf("%w: text must be: order <item> <quantity>", errNotOrder)
	}
	item, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || item < 0 {
		return 0, 0, fmt.Errorf("%w: item is not a non-negative integer", errNotOrder)
	}
	quantity, err := strconv.Atoi(fields[2])
	if err != nil || quantity < 1 {
		return 0, 0, fmt.Errorf("%w: quantity is not a positive integer", errNotOrder)
	}
	return item, quantity, nil
}
