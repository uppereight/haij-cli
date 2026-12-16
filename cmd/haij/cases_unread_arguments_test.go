package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesCommentAndCreateRefuseWhatTheyCannotRead: `cases comment`
// and `cases create` skipped every argument their parser did not know
// and wrote what was left. --internal=true (which passes the
// unknown-flag check: it reads the name before "=") and -internal
// recorded a public team reply where a note for the team alone was asked
// for, --customer=true the customer's words as the team's, and an
// unquoted text one word of it. A text flag with its value missing (an
// empty shell variable) took the flag after it as the text, so
// `--body --internal` recorded the public reply "--internal". A line of
// a thread is written once: haij has no edit and no delete for it. Such
// a call is refused before any request (or, for a switch given "=true",
// means what it says), as `contacts tag add` refuses a third word.
func TestCasesCommentAndCreateRefuseWhatTheyCannotRead(t *testing.T) {
	const id = "019250f0-1c2e-7000-8000-00000000ca5e"
	type request struct {
		Path string
		Body map[string]map[string]any
	}
	var mu sync.Mutex
	var requests []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := request{Path: r.URL.Path}
		_ = json.Unmarshal(raw, &req.Body)
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		if r.URL.Path == "/api/v1/cases" {
			_, _ = w.Write([]byte(`{"data":{"id":"` + id + `","number":7,"subject":"S","status":"new","priority":"p2","waiting_on":"team",` +
				`"waiting_since":"2026-12-16T09:00:00Z","source":{"kind":"api","id":null,"path":null},"assignee":null,` +
				`"created_at":"2026-12-16T09:00:00Z","updated_at":"2026-12-16T09:00:00Z"}}`))
			return
		}
		c := req.Body["comment"]
		author, _ := c["author"].(string)
		if author == "" {
			author = "team"
		}
		internal, _ := c["internal"].(bool)
		answer, _ := json.Marshal(map[string]any{"data": map[string]any{
			"id": "cm1", "case_id": id, "author": author, "internal": internal, "body": c["body"],
			"membership_id": nil, "created_at": "2026-12-16T09:05:00Z",
		}})
		_, _ = w.Write(answer)
	}))
	defer srv.Close()
	sent := func() []request {
		mu.Lock()
		defer mu.Unlock()
		return append([]request(nil), requests...)
	}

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
	// cases runs one command and returns its exit code and the requests it sent.
	cases := func(args ...string) (int, []request) {
		before := len(sent())
		var stdout, stderr bytes.Buffer
		factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
			return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
		})
		exit := casescmd.RunWith(args, "", false, &stdout, &stderr, factory)
		return exit, sent()[before:]
	}
	const note = "Refund approved, not announced yet"

	// A switch given a value: refused unsent, or taken as the switch.
	for _, tc := range []struct {
		flag, field string
		want        any
	}{
		{"--internal=true", "internal", true},
		{"--customer=true", "author", "customer"},
	} {
		exit, reqs := cases("comment", id, "--body", note, tc.flag)
		refused := exit == 2 && len(reqs) == 0
		honoured := exit == 0 && len(reqs) == 1 && reqs[0].Body["comment"][tc.field] == tc.want
		if !refused && !honoured {
			t.Errorf("comment %s: exit=%d, sent %v; want it refused unsent (exit 2) or sent with %s=%v, never a public team reply",
				tc.flag, exit, reqs, tc.field, tc.want)
		}
	}

	// What no parser reads is refused, never dropped.
	for _, args := range [][]string{
		{"comment", id, "--body", note, "-internal"},
		{"comment", id, "--body", "Refund", "approved"},  // an unquoted --body
		{"create", "--subject", "Printer", "on", "fire"}, // an unquoted --subject
		{"create", "--subject", "Printer on fire", "--body", "It", "smokes"},
		{"comment", id, "--body", "--internal"}, // --body lost its value
		{"create", "--subject", "Printer on fire", "--body", "--no-idempotency"},
	} {
		if exit, reqs := cases(args...); exit != 2 || len(reqs) != 0 {
			t.Errorf("%v: exit=%d, sent %v; want exit 2 and nothing sent", args, exit, reqs)
		}
	}

	// What the parsers do read still goes out.
	for _, tc := range []struct {
		args        []string
		wrap, field string
		want        any
	}{
		{[]string{"comment", id, "--body", note, "--internal"}, "comment", "internal", true},
		{[]string{"comment", "--customer", id, "--body=" + note}, "comment", "author", "customer"},
		{[]string{"create", "--subject", "Printer on fire", "--body=It smokes"}, "case", "body", "It smokes"},
		// A text that starts with dashes goes in the = form.
		{[]string{"comment", id, "--body=--internal"}, "comment", "body", "--internal"},
	} {
		exit, reqs := cases(tc.args...)
		if exit != 0 || len(reqs) != 1 || reqs[0].Body[tc.wrap][tc.field] != tc.want {
			t.Errorf("%v: exit=%d, sent %v; want %s.%s=%v", tc.args, exit, reqs, tc.wrap, tc.field, tc.want)
		}
	}
}
