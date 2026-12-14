package authcmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #97: browser sign-in's CLI half. Every one runs on a fake.

// signinFake is a haij with browser sign-in: device code and token,
// whoami, entitlements and the revoke. revokeStatus is what DELETE
// /oauth/device/token answers; tokens lists the device-flow answers in
// order (the last repeats).
type signinFake struct {
	mu           sync.Mutex
	revokeStatus int
	revoked      []string // the Bearer of each DELETE
	agents       []string // the User-Agent of each device-flow request
	tokens       []fakeAnswer
	tokenHits    int
	cli          bool
	slug         string
}

type fakeAnswer struct {
	status     int
	body       string
	retryAfter string
}

func (f *signinFake) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/device/code", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.agents = append(f.agents, r.Header.Get("User-Agent"))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"device_code":"dc","user_code":"BCDF-GHJK","verification_uri":"https://app.haij.eu/oauth/device",` +
			`"verification_uri_complete":"https://app.haij.eu/oauth/device?user_code=BCDF-GHJK","interval":5,"expires_in":600}`))
	})
	mux.HandleFunc("/oauth/device/token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodDelete {
			f.revoked = append(f.revoked, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			f.agents = append(f.agents, r.Header.Get("User-Agent"))
			switch f.revokeStatus {
			case 204:
				w.WriteHeader(204)
			case 404:
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(404)
				_, _ = w.Write([]byte("<html>The page you were looking for doesn't exist.</html>"))
			default:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(f.revokeStatus)
				code := map[int]string{400: "unsupported_token_type", 401: "invalid_token"}[f.revokeStatus]
				_, _ = w.Write([]byte(`{"error":"` + code + `"}`))
			}
			return
		}
		f.agents = append(f.agents, r.Header.Get("User-Agent"))
		a := f.tokens[min(f.tokenHits, len(f.tokens)-1)]
		f.tokenHits++
		if a.retryAfter != "" {
			w.Header().Set("Retry-After", a.retryAfter)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_, _ = w.Write([]byte(a.body))
	})
	mux.HandleFunc("/api/v1/whoami", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"company_id":"c1","company_slug":"` + f.slug + `","plan":"advanced_v1","scopes":["read","write"]}}`))
	})
	mux.HandleFunc("/api/v1/entitlements", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if f.cli {
			_, _ = w.Write([]byte(`{"data":{"cli":true,"mcp":true,"reason":"plan_entitled"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"cli":false,"mcp":false,"reason":"plan_not_entitled"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	installFactory(t, srv)
	prevOpener := SetDeviceFlowBrowserOpener(func(string) error { return nil })
	t.Cleanup(func() { SetDeviceFlowBrowserOpener(prevOpener) })
	return srv
}

const tokenOK = `{"access_token":"haij_new","token_type":"Bearer","scope":"read write","company_id":"c1"}`

// withProfile writes a profile "acme" holding token for workspace slug.
func withProfile(t *testing.T, baseURL, token, slug string) {
	t.Helper()
	cfg := &profile.Config{
		Profiles: map[string]*profile.Profile{
			"acme": {BaseURL: baseURL, Token: token, CompanySlug: slug, Plan: "advanced_v1"},
		},
		DefaultProfile: "acme",
	}
	if err := profile.Save(cfg); err != nil {
		t.Fatal(err)
	}
}

func tokenOf(t *testing.T, name string) string {
	t.Helper()
	cfg, err := profile.Load()
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Profiles[name]; p != nil {
		return p.Token
	}
	return ""
}

// TestLogoutRevokes: logout sends DELETE /oauth/device/token with the
// profile's key, says what haij answered, and clears the token whatever
// the answer.
func TestLogoutRevokes(t *testing.T) {
	cases := []struct {
		status  int
		server  string
		revoked bool
		says    string
	}{
		{204, "revoked", true, "the key was revoked on the server"},
		{400, "not_a_login_key", false, "the key is still active on the server: it was not made by a browser sign-in"},
		{401, "unknown_key", false, "haij no longer accepts the key"},
		{404, "not_offered", false, "this server does not offer browser sign-in, so it revokes nothing"},
	}
	for _, c := range cases {
		t.Run(c.server, func(t *testing.T) {
			freshConfig(t)
			f := &signinFake{revokeStatus: c.status}
			srv := f.server(t)
			withProfile(t, srv.URL, "haij_old", "acme")

			var stdout, stderr bytes.Buffer
			if exit := Run([]string{"logout", "--json"}, "", false, &stdout, &stderr); exit != 0 {
				t.Fatalf("exit=%d out=%s err=%s", exit, stdout.String(), stderr.String())
			}
			if len(f.revoked) != 1 || f.revoked[0] != "haij_old" {
				t.Errorf("revoke requests = %v", f.revoked)
			}
			var env struct {
				Summary string         `json:"summary"`
				Data    map[string]any `json:"data"`
			}
			_ = json.Unmarshal(stdout.Bytes(), &env)
			if env.Data["server"] != c.server || env.Data["revoked"] != c.revoked || !strings.Contains(env.Summary, c.says) {
				t.Errorf("answer = %s", stdout.String())
			}
			if c.revoked == false && c.status != 401 && !strings.Contains(env.Summary, "Settings → API keys") {
				t.Errorf("no way to revoke the key named: %s", env.Summary)
			}
			if strings.Contains(stdout.String(), "<html>") {
				t.Errorf("an HTML body reached the user: %s", stdout.String())
			}
			if tok := tokenOf(t, "acme"); tok != "" {
				t.Errorf("token not cleared: %q", tok)
			}
		})
	}

	// haij unreachable: cleared all the same, and said so.
	freshConfig(t)
	withProfile(t, "http://127.0.0.1:1", "haij_old", "acme")
	prev := SetClientFactory(DefaultClientFactory) // the real client, at a closed port
	t.Cleanup(func() { SetClientFactory(prev) })
	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"logout"}, "", false, &stdout, &stderr); exit != 0 || !strings.Contains(stdout.String(), "could not reach haij to revoke the key") || tokenOf(t, "acme") != "" {
		t.Errorf("unreachable: exit=%d out=%s", exit, stdout.String())
	}
}

