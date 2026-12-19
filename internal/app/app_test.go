package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YoussTech-Gn/unknownsend/internal/dispatch"
	"github.com/YoussTech-Gn/unknownsend/internal/workflow"
)

const testSecret = "app-secret-value"
const testToken = "provider-token-value"

func TestMain(m *testing.M) {
	stop := func() {}
	if os.Getenv("UNKNOWNSEND_DATABASE_URL") == "" {
		url, closer, err := startPostgres()
		if err != nil {
			fmt.Fprintf(os.Stderr, "postgres for app tests: %v\n", err)
			os.Exit(1)
		}
		if err := os.Setenv("UNKNOWNSEND_DATABASE_URL", url); err != nil {
			closer()
			os.Exit(1)
		}
		stop = closer
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

func startPostgres() (string, func(), error) {
	name := fmt.Sprintf("unknownsend-app-%d", time.Now().UnixNano())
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
		_ = exec.Command("docker", "stop", name).Run()
	}
	portOut, err := exec.Command("docker", "port", name, "5432/tcp").CombinedOutput()
	if err != nil {
		stop()
		return "", nil, err
	}
	hostPort := strings.TrimSpace(string(portOut))
	if i := strings.LastIndex(hostPort, "\n"); i >= 0 {
		hostPort = strings.TrimSpace(hostPort[i+1:])
	}
	url := fmt.Sprintf("postgres://unknownsend:unknownsend@%s/unknownsend?sslmode=disable", hostPort)
	deadline := time.Now().Add(30 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		store, openErr := workflow.Open(ctx, url)
		cancel()
		if openErr == nil {
			_ = store.Close()
			return url, stop, nil
		}
		last = openErr
		time.Sleep(200 * time.Millisecond)
	}
	stop()
	return "", nil, last
}

type inventoryFake struct {
	mu      sync.Mutex
	results map[string]map[string]any
	orders  int
	outcome string
	last    map[string]any
}

func (s *inventoryFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/orders" {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid order", http.StatusBadRequest)
		return
	}
	key := r.Header.Get("Operation-Key")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = body
	if stored, ok := s.results[key]; ok {
		_ = json.NewEncoder(w).Encode(stored)
		return
	}
	s.orders++
	outcome := s.outcome
	if outcome == "" {
		outcome = "received"
	}
	stored := map[string]any{"outcome": outcome}
	if outcome == "received" {
		stored["order"] = "0-0"
	} else {
		stored["reason"] = "unknown_item"
	}
	s.results[key] = stored
	_ = json.NewEncoder(w).Encode(stored)
}

type providerFake struct {
	mu    sync.Mutex
	sends int
	last  string
}

func (s *providerFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.sends++
	s.last = string(raw)
	s.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{
		"messages": []map[string]string{{"id": "wamid.fake"}},
	})
}

func TestWebhookPlacesOrderAndSendsReply(t *testing.T) {
	inv := &inventoryFake{results: map[string]map[string]any{}}
	invServer := httptest.NewServer(inv)
	t.Cleanup(invServer.Close)
	prov := &providerFake{}
	provServer := httptest.NewServer(prov)
	t.Cleanup(provServer.Close)

	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	cfg := Config{
		Listen:        "127.0.0.1:0",
		DatabaseURL:   os.Getenv("UNKNOWNSEND_DATABASE_URL"),
		AppSecret:     testSecret,
		InventoryURL:  invServer.URL,
		ProviderURL:   provServer.URL,
		ProviderToken: testToken,
		ProviderPhone: "phone-1",
		DispatchPath:  filepath.Join(t.TempDir(), "attempts.json"),
	}
	service, err := Open(context.Background(), cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })

	body := inboundBody("wamid.in.1", "15550001", "order 7 1")
	req := signedRequest(body, testSecret)
	rec := httptest.NewRecorder()
	service.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}

	store, err := workflow.Open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	wf, err := store.Get(context.Background(), "wamid.in.1")
	if err != nil {
		t.Fatal(err)
	}
	if wf.State != workflow.Done {
		t.Fatalf("workflow state %s", wf.State)
	}

	inv.mu.Lock()
	orders := inv.orders
	posted := inv.last
	inv.mu.Unlock()
	if orders != 1 {
		t.Fatalf("inventory orders %d", orders)
	}
	item, ok := posted["item"].(float64)
	if !ok || item != 7 {
		t.Fatalf("order item %#v", posted["item"])
	}

	prov.mu.Lock()
	sends := prov.sends
	sent := prov.last
	prov.mu.Unlock()
	if sends != 1 {
		t.Fatalf("provider sends %d", sends)
	}
	if !strings.Contains(sent, Reply) {
		t.Fatalf("reply body %s", sent)
	}
	if strings.Contains(sent, "reserved") || strings.Contains(sent, "confirmed") {
		t.Fatalf("reply promised stock: %s", sent)
	}

	attempts, err := dispatch.Open(cfg.DispatchPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = attempts

	logged := logs.String()
	if strings.Contains(logged, testSecret) || strings.Contains(logged, testToken) {
		t.Fatalf("secret appeared in logs: %s", logged)
	}

	// A repeated webhook must not place a second order or send again.
	rec = httptest.NewRecorder()
	service.Handler().ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("repeat status %d", rec.Code)
	}
	inv.mu.Lock()
	orders = inv.orders
	inv.mu.Unlock()
	prov.mu.Lock()
	sends = prov.sends
	prov.mu.Unlock()
	if orders != 1 || sends != 1 {
		t.Fatalf("repeat caused orders %d sends %d", orders, sends)
	}
}

