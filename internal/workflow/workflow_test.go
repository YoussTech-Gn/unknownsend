package workflow

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func uniqueID(prefix string) string {
	return fmt.Sprintf("%s.%d", prefix, time.Now().UnixNano())
}

func openStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("UNKNOWNSEND_DATABASE_URL")
	if url == "" {
		t.Fatal("UNKNOWNSEND_DATABASE_URL must name a real Postgres database")
	}
	store, err := Open(context.Background(), url)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close postgres: %v", err)
		}
	})
	return store
}

func TestTransitionIsPersistedAndSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	id := uniqueID("wamid.restart")
	url := os.Getenv("UNKNOWNSEND_DATABASE_URL")

	store := openStore(t)
	if err := store.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(ctx, id, InProgress); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	restarted, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := restarted.Close(); err != nil {
			t.Errorf("close restarted store: %v", err)
		}
	})

	got, err := restarted.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != InProgress {
		t.Fatalf("after restart state is %s, want %s", got.State, InProgress)
	}
	states, err := restarted.Transitions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 || states[0] != Received || states[1] != InProgress {
		t.Fatalf("persisted transitions %v", states)
	}

	unfinished, err := restarted.Unfinished(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, workflow := range unfinished {
		if workflow.ID == id && workflow.State == InProgress {
			found = true
		}
	}
	if !found {
		t.Fatal("restart did not resume the workflow where it stopped")
	}

	if err := restarted.Transition(ctx, id, Done); err != nil {
		t.Fatal(err)
	}
	done, err := restarted.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if done.State != Done {
		t.Fatalf("state %s", done.State)
	}
}

func TestIllegalTransitionIsNotPersisted(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	id := uniqueID("wamid.illegal")
	if err := store.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(ctx, id, Done); err == nil {
		t.Fatal("received -> done should be rejected")
	}
	got, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != Received {
		t.Fatalf("state changed to %s", got.State)
	}
}

func TestStartAgainDoesNotRewind(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	id := uniqueID("wamid.again")
	if err := store.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(ctx, id, InProgress); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != InProgress {
		t.Fatalf("second start rewound the workflow to %s", got.State)
	}
}
