package staffview

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoussTech-Gn/unknownsend/internal/dispatch"
)

type countingSender struct {
	calls    int
	err      error
	status   dispatch.Status
	evidence string
}

func (s *countingSender) Send(reference, order string) (dispatch.Status, string, error) {
	s.calls++
	if s.err != nil {
		return "", "", s.err
	}
	return s.status, s.evidence, nil
}

func openBoth(t *testing.T) (string, *dispatch.Store, *Handler) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "attempts.json")
	store, err := dispatch.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, store, handler
}

func sendUnknown(t *testing.T, store *dispatch.Store, order, evidence string) (dispatch.Attempt, *countingSender) {
	t.Helper()
	sender := &countingSender{err: errors.New(evidence)}
	attempt, err := store.Send(order, sender)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Status != dispatch.Unknown || attempt.Evidence != evidence {
		t.Fatalf("attempt %+v", attempt)
	}
	if sender.calls != 1 {
		t.Fatalf("sender calls %d", sender.calls)
	}
	return attempt, sender
}

func getPage(t *testing.T, h http.Handler, rawURL string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, rawURL, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Code, string(body)
}

func postDecision(t *testing.T, h http.Handler, reference, decision string) (int, string, string) {
	t.Helper()
	form := url.Values{}
	form.Set("reference", reference)
	form.Set("decision", decision)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Code, string(body), rec.Header().Get("Location")
}

func storedIDs(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	return len(raw)
}

func elementText(t *testing.T, body, class string) string {
	t.Helper()
	needle := `class="` + class + `">`
	i := strings.Index(body, needle)
	if i < 0 {
		t.Fatalf("page has no %s: %s", class, body)
	}
	rest := body[i+len(needle):]
	j := strings.Index(rest, "<")
	if j < 0 {
		t.Fatalf("page element %s is unclosed: %s", class, body)
	}
	return rest[:j]
}

