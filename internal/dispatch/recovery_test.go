package dispatch

import (
	"os"
	"testing"
)

// A pending attempt found after a restart may have reached the provider. It
// must show up as unknown, never be sent again on its own, and still be
// resolvable by the provider's callback.

func TestPendingLeftByACrashIsUnknownAfterRestart(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	p.dieAfterTaking = true
	untilCrash(t, func() {
		if _, err := openAt(t, path).Send("order-stale", p); err != nil {
			t.Fatal(err)
		}
	})
	if got := onlyAttempt(t, path, "order-stale"); got.Status != Pending {
		t.Fatalf("setup: the crash left %+v", got)
	}

	got := mustSend(t, openAt(t, path), "order-stale", p)
	if got.Status != Unknown || got.Evidence != staleEvidence {
		t.Fatalf("after restart %+v, want unknown with the stale evidence", got)
	}
	if stored := mustGet(t, openAt(t, path), got.Reference); stored != got {
		t.Fatalf("unknown was not stored: %+v", stored)
	}
	if n := p.count("order-stale"); n != 1 {
		t.Fatalf("provider took %d messages, want 1", n)
	}
}

func TestPendingLeftBeforeTheNetworkCallIsUnknownAndNotSent(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	attempt, err := openAt(t, path).Begin("order-never-called")
	if err != nil {
		t.Fatal(err)
	}
	got := mustSend(t, openAt(t, path), "order-never-called", p)
	if got.Reference != attempt.Reference || got.Status != Unknown {
		t.Fatalf("got %+v", got)
	}
	// Nobody can tell this case from the one above, so staff decide.
	if n := p.count("order-never-called"); n != 0 {
		t.Fatalf("provider took %d messages, want 0", n)
	}
}

func TestDeliveredCallbackResolvesAnAttemptWhoseReceiptWasLost(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	p.dieAfterTaking = true
	untilCrash(t, func() {
		if _, err := openAt(t, path).Send("order-lost", p); err != nil {
			t.Fatal(err)
		}
	})
	ref := onlyAttempt(t, path, "order-lost").Reference

	if err := openAt(t, path).Resolve(ref, Delivered, "delivered receipt"); err != nil {
		t.Fatalf("callback refused: %v", err)
	}
	got := mustSend(t, openAt(t, path), "order-lost", p)
	if got.Status != Delivered || got.Evidence != "delivered receipt" {
		t.Fatalf("got %+v", got)
	}
	if n := p.count("order-lost"); n != 1 {
		t.Fatalf("provider took %d messages, want 1", n)
	}
}

func TestResolveAcceptsOnlyProviderOutcomes(t *testing.T) {
	path := attemptsPath(t)
	attempt, err := openAt(t, path).Begin("order-resolve-input")
	if err != nil {
		t.Fatal(err)
	}
	store := openAt(t, path)
	for _, status := range []Status{Pending, Unknown, "", "sent"} {
		if err := store.Resolve(attempt.Reference, status, "x"); err == nil {
			t.Errorf("callback with status %q was accepted", status)
		}
	}
	if err := store.Resolve("no-such-reference", Delivered, "stray"); err == nil {
		t.Error("callback for an unknown reference was accepted")
	}
	if got := mustGet(t, store, attempt.Reference); got.Status != Pending {
		t.Fatalf("attempt changed to %+v", got)
	}
}

func TestResolveDoesNotReopenAFinalStatus(t *testing.T) {
	for _, final := range []Status{Delivered, Failed} {
		path := attemptsPath(t)
		attempt := acceptedAttempt(t, path, newProvider(), "order-final-resolve")
		store := openAt(t, path)
		if err := store.Resolve(attempt.Reference, final, "first"); err != nil {
			t.Fatal(err)
		}
		for _, later := range []Status{Accepted, Delivered, Failed} {
			if err := store.Resolve(attempt.Reference, later, "later"); err == nil {
				t.Errorf("%s then %s was accepted", final, later)
			}
		}
		if got := mustGet(t, store, attempt.Reference); got.Status != final || got.Evidence != "first" {
			t.Errorf("got %+v", got)
		}
	}
}

// callbackSender delivers the provider's callback before the send call
// returns, as a fast provider can.
type callbackSender struct {
	store  *Store
	status Status
}

func (s callbackSender) Send(reference, order string) (Status, string, error) {
	if err := s.store.Resolve(reference, Delivered, "delivered callback"); err != nil {
		return "", "", err
	}
	return s.status, "late receipt", nil
}

func TestCallbackThatArrivesBeforeTheReceiptIsKept(t *testing.T) {
	for _, status := range []Status{Accepted, Failed} {
		store := openAt(t, attemptsPath(t))
		got := mustSend(t, store, "order-fast-callback", callbackSender{store: store, status: status})
		if got.Status != Delivered || got.Evidence != "delivered callback" {
			t.Errorf("receipt %s overwrote the callback: %+v", status, got)
		}
	}
}

func TestEmptyAttemptsFileStopsOpen(t *testing.T) {
	path := attemptsPath(t)
	mustSend(t, openAt(t, path), "order-truncated", newProvider())
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("an attempts file truncated to zero opened as an empty store")
	}
}
