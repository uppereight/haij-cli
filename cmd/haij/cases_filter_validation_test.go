package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesListRejectsInvalidEnumFilters: haij ignores a status or
// waiting_on it does not know, so a typo such as --status=closed would
// list every case and exit 0. It is refused before any request.
func TestCasesListRejectsInvalidEnumFilters(t *testing.T) {
	var mu sync.Mutex
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent++
		mu.Unlock()
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/cases" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"019250f0-1c2e-7000-8000-0000000000b2","number":8,"subject":"Login loop","status":"new","priority":"p2",` +
			`"waiting_on":"customer","waiting_since":"2026-12-02T10:00:00Z","source":{"kind":"manual","id":null,"path":null},` +
			`"contact_id":null,"requester_email":null,"requester_name":null,"locale":null,"assignee":null,` +
			`"first_response_at":null,"resolved_at":null,"created_at":"2026-12-02T10:00:00Z","updated_at":"2026-12-02T10:00:00Z"}],"has_more":false}`))
	}))
	defer srv.Close()

	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	if err := profile.Save(&profile.Config{
		Profiles:       map[string]*profile.Profile{"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"}},
		DefaultProfile: "default",
	}); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})

	for _, flag := range []string{"--status=closed", "--waiting-on=staff"} {
		var stdout, stderr bytes.Buffer
		if exit := casescmd.RunWith([]string{"list", flag, "--json"}, "", false, &stdout, &stderr, factory); exit != 2 {
			t.Errorf("%s: exit=%d, want 2", flag, exit)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if sent != 0 {
		t.Errorf("sent %d requests, want none", sent)
	}
}
