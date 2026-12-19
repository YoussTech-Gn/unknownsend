package inventory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// contractServer is a test server built from the local contract copy. It stores
// each operation key with its result.
type contractServer struct {
	mu      sync.Mutex
	stock   int
	results map[string]Result
	effects int
}

func (s *contractServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/availability":
		s.mu.Lock()
		available := s.stock
		s.mu.Unlock()
		if err := json.NewEncoder(w).Encode(map[string]any{"item": r.URL.Query().Get("item"), "available": available}); err != nil {
			return
		}
	case r.Method == http.MethodPost && r.URL.Path == "/reservations":
		key := r.Header.Get("Operation-Key")
		if key == "" {
			http.Error(w, "missing operation key", http.StatusBadRequest)
			return
		}
		var req struct {
			Item     string `json:"item"`
			Quantity int    `json:"quantity"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if stored, ok := s.results[key]; ok {
			if err := json.NewEncoder(w).Encode(stored); err != nil {
				return
			}
			return
		}
		outcome := Refused
		if s.stock >= req.Quantity {
			s.stock -= req.Quantity
			outcome = Reserved
			s.effects++
		}
		stored := Result{OperationKey: key, Outcome: outcome}
		s.results[key] = stored
		if err := json.NewEncoder(w).Encode(stored); err != nil {
			return
		}
	default:
		http.NotFound(w, r)
	}
}

func TestContractCopyNamesOperationKeyAndOutcomes(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{"Operation-Key", "reserved", "refused", "/availability", "/reservations"} {
		if !strings.Contains(text, want) {
			t.Fatalf("contract copy missing %s", want)
		}
	}
}

func TestRetriedReservationHasOneBusinessEffect(t *testing.T) {
	serverState := &contractServer{stock: 1, results: make(map[string]Result)}
	server := httptest.NewServer(serverState)
	t.Cleanup(server.Close)

	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := client.Reserve(ctx, "op-1", "rice", 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.Reserve(ctx, "op-1", "rice", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("retry returned %+v, first result %+v", second, first)
	}
	if first.Outcome != Reserved {
		t.Fatalf("outcome %s", first.Outcome)
	}
	serverState.mu.Lock()
	effects := serverState.effects
	stock := serverState.stock
	serverState.mu.Unlock()
	if effects != 1 {
		t.Fatalf("reservation effects %d, want 1", effects)
	}
	if stock != 0 {
		t.Fatalf("stock %d, want 0", stock)
	}
}

func TestDifferentKeysAreSeparateReservations(t *testing.T) {
	serverState := &contractServer{stock: 1, results: make(map[string]Result)}
	server := httptest.NewServer(serverState)
	t.Cleanup(server.Close)
	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := client.Reserve(ctx, "op-a", "rice", 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.Reserve(ctx, "op-b", "rice", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.Outcome != Reserved || second.Outcome != Refused {
		t.Fatalf("outcomes %s then %s", first.Outcome, second.Outcome)
	}
}
