package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesUpdateRefusesDoneBeforeEntitlementRequest: a refusal is made
// before any request, the entitlement re-check among them. With a stale
// entitlement cache `update --status done` asked /api/v1/entitlements
// first, and a failure there hid the pointer to `close`.
func TestCasesUpdateRefusesDoneBeforeEntitlementRequest(t *testing.T) {
	const id = "019250f0-1c2e-7000-8000-00000000ca5e"
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/entitlements" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"cli":true}}`))
	}))
	defer srv.Close()

	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "")
	if err := profile.Save(&profile.Config{
		Profiles:       map[string]*profile.Profile{"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"}},
		DefaultProfile: "default",
	}); err != nil {
		t.Fatalf("save profile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})
	exit := casescmd.RunWith([]string{"update", id, "--status", "done", "--json"}, "", false, &stdout, &stderr, factory)
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("not a JSON envelope: %v\n%s", err, stdout.String())
	}
	if exit != 2 || env.Error.Code != "validation_failed" {
		t.Fatalf("exit=%d out=%s", exit, stdout.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if n := len(seen); n != 0 {
		t.Errorf("local refusal made %d HTTP request(s), want none: %v", n, seen)
	}
}
