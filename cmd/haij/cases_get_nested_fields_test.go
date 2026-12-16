package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesGetShowsSourcePathAndAssigneeMembershipID: the text detail
// view prints the source's path and the assignee's membership id, which
// --json carries too.
func TestCasesGetShowsSourcePathAndAssigneeMembershipID(t *testing.T) {
	const id = "019250f0-1c2e-7000-8000-00000000ca5e"
	cs := `{"id":"` + id + `","number":7,"subject":"Printer on fire","status":"in_progress","priority":"p1",` +
		`"waiting_on":"team","waiting_since":"2026-12-01T10:00:00Z","source":{"kind":"chat","id":"chat1","path":"/chats/chat1"},` +
		`"contact_id":null,"requester_email":"e@example.com","requester_name":"Eve","locale":"sv",` +
		`"assignee":{"membership_id":"m1","email":"ada@example.com"},"first_response_at":null,"resolved_at":null,` +
		`"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/cases/"+id {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":` + cs + `}`))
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
	if exit := casescmd.RunWith([]string{"get", id}, "", false, &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	out := stdout.String()
	for _, field := range []string{"/chats/chat1", "m1"} {
		if !strings.Contains(out, field) {
			t.Errorf("missing %q in formatted case:\n%s", field, out)
		}
	}
}
