package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const contractSHA256 = "5c4fb2b8d798fb4f817f285657cccf6743be484f58b6225521fa86e22b51957c"
const contractCommit = "48a29c4232948802a72d319ee31acc4f7b36282d"

// contractServer is a test server built from the copied SaleFacts contract.
type contractServer struct {
	mu      sync.Mutex
	known   map[int64]int64
	results map[string]stored
	orders  int
}

type stored struct {
	body   string
	result Result
}

func (s *contractServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/items/") && strings.HasSuffix(r.URL.Path, "/availability"):
		itemText := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/items/"), "/availability")
		var item int64
		if _, err := parseItem(itemText, &item); err != nil {
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		onHand, ok := s.known[item]
		s.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"item": item, "onHand": onHand, "isPromise": false})
	case r.Method == http.MethodPost && r.URL.Path == "/orders":
		key := r.Header.Get("Operation-Key")
		if key == "" {
			http.Error(w, "missing operation key", http.StatusBadRequest)
			return
		}
		var req struct {
			Item     int64 `json:"item"`
			Quantity int64 `json:"quantity"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		canonical := strings.TrimSpace(string(mustJSON(req)))
		s.mu.Lock()
		defer s.mu.Unlock()
		if prev, ok := s.results[key]; ok {
			if prev.body != canonical {
				http.Error(w, "conflict", http.StatusConflict)
				return
			}
			_ = json.NewEncoder(w).Encode(prev.result)
			return
		}
		var result Result
		if _, ok := s.known[req.Item]; !ok {
			result = Result{Outcome: Refused, Reason: "unknown_item"}
		} else if req.Quantity < 1 {
			result = Result{Outcome: Refused, Reason: "invalid_quantity"}
		} else {
			s.orders++
			result = Result{Outcome: Received, Order: "0-0"}
		}
		s.results[key] = stored{body: canonical, result: result}
		_ = json.NewEncoder(w).Encode(result)
	default:
		http.NotFound(w, r)
	}
}

func parseItem(text string, item *int64) (int, error) {
	n, err := json.Number(text).Int64()
	if err != nil {
		return 0, err
	}
	*item = n
	return 0, nil
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestContractCopyIsTheNamedSaleFactsCommit(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != contractSHA256 {
		t.Fatalf("contract copy hash %s", hex.EncodeToString(sum[:]))
	}
	source, err := os.ReadFile(filepath.Join("testdata", "SOURCE"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), contractSHA256) {
		t.Fatalf("SOURCE does not name sha256 %s", contractSHA256)
	}
	if !strings.Contains(string(source), contractCommit) {
		t.Fatalf("SOURCE does not name the previous commit %s", contractCommit)
	}
	text := string(body)
	for _, want := range []string{"Operation-Key", "received", "refused", "/items/{item}/availability", "/orders"} {
		if !strings.Contains(text, want) {
			t.Fatalf("contract copy missing %s", want)
		}
	}
	if strings.Contains(text, "reserved") && strings.Contains(text, "/reservations") {
		t.Fatal("contract copy still describes the old reservation API")
	}
}

func TestRetriedOrderHasOneBusinessEffect(t *testing.T) {
	serverState := &contractServer{known: map[int64]int64{7: 1}, results: map[string]stored{}}
	server := httptest.NewServer(serverState)
	t.Cleanup(server.Close)

	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := client.PlaceOrder(ctx, "op-1", 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.PlaceOrder(ctx, "op-1", 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("retry returned %+v, first result %+v", second, first)
	}
	if first.Outcome != Received {
		t.Fatalf("outcome %s", first.Outcome)
	}
	serverState.mu.Lock()
	orders := serverState.orders
	onHand := serverState.known[7]
	serverState.mu.Unlock()
	if orders != 1 {
		t.Fatalf("orders %d, want 1", orders)
	}
	if onHand != 1 {
		t.Fatalf("on hand %d, want 1: an order does not take stock", onHand)
	}
}

func TestOrderAboveStockIsStillReceived(t *testing.T) {
	serverState := &contractServer{known: map[int64]int64{7: 1}, results: map[string]stored{}}
	server := httptest.NewServer(serverState)
	t.Cleanup(server.Close)
	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.PlaceOrder(context.Background(), "op-a", 7, 5)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != Received {
		t.Fatalf("outcome %s", result.Outcome)
	}
}

func TestUnknownItemIsRefused(t *testing.T) {
	serverState := &contractServer{known: map[int64]int64{7: 1}, results: map[string]stored{}}
	server := httptest.NewServer(serverState)
	t.Cleanup(server.Close)
	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.PlaceOrder(context.Background(), "op-b", 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != Refused || result.Reason != "unknown_item" {
		t.Fatalf("result %+v", result)
	}
}

func TestAvailabilityIsAHintAndNeverAPromise(t *testing.T) {
	serverState := &contractServer{known: map[int64]int64{7: 1}, results: map[string]stored{}}
	server := httptest.NewServer(serverState)
	t.Cleanup(server.Close)
	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	hint, err := client.Availability(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if hint.OnHand != 1 || hint.IsPromise {
		t.Fatalf("hint %+v", hint)
	}
}
