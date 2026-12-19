package provider

import (
	"context"
	"fmt"
	"sync"

	"github.com/YoussTech-Gn/unknownsend/internal/dispatch"
)

// outbound is the recipient and text for one dispatch order.
type outbound struct {
	to   string
	body string
}

// Sender implements dispatch.Sender. The recipient is stored before Send,
// because the dispatch interface names only the reference and the order.
type Sender struct {
	client *Client
	mu     sync.Mutex
	ready  map[string]outbound
}

// NewSender wraps client as a dispatch sender.
func NewSender(client *Client) *Sender {
	return &Sender{client: client, ready: map[string]outbound{}}
}

// Prepare records the recipient and text for order. Send reads that record.
func (s *Sender) Prepare(order, to, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ready[order] = outbound{to: to, body: body}
}

// Send posts the prepared text. A transport error leaves the outcome to dispatch,
// which records it as unknown.
func (s *Sender) Send(reference, order string) (dispatch.Status, string, error) {
	s.mu.Lock()
	msg, ok := s.ready[order]
	s.mu.Unlock()
	if !ok {
		return dispatch.Failed, "", fmt.Errorf("no prepared message for order %s", order)
	}
	id, err := s.client.SendText(context.Background(), msg.to, msg.body)
	if err != nil {
		return "", "", err
	}
	return dispatch.Accepted, "provider message " + id + " reference " + reference, nil
}
