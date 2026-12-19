//go:build scenario

package scenario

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
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YoussTech-Gn/sabar/internal/app"
)

const (
	bag        = 7
	appSecret  = "scenario-app-secret"
	clerkPrice = 5000
)

// ledgerSchema is the table the daftar-sync server reads, copied from its outbox
// crate. If that schema changes, this test fails when the server reads the file,
// which is the signal to update the copy.
const ledgerSchema = `
CREATE TABLE IF NOT EXISTS ledger (
    device         INTEGER NOT NULL,
    sequence       INTEGER NOT NULL,
    kind           TEXT NOT NULL CHECK (kind IN ('ordered', 'paid', 'reserved', 'handed_over', 'stock_received')),
    order_device   INTEGER,
    order_sequence INTEGER,
    item           INTEGER,
    quantity       INTEGER,
    amount         INTEGER,
    PRIMARY KEY (device, sequence)
) WITHOUT ROWID;
`

// TestLastBag follows one unit of stock through two sales. The buyer asks over
// WhatsApp through sabar while a clerk's device, disconnected, has already taken
// payment for the same unit. Under the default policy (docs/decisions.md in
// daftar-sync) the bot says only that the request was received, the three facts
// stay separate, and staff see both orders flagged at risk once the clerk syncs.
func TestLastBag(t *testing.T) {
	binary := daftarSyncBinary(t)
	databaseURL := os.Getenv("SABAR_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("SABAR_DATABASE_URL is not set. The scenario runs the real service, which keeps workflow state in Postgres. " +
			"Set it to the URL of a Postgres database the test may write to.")
	}

	ledger := filepath.Join(t.TempDir(), "ledger.db")
	// Device 1 received one bag. Nothing else is recorded yet.
	writeLedger(t, ledger, ledgerSchema+
		`INSERT INTO ledger (device, sequence, kind, item, quantity) VALUES (1, 1, 'stock_received', 7, 1);`)
	inventoryURL := startDaftarSync(t, binary, ledger)

	provider := &providerFake{}
	providerServer := httptest.NewServer(provider)
	t.Cleanup(providerServer.Close)

	var logs bytes.Buffer
	service, err := app.Open(context.Background(), app.Config{
		Listen:        "127.0.0.1:0",
		DatabaseURL:   databaseURL,
		AppSecret:     appSecret,
		InventoryURL:  inventoryURL,
		ProviderURL:   providerServer.URL,
		ProviderToken: "scenario-provider-token",
		ProviderPhone: "phone-1",
		DispatchPath:  filepath.Join(t.TempDir(), "attempts.json"),
	}, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("open the service: %v", err)
	}
	t.Cleanup(func() { _ = service.Close() })

	// The availability a customer or another service reads is a hint.
	before := getJSON(t, inventoryURL+"/items/7/availability")
	if before["onHand"] != float64(1) || before["isPromise"] != false {
		t.Fatalf("availability before any order: %v", before)
	}

	// 1. The buyer asks for the last bag. The clerk's sale has not synced yet.
	messageID := fmt.Sprintf("wamid.scenario.%d", time.Now().UnixNano())
	rec := httptest.NewRecorder()
	service.Handler().ServeHTTP(rec, signedWebhook(messageID, "15550001", "order 7 1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("webhook answered %d: %s", rec.Code, rec.Body.String())
	}

	sends, last := provider.snapshot()
	if sends != 1 {
		t.Fatalf("the buyer should get exactly one reply, got %d", sends)
	}
	if !strings.Contains(last, app.Reply) {
		t.Fatalf("the reply must be %q, the request was acknowledged. Sent: %s", app.Reply, last)
	}
	for _, promise := range []string{"reserved", "confirmed", "in stock", "yours"} {
		if strings.Contains(strings.ToLower(last), promise) {
			t.Fatalf("the reply promised stock with %q: %s", promise, last)
		}
	}

	// The server numbers the first event of its own device 0.
	const botOrder = "0-0"
	assertFacts(t, getJSON(t, inventoryURL+"/orders/"+botOrder), facts{
		payment: "not_paid", reservation: "not_reserved", fulfillment: "pending", atRisk: false,
	})

	// 2. The clerk's device reconnects. It had recorded an order and taken
	// payment for the same bag while it was disconnected.
	writeLedger(t, ledger, `
INSERT INTO ledger (device, sequence, kind, item, quantity) VALUES (2, 1, 'ordered', 7, 1);
INSERT INTO ledger (device, sequence, kind, order_device, order_sequence, amount) VALUES (2, 2, 'paid', 2, 1, 5000);`)

	const clerkOrder = "2-1"
	bot := getJSON(t, inventoryURL+"/orders/"+botOrder)
	clerk := getJSON(t, inventoryURL+"/orders/"+clerkOrder)

	// Payment, reservation and fulfillment are three separate facts. One unit
	// and two orders: nothing ranks them, so both are flagged for staff.
	assertFacts(t, bot, facts{payment: "not_paid", reservation: "not_reserved", fulfillment: "pending", atRisk: true})
	assertFacts(t, clerk, facts{payment: "paid", reservation: "not_reserved", fulfillment: "pending", atRisk: true})
	if amount := clerk["payment"].(map[string]any)["amount"]; amount != float64(clerkPrice) {
		t.Fatalf("the clerk's payment must be recorded once with its amount, got %v", amount)
	}

	after := getJSON(t, inventoryURL+"/items/7/availability")
	if after["onHand"] != float64(1) || after["isPromise"] != false {
		t.Fatalf("no hand-over was recorded, so the hint stays at one and is no promise: %v", after)
	}

	// The status page staff open lists both orders.
	page := getText(t, inventoryURL+"/")
	for _, link := range []string{`href="/orders/0/0"`, `href="/orders/2/1"`} {
		if !strings.Contains(page, link) {
			t.Fatalf("the status page does not list %s:\n%s", link, page)
		}
	}

	if sends, _ := provider.snapshot(); sends != 1 {
		t.Fatalf("syncing the clerk must not make the bot send again, sends = %d", sends)
	}
	if strings.Contains(logs.String(), appSecret) {
		t.Fatal("the app secret appeared in the logs")
	}
}