func TestRefusedOrderDoesNotSendRequestReceived(t *testing.T) {
	inv := &inventoryFake{results: map[string]map[string]any{}, outcome: "refused"}
	invServer := httptest.NewServer(inv)
	t.Cleanup(invServer.Close)
	prov := &providerFake{}
	provServer := httptest.NewServer(prov)
	t.Cleanup(provServer.Close)

	cfg := Config{
		Listen:        "127.0.0.1:0",
		DatabaseURL:   os.Getenv("UNKNOWNSEND_DATABASE_URL"),
		AppSecret:     testSecret,
		InventoryURL:  invServer.URL,
		ProviderURL:   provServer.URL,
		ProviderToken: testToken,
		ProviderPhone: "phone-1",
		DispatchPath:  filepath.Join(t.TempDir(), "attempts.json"),
	}
	service, err := Open(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })

	body := inboundBody("wamid.in.refused", "15550001", "order 8 1")
	rec := httptest.NewRecorder()
	service.Handler().ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}

	store, err := workflow.Open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	wf, err := store.Get(context.Background(), "wamid.in.refused")
	if err != nil {
		t.Fatal(err)
	}
	if wf.State != workflow.Done {
		t.Fatalf("workflow state %s", wf.State)
	}

	inv.mu.Lock()
	orders := inv.orders
	inv.mu.Unlock()
	if orders != 1 {
		t.Fatalf("inventory orders %d", orders)
	}

	prov.mu.Lock()
	sends := prov.sends
	sent := prov.last
	prov.mu.Unlock()
	if sends != 0 {
		t.Fatalf("provider sends %d body %s", sends, sent)
	}
}

func TestConfigFromEnvRequiresSecretsWithoutPrintingThem(t *testing.T) {
	t.Setenv("UNKNOWNSEND_DATABASE_URL", "postgres://example")
	t.Setenv("UNKNOWNSEND_APP_SECRET", "")
	t.Setenv("UNKNOWNSEND_INVENTORY_URL", "http://inventory")
	t.Setenv("UNKNOWNSEND_PROVIDER_URL", "http://provider")
	t.Setenv("UNKNOWNSEND_PROVIDER_TOKEN", "token")
	t.Setenv("UNKNOWNSEND_PROVIDER_PHONE_ID", "phone")
	_, err := ConfigFromEnv()
	if err == nil {
		t.Fatal("missing secret must fail")
	}
	if strings.Contains(err.Error(), "token") {
		t.Fatalf("error named a secret value: %v", err)
	}
}

func TestServiceAnswersProviderVerificationWhenATokenIsSet(t *testing.T) {
	t.Setenv("UNKNOWNSEND_APP_SECRET", testSecret)
	t.Setenv("UNKNOWNSEND_VERIFY_TOKEN", "verify-token-value")
	t.Setenv("UNKNOWNSEND_INVENTORY_URL", "http://127.0.0.1:9")
	t.Setenv("UNKNOWNSEND_PROVIDER_URL", "http://127.0.0.1:9")
	t.Setenv("UNKNOWNSEND_PROVIDER_TOKEN", testToken)
	t.Setenv("UNKNOWNSEND_PROVIDER_PHONE_ID", "phone-1")
	t.Setenv("UNKNOWNSEND_DISPATCH_PATH", filepath.Join(t.TempDir(), "attempts.json"))
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	service, err := Open(context.Background(), cfg, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet,
		"/webhook?hub.mode=subscribe&hub.verify_token=verify-token-value&hub.challenge=8810", nil)
	service.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "8810" {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet,
		"/webhook?hub.mode=subscribe&hub.verify_token=wrong&hub.challenge=8810", nil)
	service.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong token answered %d", rec.Code)
	}
	if strings.Contains(logs.String(), "verify-token-value") {
		t.Fatal("the verify token was logged")
	}
}

