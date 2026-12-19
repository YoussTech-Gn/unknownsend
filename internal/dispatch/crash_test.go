package dispatch

import (
	"context"
	"os"
	"testing"

	"github.com/YoussTech-Gn/unknownsend/internal/workflow"
)

// The invariant in every test here is at most once: whatever the process did
// before dying, the provider ends up with at most one message for the order,
// and nothing after the restart sends it again on its own. Whether a stuck
// attempt is shown to staff as uncertain is a separate question; see the pull
// request.

func TestCrashBeforeSendingIsNotFollowedByAnAutomaticSend(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()

	// The reference is stored, then the worker dies before the network call.
	attempt, err := openAt(t, path).Begin("order-before")
	if err != nil {
		t.Fatal(err)
	}

	restarted := openAt(t, path)
	for range 3 {
		got := mustSend(t, restarted, "order-before", p)
		if got.Reference != attempt.Reference {
			t.Fatalf("restart made a second attempt %s next to %s", got.Reference, attempt.Reference)
		}
	}
	if n := p.count("order-before"); n > 1 {
		t.Fatalf("provider took %d messages", n)
	}
	if got := onlyAttempt(t, path, "order-before"); got.Reference != attempt.Reference {
		t.Fatalf("stored attempt changed: %+v", got)
	}
}

func TestCrashAfterProviderAcceptedBeforeReceiptIsNotFollowedByASecondSend(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	p.dieAfterTaking = true

	untilCrash(t, func() {
		if _, err := openAt(t, path).Send("order-lost-receipt", p); err != nil {
			t.Fatal(err)
		}
	})
	if n := p.count("order-lost-receipt"); n != 1 {
		t.Fatalf("setup: provider took %d messages, want 1", n)
	}

	stored := onlyAttempt(t, path, "order-lost-receipt")
	if stored.Status == Delivered || stored.Status == Failed {
		t.Fatalf("the store claims an outcome nobody recorded: %+v", stored)
	}

	// The restarted worker retries the order any number of times.
	restarted := openAt(t, path)
	for range 3 {
		got := mustSend(t, restarted, "order-lost-receipt", p)
		if got.Reference != stored.Reference {
			t.Fatalf("restart made a second attempt %s next to %s", got.Reference, stored.Reference)
		}
	}
	if n := p.count("order-lost-receipt"); n != 1 {
		t.Fatalf("provider took %d messages after restart, want 1", n)
	}
}

func TestCrashAfterReceiptIsStoredKeepsTheReceiptAndDoesNotResend(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()

	first := mustSend(t, openAt(t, path), "order-after-receipt", p)
	if first.Status != Accepted {
		t.Fatalf("status %s", first.Status)
	}
	// Dying here loses only memory: the receipt is already on disk.

	restarted := openAt(t, path)
	again := mustSend(t, restarted, "order-after-receipt", p)
	if again != first {
		t.Fatalf("after restart %+v, before %+v", again, first)
	}
	if n := p.count("order-after-receipt"); n != 1 {
		t.Fatalf("provider took %d messages, want 1", n)
	}
}

func TestSendThatErrorsAfterProviderAcceptedIsUnknownAcrossRestarts(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	p.failAfterTaking = os.ErrDeadlineExceeded

	first := mustSend(t, openAt(t, path), "order-timeout", p)
	if first.Status != Unknown || first.Evidence == "" {
		t.Fatalf("want unknown with evidence, got %+v", first)
	}
	for range 3 {
		again := mustSend(t, openAt(t, path), "order-timeout", p)
		if again != first {
			t.Fatalf("attempt changed across restart: %+v -> %+v", first, again)
		}
	}
	if n := p.count("order-timeout"); n != 1 {
		t.Fatalf("provider took %d messages, want 1", n)
	}
}