type facts struct {
	payment, reservation, fulfillment string
	atRisk                            bool
}

func assertFacts(t *testing.T, order map[string]any, want facts) {
	t.Helper()
	got := facts{
		payment:     stateOf(t, order, "payment"),
		reservation: stateOf(t, order, "reservation"),
		fulfillment: stateOf(t, order, "fulfillment"),
	}
	got.atRisk, _ = order["atRisk"].(bool)
	if got != want {
		t.Fatalf("order %v: got %+v, want %+v", order["order"], got, want)
	}
}

func stateOf(t *testing.T, order map[string]any, name string) string {
	t.Helper()
	fact, ok := order[name].(map[string]any)
	if !ok {
		t.Fatalf("order has no %s object: %v", name, order)
	}
	state, _ := fact["state"].(string)
	return state
}

func daftarSyncBinary(t *testing.T) string {
	t.Helper()
	path := os.Getenv("DAFTAR_SYNC_BIN")
	if path == "" {
		t.Fatal("DAFTAR_SYNC_BIN is not set. Point it at a built daftar-sync server binary, " +
			"for example DAFTAR_SYNC_BIN=/path/to/daftar-sync/target/debug/server")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("DAFTAR_SYNC_BIN=%q cannot be used: %v", path, err)
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		t.Fatalf("DAFTAR_SYNC_BIN=%q is not an executable file", path)
	}
	return path
}

// writeLedger runs SQL against the ledger file with python3's sqlite3 module.
// The server holds the file open read-only between requests, so a write between
// two requests behaves like a device that syncs.
func writeLedger(t *testing.T, path, statements string) {
	t.Helper()
	script := "import sqlite3, sys\n" +
		"c = sqlite3.connect(sys.argv[1], timeout=10)\n" +
		"c.executescript(sys.stdin.read())\n" +
		"c.commit()\n"
	cmd := exec.Command("python3", "-I", "-c", script, path)
	cmd.Stdin = strings.NewReader(statements)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write the ledger with python3 (it must be on the PATH): %v: %s", err, out)
	}
}

// startDaftarSync runs the server on a free local port as device 0 and returns
// its base URL. The process is killed when the test ends.
func startDaftarSync(t *testing.T, binary, ledger string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	var output lockedBuffer
	cmd := exec.Command(binary, ledger, address, "--device", "0")
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", binary, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	base := "http://" + address
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		response, err := http.Get(base + "/items/7/availability")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return base
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the daftar-sync server did not answer within 15s. Its output:\n%s", output.String())
	return ""
}

func getText(t *testing.T, url string) string {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET %s answered %d: %s", url, response.StatusCode, body)
	}
	return string(body)
}

func getJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(getText(t, url)), &decoded); err != nil {
		t.Fatalf("GET %s did not return a JSON object: %v", url, err)
	}
	return decoded
}

func signedWebhook(id, from, text string) *http.Request {
	body, err := json.Marshal(map[string]any{"entry": []any{map[string]any{"changes": []any{map[string]any{
		"value": map[string]any{"messages": []any{map[string]any{
			"id": id, "from": from, "text": map[string]any{"body": text},
		}}},
	}}}}})
	if err != nil {
		panic(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	mac := hmac.New(sha256.New, []byte(appSecret))
	_, _ = mac.Write(body)
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

// providerFake accepts every send and remembers the last body.
type providerFake struct {
	mu    sync.Mutex
	sends int
	last  string
}

func (p *providerFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	p.sends++
	p.last = string(raw)
	p.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"messages": []map[string]string{{"id": "wamid.fake"}}})
}

func (p *providerFake) snapshot() (int, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sends, p.last
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
