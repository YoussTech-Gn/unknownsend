package webhook

import (
	"context"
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
	secret  []byte
	starter Starter
	log     *slog.Logger

	mu   sync.Mutex
	seen map[string]struct{}
}

// New returns a handler. secret is the app secret. It is never logged.
func New(secret string, starter Starter, log *slog.Logger) (*Handler, error) {
	if secret == "" {
		return nil, errors.New("webhook app secret is empty")
	}
	if starter == nil {
		return nil, errors.New("webhook starter is missing")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Handler{
		secret:  []byte(secret),
		starter: starter,
		log:     log,
		seen:    make(map[string]struct{}),
	}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
