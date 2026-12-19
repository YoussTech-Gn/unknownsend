package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const testSecret = "app-secret-value"
const messageText = "two bags of rice please"

type recordingStarter struct {
	mu    sync.Mutex
	ids   []string
	fail  bool
	calls int
}

func (s *recordingStarter) Start(_ context.Context, messageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.fail {
		return errors.New("start failed")
	}
	s.ids = append(s.ids, messageID)
	return nil
}

func (s *recordingStarter) started() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.ids))
	copy(out, s.ids)
	return out
}

func signedRequest(body []byte, secret string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	mac := hmac.New(sha256.New, []byte(secret))
	if _, err := mac.Write(body); err != nil {
		panic(err)
	}
	req.Header.Set(signatureHeader, signaturePrefix+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func inboundBody(id, text string) []byte {
	payload := map[string]any{
		"entry": []any{
			map[string]any{
				"changes": []any{
					map[string]any{
						"value": map[string]any{
							"messages": []any{
								map[string]any{
									"id":   id,
									"text": map[string]any{"body": text},
								},
							},
						},
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	return body
}

func TestValidSignatureStartsOneWorkflow(t *testing.T) {
	starter := &recordingStarter{}
	handler, err := New(testSecret, starter, slog.New(slog.NewTextHandler(ioDiscard{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	body := inboundBody("wamid.1", messageText)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := starter.started(); len(got) != 1 || got[0] != "wamid.1" {
		t.Fatalf("started %v", got)
	}
}

func TestInvalidSignatureStartsNothing(t *testing.T) {
	starter := &recordingStarter{}
	handler, err := New(testSecret, starter, slog.New(slog.NewTextHandler(ioDiscard{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	body := inboundBody("wamid.1", messageText)
	req := signedRequest(body, "other-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
	if starter.calls != 0 {
		t.Fatalf("starter called %d times", starter.calls)
	}
}

func TestSameMessageDeliveredFiveTimesStartsOneWorkflow(t *testing.T) {
	starter := &recordingStarter{}
	handler, err := New(testSecret, starter, slog.New(slog.NewTextHandler(ioDiscard{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	body := inboundBody("wamid.repeat", messageText)
	for i := 0; i < 5; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, signedRequest(body, testSecret))
		if rec.Code != http.StatusOK {
			t.Fatalf("delivery %d status %d", i+1, rec.Code)
		}
	}
	if got := starter.started(); len(got) != 1 || got[0] != "wamid.repeat" {
		t.Fatalf("started %v", got)
	}
}

func TestLogsOmitSecretAndMessageBody(t *testing.T) {
	var logs bytes.Buffer
	starter := &recordingStarter{}
	handler, err := New(testSecret, starter, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	body := inboundBody("wamid.log", messageText)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	logged := logs.String()
	if strings.Contains(logged, testSecret) {
		t.Fatal("log contains the app secret")
	}
	if strings.Contains(logged, messageText) {
		t.Fatal("log contains the message body")
	}
	if !strings.Contains(logged, "wamid.log") {
		t.Fatal("log should name the message id")
	}
}

func TestFailedStartCanBeRetried(t *testing.T) {
	starter := &recordingStarter{fail: true}
	handler, err := New(testSecret, starter, slog.New(slog.NewTextHandler(ioDiscard{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	body := inboundBody("wamid.retry", messageText)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	starter.fail = false
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("retry status %d", rec.Code)
	}
	if got := starter.started(); len(got) != 1 {
		t.Fatalf("started %v", got)
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }
