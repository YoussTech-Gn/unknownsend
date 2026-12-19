package dispatch

import (
	"errors"
	"path/filepath"
	"testing"
)

type recordingSender struct {
	store      *Store
	calls      int
	sawStored  bool
	status     Status
	err        error
	references []string
}

func (s *recordingSender) Send(reference, order string) (Status, string, error) {
	s.calls++
	s.references = append(s.references, reference)
	attempt, err := s.store.Get(reference)
	if err == nil && attempt.Status == Pending && attempt.Order == order {
		s.sawStored = true
	}
	if s.err != nil {
		return "", "", s.err
	}
	return s.status, "provider receipt", nil
}

func openStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "attempts.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestReferenceIsStoredBeforeTheNetworkCall(t *testing.T) {
	store := openStore(t)
	sender := &recordingSender{store: store, status: Accepted}
	attempt, err := store.Send("order-1", sender)
	if err != nil {
		t.Fatal(err)
	}
	if !sender.sawStored {
		t.Fatal("network call ran before the dispatch reference was stored")
	}
	if attempt.Status != Accepted {
		t.Fatalf("status %s", attempt.Status)
	}
	if attempt.Reference == "" {
		t.Fatal("missing reference")
	}
}

func TestUncertainSendBecomesUnknownAndIsNotResent(t *testing.T) {
	store := openStore(t)
	sender := &recordingSender{store: store, err: errors.New("timeout after write")}
	attempt, err := store.Send("order-2", sender)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Status != Unknown {
		t.Fatalf("status %s, want unknown", attempt.Status)
	}
	if err := store.Transition(attempt.Reference, Pending, "retry"); err == nil {
		t.Fatal("unknown attempt moved back to pending")
	}
	again, err := store.Get(attempt.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != Unknown {
		t.Fatalf("status changed to %s", again.Status)
	}
	if sender.calls != 1 {
		t.Fatalf("sender called %d times", sender.calls)
	}
	resent, err := store.Send("order-2", sender)
	if err != nil {
		t.Fatal(err)
	}
	if resent.Reference != attempt.Reference || resent.Status != Unknown {
		t.Fatalf("resend returned %+v", resent)
	}
	if sender.calls != 1 {
		t.Fatalf("uncertain attempt was sent again, calls %d", sender.calls)
	}
}

func TestIllegalTransitionIsRejected(t *testing.T) {
	store := openStore(t)
	attempt, err := store.Begin("order-3")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(attempt.Reference, Delivered, "skipped acceptance"); err == nil {
		t.Fatal("pending -> delivered should be rejected")
	}
	got, err := store.Get(attempt.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Pending {
		t.Fatalf("status changed to %s", got.Status)
	}
}

func TestStoredAttemptSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "attempts.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := store.Begin("order-4")
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.Get(attempt.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Pending || got.Order != "order-4" {
		t.Fatalf("reopened attempt %+v", got)
	}
}

func TestAllowedPathReachesDelivered(t *testing.T) {
	store := openStore(t)
	sender := &recordingSender{store: store, status: Accepted}
	attempt, err := store.Send("order-5", sender)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(attempt.Reference, Delivered, "delivery receipt"); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(attempt.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Delivered {
		t.Fatalf("status %s", got.Status)
	}
}