func TestUncertainAttemptShowsOrderEvidenceAndUnknownOutcome(t *testing.T) {
	path, store, handler := openBoth(t)
	const order = "order-44"
	const evidence = "timeout after write"
	attempt, sender := sendUnknown(t, store, order, evidence)

	code, body := getPage(t, handler, "/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if got := elementText(t, body, "outcome"); got != "unknown" {
		t.Fatalf("outcome %q", got)
	}
	if got := elementText(t, body, "evidence"); got != evidence {
		t.Fatalf("evidence %q", got)
	}
	for _, want := range []string{
		order,
		attempt.Reference,
		"confirmed delivered",
		"confirmed not delivered",
		"<main",
		"<h1",
		"<fieldset",
		"<legend",
		`method="post"`,
		`type="submit"`,
		`lang="en"`,
		"background: #ffffff",
		"color: #1a1a1a",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(body), "failed") {
		t.Fatalf("unknown outcome rendered as failed: %s", body)
	}
	if strings.Contains(strings.ToLower(body), "demo") {
		t.Fatalf("stored attempt labelled as demo data: %s", body)
	}
	if strings.Contains(body, `tabindex="-1"`) || strings.Contains(body, "onclick") {
		t.Fatal("a control is not keyboard reachable")
	}
	if strings.Count(body, "<form") != 1 || strings.Count(body, "<button") != 2 {
		t.Fatalf("want one form and two decision buttons, page: %s", body)
	}
	if !strings.Contains(body, `value="confirmed delivered"`) || !strings.Contains(body, `value="confirmed not delivered"`) {
		t.Fatalf("decision values missing: %s", body)
	}
	if strings.Contains(body, `value="resend"`) {
		t.Fatalf("page has a resend control: %s", body)
	}
	if sender.calls != 1 || storedIDs(t, path) != 1 {
		t.Fatalf("listing sent or added an attempt, calls %d ids %d", sender.calls, storedIDs(t, path))
	}
	got, err := store.Get(attempt.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got != attempt {
		t.Fatalf("listing changed the attempt from %+v to %+v", attempt, got)
	}
}

func TestDecisionRecordsTheOutcomeAndDoesNotSend(t *testing.T) {
	tests := []struct {
		decision string
		status   dispatch.Status
	}{
		{decision: "confirmed delivered", status: dispatch.Delivered},
		{decision: "confirmed not delivered", status: dispatch.Failed},
	}
	for _, tt := range tests {
		t.Run(tt.decision, func(t *testing.T) {
			path, store, handler := openBoth(t)
			const order = "order-45"
			attempt, sender := sendUnknown(t, store, order, "timeout after write")

			code, body, location := postDecision(t, handler, attempt.Reference, tt.decision)
			if code != http.StatusSeeOther {
				t.Fatalf("status %d body %s", code, body)
			}
			wantLocation := "/?recorded=" + url.QueryEscape(tt.decision)
			if location != wantLocation {
				t.Fatalf("location %q, want %q", location, wantLocation)
			}
			got, err := store.Get(attempt.Reference)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != tt.status || got.Evidence != tt.decision || got.Order != order {
				t.Fatalf("stored %+v", got)
			}
			if sender.calls != 1 || storedIDs(t, path) != 1 {
				t.Fatalf("decision sent or added an attempt, calls %d ids %d", sender.calls, storedIDs(t, path))
			}

			again, err := store.Send(order, sender)
			if err != nil {
				t.Fatal(err)
			}
			if again.Reference != attempt.Reference || again.Status != tt.status || sender.calls != 1 {
				t.Fatalf("send after decision: %+v calls %d", again, sender.calls)
			}

			followCode, follow := getPage(t, handler, location)
			if followCode != http.StatusOK {
				t.Fatalf("follow status %d", followCode)
			}
			if strings.Contains(strings.ToLower(follow), "failed") {
				t.Fatalf("page shows failed after the decision: %s", follow)
			}
			if !strings.Contains(follow, "Decision recorded: "+tt.decision) {
				t.Fatalf("notice missing: %s", follow)
			}
			if strings.Contains(follow, order) || strings.Contains(follow, attempt.Reference) {
				t.Fatalf("decided attempt still listed: %s", follow)
			}
			if !strings.Contains(follow, "No uncertain attempts.") {
				t.Fatalf("empty list missing: %s", follow)
			}

			againCode, againBody, _ := postDecision(t, handler, attempt.Reference, tt.decision)
			if againCode != http.StatusConflict || !strings.Contains(againBody, "no longer uncertain") {
				t.Fatalf("repeat decision status %d body %s", againCode, againBody)
			}
			if strings.Contains(strings.ToLower(againBody), "failed") {
				t.Fatalf("repeat page shows failed: %s", againBody)
			}
			if sender.calls != 1 {
				t.Fatalf("repeat decision sent, calls %d", sender.calls)
			}
			still, err := store.Get(attempt.Reference)
			if err != nil {
				t.Fatal(err)
			}
			if still != got {
				t.Fatalf("repeat decision changed %+v into %+v", got, still)
			}
		})
	}
}

func TestOtherDecisionsDoNotChangeTheAttempt(t *testing.T) {
	path, store, handler := openBoth(t)
	attempt, sender := sendUnknown(t, store, "order-46", "timeout after write")

	for _, decision := range []string{"resend", "failed", "delivered", ""} {
		code, body, location := postDecision(t, handler, attempt.Reference, decision)
		if code != http.StatusBadRequest {
			t.Fatalf("decision %q status %d body %s", decision, code, body)
		}
		if location != "" {
			t.Fatalf("decision %q redirected to %s", decision, location)
		}
		if !strings.Contains(body, "not one staff can record") {
			t.Fatalf("decision %q body %s", decision, body)
		}
		if elementText(t, body, "outcome") != "unknown" {
			t.Fatalf("decision %q changed the outcome in %s", decision, body)
		}
		if strings.Contains(strings.ToLower(body), "failed") {
			t.Fatalf("decision %q rendered failed: %s", decision, body)
		}
	}
	got, err := store.Get(attempt.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got != attempt || sender.calls != 1 || storedIDs(t, path) != 1 {
		t.Fatalf("attempt changed to %+v, calls %d, ids %d", got, sender.calls, storedIDs(t, path))
	}
}

func TestKnownAttemptsAreNotListedAndCannotBeDecidedHere(t *testing.T) {
	_, store, handler := openBoth(t)
	pending, err := store.Begin("order-pending")
	if err != nil {
		t.Fatal(err)
	}
	sender := &countingSender{status: dispatch.Accepted, evidence: "provider receipt"}
	accepted, err := store.Send("order-accepted", sender)
	if err != nil {
		t.Fatal(err)
	}
	unknown, _ := sendUnknown(t, store, "order-unknown", "timeout after write")

	_, body := getPage(t, handler, "/")
	if !strings.Contains(body, unknown.Order) || !strings.Contains(body, unknown.Reference) {
		t.Fatalf("unknown attempt missing: %s", body)
	}
	if strings.Contains(body, pending.Order) || strings.Contains(body, pending.Reference) || strings.Contains(body, accepted.Order) || strings.Contains(body, accepted.Reference) {
		t.Fatalf("known attempt listed: %s", body)
	}
	if strings.Count(body, "<form") != 1 {
		t.Fatalf("want one decision form, page: %s", body)
	}

	code, decisionBody, _ := postDecision(t, handler, pending.Reference, "confirmed delivered")
	if code != http.StatusConflict || !strings.Contains(decisionBody, "no longer uncertain") {
		t.Fatalf("pending decision status %d body %s", code, decisionBody)
	}
	got, err := store.Get(pending.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got != pending {
		t.Fatalf("pending changed to %+v", got)
	}
	if sender.calls != 1 {
		t.Fatalf("sender calls %d", sender.calls)
	}
}

func TestUnreadableStoreIsNotShownAsEmpty(t *testing.T) {
	path, _, handler := openBoth(t)
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, body := getPage(t, handler, "/")
	if code != http.StatusInternalServerError {
		t.Fatalf("status %d", code)
	}
	if !strings.Contains(body, "could not be read") {
		t.Fatalf("body %s", body)
	}
	if strings.Contains(body, "No uncertain attempts.") {
		t.Fatalf("unreadable store shown as an empty list: %s", body)
	}
}

func TestEvidenceIsEscapedAndAFailedWordStaysEvidence(t *testing.T) {
	_, store, handler := openBoth(t)
	scriptAttempt, _ := sendUnknown(t, store, "order-script", `<script>alert("x")</script>`)
	wordAttempt, _ := sendUnknown(t, store, "order-word", "provider said failed")

	_, body := getPage(t, handler, "/")
	if strings.Contains(body, "<script") || strings.Contains(body, `alert("x")`) {
		t.Fatalf("evidence inserted as HTML: %s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("evidence not escaped: %s", body)
	}
	if strings.Count(body, `class="outcome">unknown<`) != 2 {
		t.Fatalf("outcomes: %s", body)
	}
	if !strings.Contains(body, scriptAttempt.Order) || !strings.Contains(body, wordAttempt.Order) {
		t.Fatalf("orders missing: %s", body)
	}
	if !strings.Contains(body, "provider said failed") {
		t.Fatalf("evidence text missing: %s", body)
	}
}

func TestEmptyEvidenceIsShownAsNoneRecorded(t *testing.T) {
	_, store, handler := openBoth(t)
	attempt, err := store.Begin("order-no-evidence")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(attempt.Reference, dispatch.Unknown, ""); err != nil {
		t.Fatal(err)
	}
	_, body := getPage(t, handler, "/")
	if got := elementText(t, body, "outcome"); got != "unknown" {
		t.Fatalf("outcome %q", got)
	}
	if got := elementText(t, body, "evidence"); got != "No evidence was recorded." {
		t.Fatalf("evidence %q", got)
	}
	if strings.Contains(strings.ToLower(body), "failed") {
		t.Fatalf("empty evidence rendered as failed: %s", body)
	}
}

func TestOneDecisionLeavesTheOtherAttempt(t *testing.T) {
	_, store, handler := openBoth(t)
	first, sender := sendUnknown(t, store, "order-a", "timeout after write")
	second, other := sendUnknown(t, store, "order-b", "no response")

	_, body := getPage(t, handler, "/")
	if strings.Index(body, "order-a") < 0 || strings.Index(body, "order-b") < 0 || strings.Index(body, "order-a") > strings.Index(body, "order-b") {
		t.Fatalf("attempts not ordered by order reference: %s", body)
	}

	code, _, _ := postDecision(t, handler, second.Reference, "confirmed delivered")
	if code != http.StatusSeeOther {
		t.Fatalf("status %d", code)
	}
	_, body = getPage(t, handler, "/")
	if strings.Contains(body, second.Order) || strings.Contains(body, second.Reference) {
		t.Fatalf("decided attempt still listed: %s", body)
	}
	if elementText(t, body, "outcome") != "unknown" || elementText(t, body, "evidence") != "timeout after write" {
		t.Fatalf("remaining attempt: %s", body)
	}
	if !strings.Contains(body, first.Order) || !strings.Contains(body, first.Reference) {
		t.Fatalf("remaining attempt missing: %s", body)
	}
	if sender.calls != 1 || other.calls != 1 {
		t.Fatalf("calls %d and %d", sender.calls, other.calls)
	}
}

func TestIgnoredRecordedQueryAndDisallowedMethod(t *testing.T) {
	path, store, handler := openBoth(t)
	attempt, sender := sendUnknown(t, store, "order-47", "timeout after write")

	code, body := getPage(t, handler, "/?recorded="+url.QueryEscape("<script>alert(1)</script>"))
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "alert(1)") || strings.Contains(body, "Decision recorded:") {
		t.Fatalf("query rendered: %s", body)
	}
	if elementText(t, body, "outcome") != "unknown" {
		t.Fatalf("outcome changed: %s", body)
	}

	req := httptest.NewRequest(http.MethodPut, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	putBody, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(string(putBody), "Method not allowed.") {
		t.Fatalf("put status %d body %s", rec.Code, putBody)
	}
	got, err := store.Get(attempt.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got != attempt || sender.calls != 1 || storedIDs(t, path) != 1 {
		t.Fatalf("method changed the store: %+v calls %d ids %d", got, sender.calls, storedIDs(t, path))
	}
}

func TestEmptyListAndMissingPath(t *testing.T) {
	_, _, handler := openBoth(t)
	code, body := getPage(t, handler, "/")
	if code != http.StatusOK || !strings.Contains(body, "No uncertain attempts.") {
		t.Fatalf("status %d body %s", code, body)
	}
	if strings.Contains(body, "<form") || strings.Contains(strings.ToLower(body), "demo") {
		t.Fatalf("empty page: %s", body)
	}
	if _, err := New(""); err == nil {
		t.Fatal("empty path was accepted")
	}
}
