package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesReopenOfACaseThatWasNotClosed: DELETE …/closure reopens a
// closed case into new and leaves every other case as it is, answering
// 200 with the case either way (haij: Case#reopen). A case answered in
// not_now or in_progress was therefore not closed and nothing changed,
// and `haij cases reopen` must say so instead of "Reopened case …". A
// case answered in new may have been new before the call, so the
// summary says only that it is open. A closed case's next step is
// reopen, not close.
func TestCasesReopenOfACaseThatWasNotClosed(t *testing.T) {
	const id = "019250f0-1c2e-7000-8000-00000000ca5e"
	var status atomic.Value // the status haij answers the case in
	status.Store("not_now")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"` + id + `","number":7,"subject":"Printer on fire","status":"` + status.Load().(string) + `","priority":"p2",` +
			`"waiting_on":"team","waiting_since":"2026-12-01T10:00:00Z","source":{"kind":"api","id":null,"path":null},` +
			`"contact_id":null,"requester_email":null,"requester_name":null,"locale":null,"assignee":null,` +
			`"first_response_at":null,"resolved_at":null,"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"}}`))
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
	type crumb struct {
		Cmd string `json:"cmd"`
	}
	type envelope struct {
		Summary string  `json:"summary"`
		Crumbs  []crumb `json:"breadcrumbs"`
	}
	cases := func(args ...string) envelope {
		t.Helper()
		var stdout, stderr bytes.Buffer
		factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
			return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
		})
		if exit := casescmd.RunWith(append(args, "--json"), "", false, &stdout, &stderr, factory); exit != 0 {
			t.Fatalf("cases %v: exit=%d stderr=%s", args, exit, stderr.String())
		}
		var env envelope
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("cases %v: not a JSON envelope: %v\n%s", args, err, stdout.String())
		}
		return env
	}

	// Reopening a shelved or an in-progress case changes nothing.
	for _, s := range []string{"not_now", "in_progress"} {
		status.Store(s)
		env := cases("reopen", id)
		if strings.HasPrefix(env.Summary, "Reopened") || !strings.Contains(env.Summary, "not closed") {
			t.Errorf("reopen answered status %s, so the case was not closed and nothing changed; summary = %q", s, env.Summary)
		}
	}

	// A case answered in new was reopened by this call, or was new before
	// it: the answer is the same, so the summary claims neither (#103).
	status.Store("new")
	env := cases("reopen", id)
	if strings.Contains(env.Summary, "not closed") || strings.Contains(strings.ToLower(env.Summary), "reopened") {
		t.Errorf("reopen answered status new, which does not say whether the case was closed; summary = %q", env.Summary)
	}
	if want := "Case #7 " + id + " is open (status new)"; env.Summary != want {
		t.Errorf("reopen answered status new; summary = %q, want %q", env.Summary, want)
	}

	// A closed case: the next step is reopen, and closing it again is none.
	status.Store("done")
	env = cases("close", id)
	var reopen, closeAgain bool
	for _, c := range env.Crumbs {
		reopen = reopen || c.Cmd == "haij cases reopen "+id
		closeAgain = closeAgain || c.Cmd == "haij cases close "+id
	}
	if !reopen || closeAgain {
		t.Errorf("a closed case's breadcrumbs = %+v, want haij cases reopen %s and no haij cases close", env.Crumbs, id)
	}
}
