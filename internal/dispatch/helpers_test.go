package dispatch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YoussTech-Gn/unknownsend/internal/workflow"
)

// crash is the panic value that stands for the process dying. Send holds no
// lock and writes nothing while it calls the sender, so unwinding to the test
// leaves the files exactly as a killed process would.
type crash struct{}

// provider is the outside world. It counts what it actually took, per order,
// no matter what the local store believes.
type provider struct {
	mu    sync.Mutex
	taken map[string]int
	// dieAfterTaking makes the next Send panic after the provider took the
	// message, before the sender can return a receipt.
	dieAfterTaking bool
	// failAfterTaking makes Send return a network error after the provider took
	// the message.
	failAfterTaking error
	// status is what Send reports when nothing goes wrong.
	status Status
}

func newProvider() *provider {
	return &provider{taken: map[string]int{}, status: Accepted}
}

func (p *provider) Send(reference, order string) (Status, string, error) {
	p.mu.Lock()
	p.taken[order]++
	die, fail, status := p.dieAfterTaking, p.failAfterTaking, p.status
	p.dieAfterTaking = false
	p.mu.Unlock()
	if die {
		panic(crash{})
	}
	if fail != nil {
		return "", "", fail
	}
	return status, "provider receipt for " + reference, nil
}

func (p *provider) count(order string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.taken[order]
}

// untilCrash runs fn and requires that it ends by crash.
func untilCrash(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		switch r := recover(); r.(type) {
		case crash:
		case nil:
			t.Fatal("expected the process to die, but it kept running")
		default:
			panic(r)
		}
	}()
	fn()
}

func attemptsPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "attempts.json")
}

func openAt(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	return store
}

func mustGet(t *testing.T, store *Store, reference string) Attempt {
	t.Helper()
	attempt, err := store.Get(reference)
	if err != nil {
		t.Fatalf("get %s: %v", reference, err)
	}
	return attempt
}

func mustSend(t *testing.T, store *Store, order string, sender Sender) Attempt {
	t.Helper()
	attempt, err := store.Send(order, sender)
	if err != nil {
		t.Fatalf("send %s: %v", order, err)
	}
	return attempt
}

// onlyAttempt returns the single attempt stored for order. The dispatch Store
// has no listing, so this reads the file the way a restarted worker would.
func onlyAttempt(t *testing.T, path, order string) Attempt {
	t.Helper()
	attempts, err := openAt(t, path).read()
	if err != nil {
		t.Fatal(err)
	}
	var found []Attempt
	for _, attempt := range attempts {
		if attempt.Order == order {
			found = append(found, attempt)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one attempt for %s, found %d: %+v", order, len(found), found)
	}
	return found[0]
}

func uniqueID(prefix string) string {
	return fmt.Sprintf("%s.%d", prefix, time.Now().UnixNano())
}

var (
	postgresOnce sync.Once
	postgresURL  string
	postgresErr  error
	stopPostgres = func() {}
)

// TestMain only stops a Postgres container that a test started. Tests that do
// not touch Postgres never start one.
func TestMain(m *testing.M) {
	code := m.Run()
	stopPostgres()
	os.Exit(code)
}

// workflowStore opens the real Postgres-backed workflow store, using
// UNKNOWNSEND_DATABASE_URL when set and a throwaway container otherwise. It fails the
// test when neither is possible; a stand-in would hide exactly the failure
// these tests exist to find.
func workflowStore(t *testing.T) *workflow.Store {
	t.Helper()
	postgresOnce.Do(func() {
		if url := os.Getenv("UNKNOWNSEND_DATABASE_URL"); url != "" {
			postgresURL = url
			return
		}
		// stopPostgres keeps its no-op value when the start fails, so TestMain
		// can always call it.
		var stop func()
		postgresURL, stop, postgresErr = startPostgres()
		if postgresErr == nil {
			stopPostgres = stop
		}
	})
	if postgresErr != nil {
		t.Fatalf("UNKNOWNSEND_DATABASE_URL is unset and a real Postgres could not be started: %v", postgresErr)
	}
	store, err := workflow.Open(context.Background(), postgresURL)
	if err != nil {
		t.Fatalf("open workflow store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close workflow store: %v", err)
		}
	})
	return store
}

func startPostgres() (string, func(), error) {
	name := fmt.Sprintf("unknownsend-dispatch-%d", time.Now().UnixNano())
	out, err := exec.Command(
		"docker", "run", "--detach", "--rm", "--name", name,
		"--env", "POSTGRES_USER=unknownsend", "--env", "POSTGRES_PASSWORD=unknownsend", "--env", "POSTGRES_DB=unknownsend",
		"--publish", "127.0.0.1::5432", "postgres:16",
	).CombinedOutput()
	if err != nil {
		return "", nil, fmt.Errorf("docker run postgres:16: %w: %s", err, strings.TrimSpace(string(out)))
	}
	stop := func() {
		if out, err := exec.Command("docker", "stop", name).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "stop postgres container %s: %v: %s\n", name, err, strings.TrimSpace(string(out)))
		}
	}
	portOut, err := exec.Command("docker", "port", name, "5432/tcp").CombinedOutput()
	if err != nil {
		stop()
		return "", nil, fmt.Errorf("docker port %s: %w: %s", name, err, strings.TrimSpace(string(portOut)))
	}
	hostPort := strings.TrimSpace(string(portOut))
	if i := strings.LastIndex(hostPort, "\n"); i >= 0 {
		hostPort = strings.TrimSpace(hostPort[i+1:])
	}
	if hostPort == "" {
		stop()
		return "", nil, fmt.Errorf("docker port %s returned no mapping", name)
	}
	url := fmt.Sprintf("postgres://unknownsend:unknownsend@%s/unknownsend?sslmode=disable", hostPort)

	deadline := time.Now().Add(30 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		store, openErr := workflow.Open(ctx, url)
		cancel()
		if openErr == nil {
			if closeErr := store.Close(); closeErr != nil {
				stop()
				return "", nil, closeErr
			}
			return url, stop, nil
		}
		last = openErr
		time.Sleep(200 * time.Millisecond)
	}
	stop()
	return "", nil, fmt.Errorf("postgres in %s did not become ready: %w", name, last)
}