func signedRequest(body []byte, secret string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func inboundBody(id, from, text string) []byte {
	payload := map[string]any{
		"entry": []any{
			map[string]any{
				"changes": []any{
					map[string]any{
						"value": map[string]any{
							"messages": []any{
								map[string]any{
									"id":   id,
									"from": from,
									"text": map[string]any{"body": text},
								},
							},
						},
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	return body
}

// flakyInventory answers the first failures calls with 503, then delegates.
type flakyInventory struct {
	next     http.Handler
	failures int32
	calls    int32
}

func (f *flakyInventory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if atomic.AddInt32(&f.calls, 1) <= f.failures {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	f.next.ServeHTTP(w, r)
}

func openServiceFor(t *testing.T, invHandler http.Handler, prov *providerFake) (*App, Config) {
	t.Helper()
	invServer := httptest.NewServer(invHandler)
	t.Cleanup(invServer.Close)
	provServer := httptest.NewServer(prov)
	t.Cleanup(provServer.Close)
	cfg := Config{
		Listen:        "127.0.0.1:0",
		DatabaseURL:   os.Getenv("UNKNOWNSEND_DATABASE_URL"),
		AppSecret:     testSecret,
		InventoryURL:  invServer.URL,
		ProviderURL:   provServer.URL,
		ProviderToken: testToken,
		ProviderPhone: "phone-1",
		DispatchPath:  filepath.Join(t.TempDir(), "attempts.json"),
	}
	service, err := Open(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	return service, cfg
}

func TestRedeliveryAfterInventoryFailureCompletesTheOrder(t *testing.T) {
	inv := &inventoryFake{results: map[string]map[string]any{}}
	flaky := &flakyInventory{next: inv, failures: 1}
	prov := &providerFake{}
	service, cfg := openServiceFor(t, flaky, prov)

	id := fmt.Sprintf("wamid.retry.%d", time.Now().UnixNano())
	body := inboundBody(id, "15550001", "order 7 1")

	rec := httptest.NewRecorder()
	service.Handler().ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("first delivery status %d, want 500 so the provider retries", rec.Code)
	}
	rec = httptest.NewRecorder()
	service.Handler().ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("redelivery status %d, want 200", rec.Code)
	}

	store, err := workflow.Open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	wf, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if wf.State != workflow.Done {
		t.Fatalf("workflow state %s, want done", wf.State)
	}
	inv.mu.Lock()
	orders := inv.orders
	inv.mu.Unlock()
	prov.mu.Lock()
	sends := prov.sends
	prov.mu.Unlock()
	if orders != 1 || sends != 1 {
		t.Fatalf("orders %d sends %d, want 1 and 1", orders, sends)
	}
}

func TestRedeliveryAfterRestartResumesAnInProgressWorkflow(t *testing.T) {
	inv := &inventoryFake{results: map[string]map[string]any{}}
	prov := &providerFake{}
	service, cfg := openServiceFor(t, inv, prov)

	id := fmt.Sprintf("wamid.restart.%d", time.Now().UnixNano())
	store, err := workflow.Open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// The state a process leaves behind when it stops after in_progress.
	if err := store.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(context.Background(), id, workflow.InProgress); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	service.Handler().ServeHTTP(rec, signedRequest(inboundBody(id, "15550001", "order 7 1"), testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	wf, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if wf.State != workflow.Done {
		t.Fatalf("workflow state %s, want done", wf.State)
	}
}

func TestTextThatIsNotAnOrderIsAcknowledgedWithoutAnOrder(t *testing.T) {
	inv := &inventoryFake{results: map[string]map[string]any{}}
	prov := &providerFake{}
	service, _ := openServiceFor(t, inv, prov)

	rec := httptest.NewRecorder()
	body := inboundBody(fmt.Sprintf("wamid.hello.%d", time.Now().UnixNano()), "15550001", "hello")
	service.Handler().ServeHTTP(rec, signedRequest(body, testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	inv.mu.Lock()
	orders := inv.orders
	inv.mu.Unlock()
	prov.mu.Lock()
	sends := prov.sends
	prov.mu.Unlock()
	if orders != 0 || sends != 0 {
		t.Fatalf("orders %d sends %d, want none", orders, sends)
	}
}