// TestLoginRevokesThePreviousKey: signing in again to a profile revokes
// the key it held once the new one is saved; the same key again is
// kept; another workspace is named.
func TestLoginRevokesThePreviousKey(t *testing.T) {
	freshConfig(t)
	f := &signinFake{revokeStatus: 204, cli: true, slug: "acme", tokens: []fakeAnswer{{200, tokenOK, ""}}}
	srv := f.server(t)
	withProfile(t, srv.URL, "haij_old", "acme")
	prevSleep := SetDeviceFlowSleep(func(time.Duration) {})
	t.Cleanup(func() { SetDeviceFlowSleep(prevSleep) })

	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"login", "--base-url", srv.URL, "--profile", "acme", "--json"}, "", false, &stdout, &stderr); exit != 0 {
		t.Fatalf("exit=%d out=%s err=%s", exit, stdout.String(), stderr.String())
	}
	if len(f.revoked) != 1 || f.revoked[0] != "haij_old" || tokenOf(t, "acme") != "haij_new" {
		t.Errorf("revoked=%v token=%q", f.revoked, tokenOf(t, "acme"))
	}
	out := stdout.String()
	if !strings.Contains(out, `"previous_key":"revoked"`) || !strings.Contains(out, "the profile's previous key was revoked on the server") || !strings.Contains(out, `"signed_in":"browser"`) {
		t.Errorf("answer = %s", out)
	}

	// The same key again: nothing revoked.
	stdout.Reset()
	if exit := Run([]string{"login", "--base-url", srv.URL, "--profile", "acme", "--api-key", "haij_new", "--json"}, "", false, &stdout, &stderr); exit != 0 {
		t.Fatalf("same key: exit=%d", exit)
	}
	if len(f.revoked) != 1 || strings.Contains(stdout.String(), "previous_key") {
		t.Errorf("same key revoked: %v %s", f.revoked, stdout.String())
	}

	// Another workspace into the same profile: the answer says so.
	f.slug = "other"
	stdout.Reset()
	Run([]string{"login", "--base-url", srv.URL, "--profile", "acme", "--api-key", "haij_other", "--json"}, "", false, &stdout, &stderr)
	if !strings.Contains(stdout.String(), "The profile was workspace acme before; keep one profile per workspace with --profile") {
		t.Errorf("workspace change not named: %s", stdout.String())
	}
}