func TestSenderThatReturnsNoDefiniteOutcomeIsUnknown(t *testing.T) {
	for _, status := range []Status{Pending, Delivered, Unknown, "", "sent"} {
		path := attemptsPath(t)
		p := newProvider()
		p.status = status
		got := mustSend(t, openAt(t, path), "order-vague", p)
		if got.Status != Unknown {
			t.Errorf("sender returned %q, attempt is %s, want unknown", status, got.Status)
		}
		mustSend(t, openAt(t, path), "order-vague", p)
		if n := p.count("order-vague"); n != 1 {
			t.Errorf("sender returned %q, provider took %d messages", status, n)
		}
	}
}

func TestDamagedAttemptsFileStopsDispatchInsteadOfLookingEmpty(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	mustSend(t, openAt(t, path), "order-damaged", p)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Half a file, as after a torn write.
	if err := os.WriteFile(path, data[:len(data)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if store, err := Open(path); err == nil {
		// A store that opens a damaged file would forget the attempt and send again.
		_, sendErr := store.Send("order-damaged", p)
		t.Fatalf("damaged file opened (send error: %v)", sendErr)
	}
	if n := p.count("order-damaged"); n != 1 {
		t.Fatalf("provider took %d messages, want 1", n)
	}
}

func TestLeftoverTemporaryFileDoesNotChangeWhatRestartSees(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	first := mustSend(t, openAt(t, path), "order-tmp", p)

	// A write that died before the rename leaves its temporary file behind.
	if err := os.WriteFile(path+".dispatch-crashed.tmp", []byte(`{"x":`), 0o600); err != nil {
		t.Fatal(err)
	}
	again := mustSend(t, openAt(t, path), "order-tmp", p)
	if again != first || p.count("order-tmp") != 1 {
		t.Fatalf("restart saw %+v, provider took %d", again, p.count("order-tmp"))
	}
}

// The attempt file and the workflow state are separate stores with no shared
// transaction. A worker can die between writing one and writing the other.
// Whichever one was written, the resumed workflow must not send twice.
func TestCrashBetweenTheAttemptFileAndPostgresNeverSendsTwice(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		// run does the work up to the crash and leaves both stores as the
		// dead worker left them.
		run func(t *testing.T, path string, wf *workflow.Store, id string, p *provider)
	}{
		{
			name: "attempt file written, workflow not advanced",
			run: func(t *testing.T, path string, wf *workflow.Store, id string, p *provider) {
				mustSend(t, openAt(t, path), id, p)
			},
		},
		{
			name: "workflow advanced, attempt file untouched",
			run:  func(t *testing.T, path string, wf *workflow.Store, id string, p *provider) {},
		},
		{
			name: "provider took the message, neither store updated",
			run: func(t *testing.T, path string, wf *workflow.Store, id string, p *provider) {
				p.dieAfterTaking = true
				untilCrash(t, func() {
					if _, err := openAt(t, path).Send(id, p); err != nil {
						t.Fatal(err)
					}
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := workflowStore(t)
			path := attemptsPath(t)
			p := newProvider()
			id := uniqueID("wamid.crash-between")

			if err := wf.Start(ctx, id); err != nil {
				t.Fatal(err)
			}
			if err := wf.Transition(ctx, id, workflow.InProgress); err != nil {
				t.Fatal(err)
			}
			tc.run(t, path, wf, id, p)

			// Restart: reopen both stores and resume what Postgres says is unfinished.
			restartedWF := workflowStore(t)
			unfinished, err := restartedWF.Unfinished(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var resumed bool
			for _, w := range unfinished {
				if w.ID == id {
					if w.State != workflow.InProgress {
						t.Fatalf("workflow resumed in %s, want in_progress", w.State)
					}
					resumed = true
				}
			}
			if !resumed {
				t.Fatalf("workflow %s was not offered for resumption", id)
			}
			// The resumed worker repeats the send step, twice for good measure.
			restarted := openAt(t, path)
			mustSend(t, restarted, id, p)
			mustSend(t, restarted, id, p)
			if err := restartedWF.Transition(ctx, id, workflow.Done); err != nil {
				t.Fatal(err)
			}

			if n := p.count(id); n > 1 {
				t.Fatalf("provider took %d messages", n)
			}
			_ = onlyAttempt(t, path, id)
		})
	}
}
