package mcpcmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
)

// TestWorkspaceReadTools pins #49: haij_get_env, haij_get_brand and
// haij_get_email_layout read the endpoints haij env pull, haij brand get
// and haij layout get read, and a missing layout says what makes one.
func TestWorkspaceReadTools(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/env":
			_, _ = w.Write([]byte(`{"data":{"plan":"advanced","api_keys":[{"label":"ci","prefix":"haij_abc***"}],"webhooks":[],"plugins":[],"email_layout_exists":false}}`))
		case "/api/v1/brand":
			_, _ = w.Write([]byte(`{"data":{"core":{"tokens":{}},"plugins":{},"logo_url":null}}`))
		case "/api/v1/email_layout":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"No company email layout."}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	h := newToolCallHandler(client.New(client.Config{BaseURL: srv.URL, Token: "t"}))

	res, err := h(context.Background(), "haij_get_env", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.(map[string]any)["content"].([]map[string]any)[0]["text"].(string); !strings.Contains(text, `"plan": "advanced"`) || !strings.Contains(text, "haij_abc***") {
		t.Errorf("env: %s", text)
	}
	if _, err := h(context.Background(), "haij_get_brand", map[string]any{}); err != nil {
		t.Errorf("brand: %v", err)
	}
	_, err = h(context.Background(), "haij_get_email_layout", map[string]any{})
	if codeOf(err) != "not_found" || !strings.Contains(err.Error(), "email builder first opens") {
		t.Errorf("missing layout: %v", err)
	}
	want := "GET /api/v1/env,GET /api/v1/brand,GET /api/v1/email_layout"
	if strings.Join(paths, ",") != want {
		t.Errorf("requests = %v, want %s", paths, want)
	}
}
