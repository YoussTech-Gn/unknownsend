package dispatch

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// These tests cover the cases where Send used to send one order more than
// once, or lose an attempt, when callers overlap.

func TestConcurrentSendForOneOrderSendsOnce(t *testing.T) {
	for i := range 10 {
		order := fmt.Sprintf("order-race-%d", i)
		path := attemptsPath(t)
		p := newProvider()
		store := openAt(t, path)

		const callers = 50
		refs := make(chan string, callers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				attempt, err := store.Send(order, p)
				if err != nil {
					t.Error(err)
					return
				}
				refs <- attempt.Reference
			}()
		}
		close(start)
		wg.Wait()
		close(refs)

		if n := p.count(order); n != 1 {
			t.Fatalf("%s: provider took %d messages, want 1", order, n)
		}
		want := onlyAttempt(t, path, order).Reference
		for ref := range refs {
			if ref != want {
				t.Fatalf("%s: a caller got attempt %s next to %s", order, ref, want)
			}
		}
	}
}

func TestTwoStoresOnOneFileKeepEveryAttempt(t *testing.T) {
	path := attemptsPath(t)
	stores := []*Store{openAt(t, path), openAt(t, path)}

	const writers = 40
	refs := make(chan string, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			attempt, err := stores[i%2].Begin(fmt.Sprintf("order-two-stores-%d", i))
			if err != nil {
				t.Error(err)
				return
			}
			refs <- attempt.Reference
		}()
	}
	wg.Wait()
	close(refs)
	for ref := range refs {
		if _, err := openAt(t, path).Get(ref); err != nil {
			t.Errorf("attempt %s was lost: %v", ref, err)
		}
	}
}

func TestTwoStoresSendingOneOrderSendOnce(t *testing.T) {
	path := attemptsPath(t)
	p := newProvider()
	stores := []*Store{openAt(t, path), openAt(t, path)}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := stores[i%2].Send("order-two-senders", p); err != nil {
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if n := p.count("order-two-senders"); n != 1 {
		t.Fatalf("provider took %d messages, want 1", n)
	}
	onlyAttempt(t, path, "order-two-senders")
}

// helperEnv makes the test binary act as a separate worker process.
const helperEnv = "UNKNOWNSEND_DISPATCH_HELPER"

// TestHelperWorker is not a test on its own: other tests start the test binary
// again with helperEnv set, so that several real processes share one file.
func TestHelperWorker(t *testing.T) {
	spec := os.Getenv(helperEnv)
	if spec == "" {
		t.Skip("runs only as a helper process")
	}
	parts := strings.SplitN(spec, "|", 3)
	if len(parts) != 3 {
		t.Fatalf("bad helper spec %q", spec)
	}
	path, sentLog, name := parts[0], parts[1], parts[2]
	store := openAt(t, path)
	for i := range 25 {
		if _, err := store.Begin(fmt.Sprintf("%s-%d", name, i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Send("order-shared", appendSender(sentLog)); err != nil {
		t.Fatal(err)
	}
}

// appendSender records every message it takes in a file, so that several
// processes can count what was sent.
type appendSender string

func (s appendSender) Send(reference, order string) (Status, string, error) {
	f, err := os.OpenFile(string(s), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return "", "", err
	}
	if _, err := fmt.Fprintln(f, order); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return "", "", closeErr
		}
		return "", "", err
	}
	if err := f.Close(); err != nil {
		return "", "", err
	}
	return Accepted, "receipt for " + reference, nil
}

func TestWorkerProcessesSharingOneFileLoseNothingAndSendOnce(t *testing.T) {
	path := attemptsPath(t)
	sentLog := filepath.Join(t.TempDir(), "sent.log")
	openAt(t, path)

	const workers = 4
	cmds := make([]*exec.Cmd, workers)
	for i := range cmds {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperWorker$", "-test.count=1")
		cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%s|%s|worker%d", helperEnv, path, sentLog, i))
		cmds[i] = cmd
	}
	outputs := make([][]byte, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i, cmd := range cmds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outputs[i], errs[i] = cmd.CombinedOutput()
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v\n%s", i, err, outputs[i])
		}
	}

	attempts, err := openAt(t, path).read()
	if err != nil {
		t.Fatal(err)
	}
	if want := workers*25 + 1; len(attempts) != want {
		t.Fatalf("%d attempts on disk, want %d", len(attempts), want)
	}
	f, err := os.Open(sentLog)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	sent := 0
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		sent++
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if sent != 1 {
		t.Fatalf("%d messages sent for one order across %d processes, want 1", sent, workers)
	}
}

// blockingSender holds the network call open until the test lets it finish.
type blockingSender struct {
	entered chan string
	finish  chan struct{}
	status  Status
}

func (s *blockingSender) Send(reference, order string) (Status, string, error) {
	s.entered <- reference
	<-s.finish
	return s.status, "receipt for " + reference, nil
}

func TestSendInProgressIsNotMarkedUnknownByTheSameStore(t *testing.T) {
	path := attemptsPath(t)
	store := openAt(t, path)
	sender := &blockingSender{entered: make(chan string, 1), finish: make(chan struct{}), status: Accepted}

	done := make(chan Attempt, 1)
	go func() {
		attempt, err := store.Send("order-in-flight", sender)
		if err != nil {
			t.Error(err)
		}
		done <- attempt
	}()
	reference := <-sender.entered

	// A second caller while the first is still on the network.
	second := mustSend(t, store, "order-in-flight", newProvider())
	if second.Reference != reference || second.Status != Pending {
		t.Fatalf("second caller saw %+v, want the same pending attempt", second)
	}
	close(sender.finish)
	if first := <-done; first.Status != Accepted {
		t.Fatalf("first caller ended with %+v", first)
	}
}
