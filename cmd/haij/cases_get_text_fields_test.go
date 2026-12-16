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

// TestCasesGetTextPrintsMembershipIDAndSourcePath: `haij cases get <id>`
// prints the case's fields for a person. Two were left out: the
// assignee's membership_id, the only value `cases list
// --assigned-membership-id` and `cases assign --membership-id` take
// (nothing lists members over the API, so a case is where a person reads
// it), and source.path, the way back to the record the case came from.
func TestCasesGetTextPrintsMembershipIDAndSourcePath(t *testing.T) {
	const (
		id         = "019250f0-1c2e-7000-8000-00000000ca5e"
		membership = "019250f0-aaaa-7000-8000-0000000000a1"
		sourceID   = "019250f0-bbbb-7000-8000-0000000000b2"
		sourcePath = "/chats/019250f0-bbbb-7000-8000-0000000000b2"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"` + id + `","number":7,"subject":"Printer on fire","status":"in_progress","priority":"p1",` +
			`"waiting_on":"team","waiting_since":"2026-12-01T10:00:00Z",` +
			`"source":{"kind":"chat","id":"` + sourceID + `","path":"` + sourcePath + `"},` +
			`"contact_id":null,"requester_email":"e@example.com","requester_name":"Eve","locale":"sv",` +
			`"assignee":{"membership_id":"` + membership + `","email":"ada@example.com"},` +
			`"first_response_at":null,"resolved_at":null,"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"}}`))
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
		t.Fatalf("get exit=%d stderr=%s", exit, stderr.String())
	}
	out := stdout.String()
	var missing []string
	for _, f := range [][2]string{
		{"the assignee's email", "ada@example.com"},
		{"the assignee's membership_id", membership},
		{"source.kind", "chat"},
		{"source.id", sourceID},
		{"source.path", sourcePath},
	} {
		if !strings.Contains(out, f[1]) {
			missing = append(missing, f[0]+" ("+f[1]+")")
		}
	}
	if len(missing) > 0 {
		t.Errorf("get does not print %s:\n%s", strings.Join(missing, ", "), out)
	}
}
