package webhook

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testVerifyToken = "verify-token-value"

func verifyRequest(mode, token, challenge string) *http.Request {
	query := url.Values{}
	query.Set("hub.mode", mode)
	query.Set("hub.verify_token", token)
	query.Set("hub.challenge", challenge)
	return httptest.NewRequest(http.MethodGet, "/webhook?"+query.Encode(), nil)
}

func verifyingHandler(t *testing.T, logs *bytes.Buffer) (*Handler, *recordingStarter) {
	t.Helper()
	starter := &recordingStarter{}
	handler, err := New(testSecret, starter, slog.New(slog.NewTextHandler(logs, nil)),
		WithVerifyToken(testVerifyToken))
	if err != nil {
		t.Fatal(err)
	}
	return handler, starter
}

func TestMatchingVerifyTokenEchoesTheChallenge(t *testing.T) {
	var logs bytes.Buffer
	handler, starter := verifyingHandler(t, &logs)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, verifyRequest("subscribe", testVerifyToken, "1158201444"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if rec.Body.String() != "1158201444" {
		t.Fatalf("body %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("content type %q", got)
	}
	if starter.calls != 0 {
		t.Fatalf("verification started %d workflows", starter.calls)
	}
	if strings.Contains(logs.String(), testVerifyToken) {
		t.Fatal("the verify token was logged")
	}
}

func TestVerificationIsRefusedWithoutAMatch(t *testing.T) {
	cases := map[string]*http.Request{
		"wrong token":     verifyRequest("subscribe", "other-token", "42"),
		"empty token":     verifyRequest("subscribe", "", "42"),
		"token prefix":    verifyRequest("subscribe", testVerifyToken[:5], "42"),
		"wrong mode":      verifyRequest("unsubscribe", testVerifyToken, "42"),
		"no query at all": httptest.NewRequest(http.MethodGet, "/webhook", nil),
	}
	for name, req := range cases {
		var logs bytes.Buffer
		handler, _ := verifyingHandler(t, &logs)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("%s: answered 200", name)
		}
		if strings.Contains(rec.Body.String(), "42") {
			t.Fatalf("%s: echoed the challenge", name)
		}
		if strings.Contains(logs.String(), testVerifyToken) {
			t.Fatalf("%s: the verify token was logged", name)
		}
	}
}

func TestMatchingTokenWithoutChallengeIsRefused(t *testing.T) {
	var logs bytes.Buffer
	handler, _ := verifyingHandler(t, &logs)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, verifyRequest("subscribe", testVerifyToken, ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestWithoutAVerifyTokenGetIsNotAllowed(t *testing.T) {
	handler, err := New(testSecret, &recordingStarter{}, slog.New(slog.NewTextHandler(ioDiscard{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, verifyRequest("subscribe", "", "42"))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestVerifyTokenDoesNotWeakenSignedPosts(t *testing.T) {
	var logs bytes.Buffer
	handler, starter := verifyingHandler(t, &logs)
	body := inboundBody("wamid.1", messageText)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(body, "other-secret"))
	if rec.Code != http.StatusUnauthorized || starter.calls != 0 {
		t.Fatalf("status %d, starts %d", rec.Code, starter.calls)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK || len(starter.started()) != 1 {
		t.Fatalf("status %d, started %v", rec.Code, starter.started())
	}
}