// TestLoginRevokesADroppedKey: a key browser sign-in made is revoked
// when the login stops before a profile holds it (here the plan has no
// CLI access); a pasted key is never revoked.
func TestLoginRevokesADroppedKey(t *testing.T) {
	freshConfig(t)
	f := &signinFake{revokeStatus: 204, cli: false, slug: "acme", tokens: []fakeAnswer{{200, tokenOK, ""}}}
	srv := f.server(t)
	prevSleep := SetDeviceFlowSleep(func(time.Duration) {})
	t.Cleanup(func() { SetDeviceFlowSleep(prevSleep) })

	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"login", "--base-url", srv.URL, "--json"}, "", false, &stdout, &stderr); exit != 3 {
		t.Fatalf("exit=%d out=%s", exit, stdout.String())
	}
	if len(f.revoked) != 1 || f.revoked[0] != "haij_new" {
		t.Errorf("dropped key not revoked: %v", f.revoked)
	}
	Run([]string{"login", "--base-url", srv.URL, "--api-key", "haij_pasted", "--json"}, "", false, &stdout, &stderr)
	if len(f.revoked) != 1 {
		t.Errorf("a pasted key was revoked: %v", f.revoked)
	}
}

// TestDeviceFlowUserAgentAnd429: the device-flow requests name the
// program; a 429 while polling slows down (honouring Retry-After) and
// the login goes on.
func TestDeviceFlowUserAgentAnd429(t *testing.T) {
	freshConfig(t)
	f := &signinFake{revokeStatus: 204, cli: true, slug: "acme", tokens: []fakeAnswer{
		{400, `{"error":"authorization_pending"}`, ""},
		{429, `{"error":"rate_limited"}`, "30"},
		{429, `<html>Too Many Requests</html>`, ""},
		{200, tokenOK, ""},
	}}
	srv := f.server(t)
	var sleeps []time.Duration
	prevSleep := SetDeviceFlowSleep(func(d time.Duration) { sleeps = append(sleeps, d) })
	t.Cleanup(func() { SetDeviceFlowSleep(prevSleep) })
	prevVersion := Version
	Version = "9.9.9"
	t.Cleanup(func() { Version = prevVersion })

	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"login", "--base-url", srv.URL, "--json"}, "", false, &stdout, &stderr); exit != 0 {
		t.Fatalf("exit=%d out=%s err=%s", exit, stdout.String(), stderr.String())
	}
	// pending: 5 s; 429 with Retry-After 30: 30 s (interval now 10 s);
	// 429 without: 15 s.
	if want := []time.Duration{5 * time.Second, 30 * time.Second, 15 * time.Second}; len(sleeps) != 3 || sleeps[0] != want[0] || sleeps[1] != want[1] || sleeps[2] != want[2] {
		t.Errorf("sleeps = %v, want %v", sleeps, want)
	}
	want := "haij-cli/9.9.9 (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
	for i, a := range f.agents {
		if a != want {
			t.Errorf("request %d User-Agent = %q, want %q", i, a, want)
		}
	}
	if len(f.agents) != 5 {
		t.Errorf("device-flow requests = %d, want 5", len(f.agents))
	}
	if !strings.Contains(stderr.String(), "Opened the sign-in page in your browser") {
		t.Errorf("stderr = %s", stderr.String())
	}
}

// TestDeviceFlowErrorHidesHTML: an unexpected answer is named by its
// status (and error code when JSON), never by an HTML body.
func TestDeviceFlowErrorHidesHTML(t *testing.T) {
	freshConfig(t)
	f := &signinFake{tokens: []fakeAnswer{{502, `<html><body>Bad gateway</body></html>`, ""}}}
	srv := f.server(t)
	prevSleep := SetDeviceFlowSleep(func(time.Duration) {})
	t.Cleanup(func() { SetDeviceFlowSleep(prevSleep) })
	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"login", "--base-url", srv.URL, "--json"}, "", false, &stdout, &stderr); exit != 1 {
		t.Fatalf("exit=%d", exit)
	}
	if !strings.Contains(stdout.String(), "device/token: HTTP 502") || strings.Contains(stdout.String(), "Bad gateway") {
		t.Errorf("out = %s", stdout.String())
	}
}

// TestOpenBrowserOnlyHTTP: the opener refuses anything but an http(s)
// URL, so a server cannot make it launch something else.
func TestOpenBrowserOnlyHTTP(t *testing.T) {
	for _, u := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "https://", "/oauth/device"} {
		if err := defaultOpenBrowser(u); err == nil {
			t.Errorf("%q: opened", u)
		}
	}
	if !regexp.MustCompile(`^haij-cli/\S+ \(\w+/\w+\)$`).MatchString(userAgent()) {
		t.Errorf("userAgent() = %q", userAgent())
	}
}
