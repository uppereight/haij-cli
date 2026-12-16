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

// TestCasesErrorTextIsTerminalSafe: every server text `haij cases`
// prints for a person goes through cmdutil.TerminalSafe. A refusal's
// field lines did, its message did not: an escape sequence or a bidi
// override in an API error reached the terminal as it was.
func TestCasesErrorTextIsTerminalSafe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":{"code":"validation_failed","message":"Case \u001b[31mvalidation\u001b[0m failed.",` +
				`"details":{"subject":["is \u001b[2Jtoo long"]}}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"Case ‮not found‬.\u0007"}}`))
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

	for _, tc := range []struct {
		args []string
		exit int
		want []string // what the refusal still says
	}{
		{[]string{"create", "--subject", "S"}, 1, []string{"validation", "failed", "subject: is", "too long"}},
		{[]string{"get", "019250f0-1c2e-7000-8000-00000000ca5e"}, 5, []string{"Case", "not found"}},
	} {
		var stdout, stderr bytes.Buffer
		factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
			return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
		})
		exit := casescmd.RunWith(tc.args, "", false, &stdout, &stderr, factory)
		out := stdout.String() + stderr.String()
		if exit != tc.exit {
			t.Errorf("%v: exit=%d, want %d", tc.args, exit, tc.exit)
		}
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v: output lacks %q: %q", tc.args, w, out)
			}
		}
		for _, r := range out {
			// A line break between the message and its field lines is the CLI's own.
			if r == '\n' {
				continue
			}
			if r < 0x20 || r == 0x7f || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
				t.Errorf("%v: the error text carries %U to the terminal: %q", tc.args, r, out)
				break
			}
		}
	}
}
