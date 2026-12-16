package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesCreateReplayPreservesExplicitProfile: a create run with
// --profile answers a replay with commands to check the case and to open
// it again. Without the profile, pasted into the same shell they reach
// the default profile's workspace, and the retry can open a case there.
func TestCasesCreateReplayPreservesExplicitProfile(t *testing.T) {
	const id = "019250f0-1c2e-7000-8000-00000000ca5e"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/cases" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Idempotent-Replayed", "true")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"id":"` + id + `","number":7,"subject":"Printer on fire","status":"in_progress","priority":"p1",` +
			`"waiting_on":"team","waiting_since":"2026-12-01T10:00:00Z","source":{"kind":"api","id":null,"path":null},` +
			`"contact_id":null,"requester_email":"e@example.com","requester_name":"Eve","locale":"sv",` +
			`"assignee":{"membership_id":"m1","email":"ada@example.com"},"first_response_at":null,"resolved_at":null,` +
			`"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"}}`))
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

	var stdout, stderr bytes.Buffer
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})
	exit := casescmd.RunWith([]string{"create", "--profile", "default", "--subject", "S", "--json"}, "", false, &stdout, &stderr, factory)
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	var env struct {
		Replayed bool `json:"replayed"`
		Crumbs   []struct {
			Cmd string `json:"cmd"`
		} `json:"breadcrumbs"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("not a JSON envelope: %v\n%s", err, stdout.String())
	}
	if !env.Replayed || len(env.Crumbs) < 2 {
		t.Fatalf("missing replay breadcrumbs: %s", stdout.String())
	}
	for _, crumb := range env.Crumbs[:2] {
		if !strings.Contains(crumb.Cmd, "--profile") || !strings.Contains(crumb.Cmd, "default") {
			t.Errorf("replay breadcrumb dropped explicit profile: %q", crumb.Cmd)
		}
	}
}
