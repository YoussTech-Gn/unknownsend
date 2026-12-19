package workflow

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestMain uses UNKNOWNSEND_DATABASE_URL when it is set. Otherwise it starts a
// throwaway Postgres so go test still runs against a real database.
func TestMain(m *testing.M) {
	stop := func() {}
	if os.Getenv("UNKNOWNSEND_DATABASE_URL") == "" {
		url, closer, err := startEphemeralPostgres()
		if err != nil {
			fmt.Fprintf(os.Stderr, "UNKNOWNSEND_DATABASE_URL is unset and a real Postgres could not be started: %v\n", err)
			os.Exit(1)
		}
		if err := os.Setenv("UNKNOWNSEND_DATABASE_URL", url); err != nil {
			closer()
			fmt.Fprintf(os.Stderr, "set UNKNOWNSEND_DATABASE_URL: %v\n", err)
			os.Exit(1)
		}
		stop = closer
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

func startEphemeralPostgres() (string, func(), error) {
	name := fmt.Sprintf("unknownsend-workflow-%d", time.Now().UnixNano())
	run := exec.Command(
		"docker", "run", "--detach", "--rm",
		"--name", name,
		"--env", "POSTGRES_USER=unknownsend",
		"--env", "POSTGRES_PASSWORD=unknownsend",
		"--env", "POSTGRES_DB=unknownsend",
		"--publish", "127.0.0.1::5432",
		"postgres:16",
	)
	out, err := run.CombinedOutput()
	if err != nil {
		return "", nil, fmt.Errorf("docker run postgres:16: %w: %s", err, strings.TrimSpace(string(out)))
	}
	stop := func() {
		stopCmd := exec.Command("docker", "stop", name)
		if stopOut, stopErr := stopCmd.CombinedOutput(); stopErr != nil {
			fmt.Fprintf(os.Stderr, "stop postgres container %s: %v: %s\n", name, stopErr, strings.TrimSpace(string(stopOut)))
		}
	}

	portCmd := exec.Command("docker", "port", name, "5432/tcp")
	portOut, err := portCmd.CombinedOutput()
	if err != nil {
		stop()
		return "", nil, fmt.Errorf("docker port %s: %w: %s", name, err, strings.TrimSpace(string(portOut)))
	}
	hostPort := strings.TrimSpace(string(portOut))
	if hostPort == "" {
		stop()
		return "", nil, fmt.Errorf("docker port %s returned no mapping", name)
	}
	if i := strings.LastIndex(hostPort, "\n"); i >= 0 {
		hostPort = strings.TrimSpace(hostPort[i+1:])
	}
	url := fmt.Sprintf("postgres://unknownsend:unknownsend@%s/unknownsend?sslmode=disable", hostPort)

	deadline := time.Now().Add(30 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		store, openErr := Open(ctx, url)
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
