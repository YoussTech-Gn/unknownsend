package webhook

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
)

// Starter starts the workflow for one inbound message. Start is called once
// for a given message id.
type Starter interface {
	Start(ctx context.Context, messageID string) error
}

// Handler verifies the provider signature and drops a repeated inbound message.
type Handler struct {
	secret      []byte
	verifyToken []byte
	starter     Starter
	log         *slog.Logger

	mu   sync.Mutex
	seen map[string]struct{}
}

// Option configures a Handler.
type Option func(*Handler)

// WithVerifyToken answers the provider's GET verification request when its
// hub.verify_token equals token. Without this option every GET is refused, so
// the endpoint cannot be registered with the provider. The token is never logged.
func WithVerifyToken(token string) Option {
	return func(h *Handler) {
		h.verifyToken = []byte(token)
	}
}

// New returns a handler. secret is the app secret. It is never logged.
func New(secret string, starter Starter, log *slog.Logger, options ...Option) (*Handler, error) {
	if secret == "" {
		return nil, errors.New("webhook app secret is empty")
	}
	if starter == nil {
		return nil, errors.New("webhook starter is missing")
	}
	if log == nil {
		log = slog.Default()
	}
	h := &Handler{
		secret:  []byte(secret),
		starter: starter,
		log:     log,
		seen:    make(map[string]struct{}),
	}
	for _, option := range options {
		option(h)
	}
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && len(h.verifyToken) > 0 {
		h.verify(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.log.Error("webhook body could not be read")
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if !validSignature(h.secret, body, r.Header.Get(signatureHeader)) {
		h.log.Info("webhook signature rejected")
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	ids, err := messageIDs(body)
	if err != nil {
		h.log.Info("webhook payload rejected")
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	for _, id := range ids {
		if !h.claim(id) {
			h.log.Info("duplicate inbound message", "message_id", id)
			continue
		}
		if err := h.starter.Start(r.Context(), id); err != nil {
			h.release(id)
			h.log.Error("workflow start failed", "message_id", id)
			http.Error(w, "workflow start failed", http.StatusInternalServerError)
			return
		}
		h.log.Info("workflow started", "message_id", id)
	}
	w.WriteHeader(http.StatusOK)
}

// verify answers the provider's endpoint check: hub.mode is "subscribe" and
// hub.verify_token matches, so the challenge is echoed with HTTP 200. Anything
// else is refused with a status other than 200, which the provider reads as an
// unverified endpoint.
func (h *Handler) verify(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	token := []byte(query.Get("hub.verify_token"))
	challenge := query.Get("hub.challenge")
	if query.Get("hub.mode") != "subscribe" || subtle.ConstantTimeCompare(token, h.verifyToken) != 1 {
		h.log.Info("webhook verification rejected")
		http.Error(w, "verification failed", http.StatusForbidden)
		return
	}
	if challenge == "" {
		h.log.Info("webhook verification has no challenge")
		http.Error(w, "missing challenge", http.StatusBadRequest)
		return
	}
	h.log.Info("webhook verified")
	// The challenge is caller text: serve it as plain text that a browser
	// will not reinterpret as HTML.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, challenge)
}

func (h *Handler) claim(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.seen[id]; ok {
		return false
	}
	h.seen[id] = struct{}{}
	return true
}

func (h *Handler) release(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.seen, id)
}

type payload struct {
	Entry []struct {
		Changes []struct {
			Value struct {
				Messages []struct {
					ID string `json:"id"`
				} `json:"messages"`
			} `json:"value"`
		} `json:"changes"`
	} `json:"entry"`
}

func messageIDs(body []byte) ([]string, error) {
	var parsed payload
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	var ids []string
	seen := make(map[string]struct{})
	for _, entry := range parsed.Entry {
		for _, change := range entry.Changes {
			for _, message := range change.Value.Messages {
				if message.ID == "" {
					return nil, errors.New("inbound message has no id")
				}
				if _, ok := seen[message.ID]; ok {
					continue
				}
				seen[message.ID] = struct{}{}
				ids = append(ids, message.ID)
			}
		}
	}
	return ids, nil
}
