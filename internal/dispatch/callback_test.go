package dispatch

import (
	"errors"
	"sync"
	"testing"
)

// A status callback is applied with Transition: the provider's reference
// is the attempt reference. Callbacks may be late, repeated, out of order or
// never arrive. None of them may send anything.

func acceptedAttempt(t *testing.T, path string, p *provider, order string) Attempt {
	t.Helper()
	got := mustSend(t, openAt(t, path), order, p)
	if got.Status != Accepted {
		t.Fatalf("setup: status %s", got.Status)
	}
	return got
}

func TestDelayedDeliveryCallbackAfterARestartResolvesTheAttempt(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	attempt := acceptedAttempt(t, path, p, "order-late")

	late := openAt(t, path) // a new process by the time the callback arrives
	if err := late.Transition(attempt.Reference, Delivered, "delivered receipt"); err != nil {
		t.Fatal(err)
	}
	got := mustGet(t, openAt(t, path), attempt.Reference)
	if got.Status != Delivered || got.Evidence != "delivered receipt" || got.Order != "order-late" {
		t.Fatalf("got %+v", got)
	}
	if n := p.count("order-late"); n != 1 {
		t.Fatalf("provider took %d messages", n)
	}
}

func TestDeliveryCallbackResolvesAnUnknownAttemptWithoutASend(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	p.failAfterTaking = errors.New("connection reset")
	attempt := mustSend(t, openAt(t, path), "order-resolve", p)
	if attempt.Status != Unknown {
		t.Fatalf("setup: status %s", attempt.Status)
	}

	if err := openAt(t, path).Transition(attempt.Reference, Delivered, "delivered receipt"); err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, openAt(t, path), attempt.Reference); got.Status != Delivered {
		t.Fatalf("status %s", got.Status)
	}
	mustSend(t, openAt(t, path), "order-resolve", p)
	if n := p.count("order-resolve"); n != 1 {
		t.Fatalf("provider took %d messages", n)
	}
}

func TestFailedCallbackResolvesAnUnknownAttemptAndIsStillNotResent(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	p.failAfterTaking = errors.New("connection reset")
	attempt := mustSend(t, openAt(t, path), "order-failed", p)

	if err := openAt(t, path).Transition(attempt.Reference, Failed, "provider rejected the number"); err != nil {
		t.Fatal(err)
	}
	// Failed is the provider's word, but a resend is still a staff decision.
	got := mustSend(t, openAt(t, path), "order-failed", p)
	if got.Status != Failed || p.count("order-failed") != 1 {
		t.Fatalf("got %+v, provider took %d", got, p.count("order-failed"))
	}
}

func TestDuplicatedCallbackLeavesTheFirstOutcomeAndEvidence(t *testing.T) {
	for _, final := range []Status{Delivered, Failed} {
		path := attemptsPath(t)
		p := newProvider()
		attempt := acceptedAttempt(t, path, p, "order-dup")
		store := openAt(t, path)
		if err := store.Transition(attempt.Reference, final, "first"); err != nil {
			t.Fatal(err)
		}
		// A repeat may be answered with an error or with success. It must not
		// change the stored attempt.
		_ = store.Transition(attempt.Reference, final, "second")
		_ = openAt(t, path).Transition(attempt.Reference, final, "third")

		got := mustGet(t, openAt(t, path), attempt.Reference)
		if got.Status != final || got.Evidence != "first" {
			t.Errorf("%s callback repeated: got %+v", final, got)
		}
	}
}

func TestDuplicatedAcceptedCallbackDoesNotMoveALaterStatus(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	attempt := acceptedAttempt(t, path, p, "order-dup-accepted")
	store := openAt(t, path)
	if err := store.Transition(attempt.Reference, Delivered, "delivered"); err != nil {
		t.Fatal(err)
	}
	_ = store.Transition(attempt.Reference, Accepted, "sent, repeated late")
	if got := mustGet(t, store, attempt.Reference); got.Status != Delivered || got.Evidence != "delivered" {
		t.Fatalf("got %+v", got)
	}
}

func TestDeliveredIsFinalWhateverArrivesLater(t *testing.T) {
	for _, later := range []Status{Pending, Accepted, Failed, Unknown} {
		path := attemptsPath(t)
		p := newProvider()
		attempt := acceptedAttempt(t, path, p, "order-final")
		store := openAt(t, path)
		if err := store.Transition(attempt.Reference, Delivered, "delivered"); err != nil {
			t.Fatal(err)
		}
		_ = store.Transition(attempt.Reference, later, "late "+string(later))
		if got := mustGet(t, openAt(t, path), attempt.Reference); got.Status != Delivered || got.Evidence != "delivered" {
			t.Errorf("late %s callback changed the attempt to %+v", later, got)
		}
	}
}

func TestWithheldCallbacksLeaveTheAttemptWhereItIsAcrossRestarts(t *testing.T) {
	cases := []struct {
		name  string
		setup func(p *provider)
		want  Status
	}{
		{"accepted and then silence", func(p *provider) {}, Accepted},
		{"unknown and then silence", func(p *provider) { p.failAfterTaking = errors.New("timeout") }, Unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := attemptsPath(t)
			p := newProvider()
			tc.setup(p)
			first := mustSend(t, openAt(t, path), "order-silent", p)
			for range 5 {
				got := mustSend(t, openAt(t, path), "order-silent", p)
				if got != first || got.Status != tc.want {
					t.Fatalf("got %+v, want %+v with status %s", got, first, tc.want)
				}
			}
			if n := p.count("order-silent"); n != 1 {
				t.Fatalf("provider took %d messages", n)
			}
		})
	}
}

func TestCallbackForAnUnknownReferenceCreatesNothing(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	attempt := acceptedAttempt(t, path, p, "order-stray")
	store := openAt(t, path)

	if err := store.Transition("no-such-reference", Delivered, "stray"); err == nil {
		t.Fatal("callback for an unknown reference was accepted")
	}
	if _, err := store.Get("no-such-reference"); err == nil {
		t.Fatal("callback created an attempt")
	}
	if got := mustGet(t, store, attempt.Reference); got.Status != Accepted {
		t.Fatalf("other attempt changed: %+v", got)
	}
}

func TestCallbackTouchesOnlyItsOwnAttempt(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	a := acceptedAttempt(t, path, p, "order-a")
	b := acceptedAttempt(t, path, p, "order-b")
	if err := openAt(t, path).Transition(a.Reference, Delivered, "a delivered"); err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, openAt(t, path), b.Reference); got != b {
		t.Fatalf("callback for a changed b: %+v", got)
	}
}

func TestSimultaneousDuplicateCallbacksApplyOnce(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	attempt := acceptedAttempt(t, path, p, "order-race")
	store := openAt(t, path)

	const callers = 12
	var wg sync.WaitGroup
	results := make(chan error, callers)
	start := make(chan struct{})
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- store.Transition(attempt.Reference, Delivered, "delivered")
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	applied := 0
	for err := range results {
		if err == nil {
			applied++
		}
	}
	if applied != 1 {
		t.Fatalf("%d callbacks were applied, want exactly 1", applied)
	}
	if got := mustGet(t, store, attempt.Reference); got.Status != Delivered {
		t.Fatalf("status %s", got.Status)
	}
}
