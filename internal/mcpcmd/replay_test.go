package mcpcmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/idemfake"
)

// TestMCPCreateEntryReplayIsMarked pins #47 for the MCP tools: a second
// haij_create_entry with the same external_id is answered from haij's
// Idempotency-Key cache (200 where a create answers 201), and the result
// says so instead of reading as a new entry.
func TestMCPCreateEntryReplayIsMarked(t *testing.T) {
	var mu sync.Mutex
	created := 0
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		created++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"id":"e1","form_id":"f1","submitted_at":"2026-12-06T00:00:00Z","response_data":{}}}`))
	})
	srv := httptest.NewServer(idemfake.Wrap(backend))
	defer srv.Close()
	h := newToolCallHandler(client.New(client.Config{BaseURL: srv.URL, Token: "t"}))
	call := func() map[string]any {
		t.Helper()
		res, err := h(context.Background(), "haij_create_entry", map[string]any{
			"form_id": "f1", "external_id": "ext-1", "data": map[string]any{"a": "b"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.(map[string]any)
	}

	first := call()
	if _, ok := first["_meta"]; ok || len(first["content"].([]map[string]any)) != 1 {
		t.Errorf("a fresh create is marked: %v", first)
	}
	second := call()
	meta, _ := second["_meta"].(map[string]any)
	content := second["content"].([]map[string]any)
	if meta["haij/replayed"] != true || len(content) != 2 || !strings.HasPrefix(content[1]["text"].(string), "Replayed:") {
		t.Errorf("replay not marked: %v", second)
	}
	if created != 1 {
		t.Errorf("created %d entries, want 1", created)
	}
}
