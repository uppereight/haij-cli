package envcmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Tests for #24 items 4-7 (haij#2569): the company key, allowed domains,
// consent and tags in env pull.

func pullWith(t *testing.T, body string, args ...string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")
	var stdout, stderr bytes.Buffer
	if exit := RunWith(append([]string{"pull"}, args...), "", false, &stdout, &stderr, stubFactory(srv)); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	return stdout.String()
}

const envHead = `{"data":{"plan":"advanced","api_keys":[],"webhooks":[],"plugins":[],` +
	`"sending_domain":{"domain":null,"status":"none","blocker":null,"campaigns":"needs_plan_upgrade"},"reviews":null,"email_layout_exists":false`

func TestEnvPull_SiteSetup(t *testing.T) {
	body := envHead + `,"company_key":"pk_acme_123","allowed_domains":["shop.acme.com","acme.se"],` +
		`"consent":{"installed":true,"enabled":true},` +
		`"tags":[{"kind":"ga4","measurement_id":"G-1A2BCD345E","category":"analytics","source":"tenant"},` +
		`{"kind":"meta_pixel","measurement_id":null,"category":"marketing","source":"meta"}]}}`

	out := pullWith(t, body)
	for _, want := range []string{
		"Site setup:\n",
		"  company_key:     pk_acme_123\n",
		"  allowed_domains: shop.acme.com, acme.se\n",
		"  consent:         enabled (the site shows the cookie banner)\n",
		"Tags:\n  KIND        MEASUREMENT_ID  CATEGORY   SOURCE  SRC  RULES  EDIT_URL\n",
		"  ga4         G-1A2BCD345E    analytics  tenant  -    -      -\n",
		"  meta_pixel  -               marketing  meta    -    -      -\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text dump lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "note:") {
		t.Errorf("a note although consent is enabled:\n%s", out)
	}

	out = pullWith(t, body, "--json")
	for _, want := range []string{`"company_key":"pk_acme_123"`, `"allowed_domains":["shop.acme.com","acme.se"]`,
		`"consent":{"installed":true,"enabled":true}`, `"measurement_id":"G-1A2BCD345E"`, `"measurement_id":null`, `2 tag(s)`} {
		if !strings.Contains(out, want) {
			t.Errorf("--json lacks %s:\n%s", want, out)
		}
	}
}

// TestEnvPull_ConsentOff: tags with no banner earn a note, the case
// that cost #24 a debugging round; no domains reads as none, not blank.
func TestEnvPull_ConsentOff(t *testing.T) {
	for _, c := range []struct {
		consent, want string
	}{
		{`{"installed":true,"enabled":false}`, "installed, switched off (no banner)"},
		{`{"installed":false,"enabled":false}`, "not installed (no banner)"},
	} {
		body := envHead + `,"company_key":"pk","allowed_domains":[],"consent":` + c.consent +
			`,"tags":[{"kind":"ga4","measurement_id":"G-X","category":"analytics","source":"tenant"}]}}`
		out := pullWith(t, body)
		for _, want := range []string{"consent:         " + c.want, "allowed_domains: (none: no outside site can frame a form)", "\nnote: the site loads tags but the Consent app is not enabled"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: text dump lacks %q:\n%s", c.consent, want, out)
			}
		}
		if out := pullWith(t, body, "--json"); !strings.Contains(out, "1 tag(s); the site loads tags but the Consent app is not enabled") {
			t.Errorf("%s: --json summary lacks the note:\n%s", c.consent, out)
		}
	}

	// No tags: nothing waits for consent, so no note.
	out := pullWith(t, envHead+`,"company_key":"pk","allowed_domains":[],"consent":{"installed":false,"enabled":false},"tags":[]}}`)
	if strings.Contains(out, "note:") || !strings.Contains(out, "Tags:\n  (none)\n") {
		t.Errorf("no tags:\n%s", out)
	}
}

// TestEnvPull_SiteSetupNotReported: a haij older than #2569 sends none
// of the four; the text says so and --json gives null, never [] or "".
func TestEnvPull_SiteSetupNotReported(t *testing.T) {
	out := pullWith(t, envHead+`}}`)
	if !strings.Contains(out, "Site setup:\n  (not reported by this haij)\n") || strings.Contains(out, "Tags:") {
		t.Errorf("text dump:\n%s", out)
	}
	out = pullWith(t, envHead+`}}`, "--json")
	if !strings.Contains(out, `"company_key":null,"allowed_domains":null,"consent":null,"tags":null`) {
		t.Errorf("--json:\n%s", out)
	}
	if strings.Contains(out, "tag(s)") {
		t.Errorf("summary counts tags that were not reported:\n%s", out)
	}
}
