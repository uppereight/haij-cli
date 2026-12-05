package brandcmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

func configHome(t *testing.T) {
	t.Helper()
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "") // an exported key would outrank this config
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	cfg := &profile.Config{
		Profiles: map[string]*profile.Profile{
			"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"},
		},
		DefaultProfile: "default",
	}
	if err := profile.Save(cfg); err != nil {
		t.Fatalf("save profile: %v", err)
	}
}

func run(t *testing.T, srv *httptest.Server, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})
	exit := RunWith(args, "", false, &stdout, &stderr, factory)
	return exit, stdout.String(), stderr.String()
}

func serve(t *testing.T, status int, body string) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

const brandJSON = `{"data":{"core":{"accent":"#2563eb","font":"Inter, sans-serif","radius":"8px",` +
	`"components":{"button":{"background":"#2563eb","text":"#ffffff"},"card":{"radius":"12px"}}},` +
	`"plugins":{"reviews":{"accent":"#ff9900"}},"logo_url":"https://cdn.example.com/logo.png"}}`

func TestBrandGet(t *testing.T) {
	srv, seen := serve(t, 200, brandJSON)
	configHome(t)

	exit, out, errOut := run(t, srv, "get")
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	if (*seen)[0] != "GET /api/v1/brand" {
		t.Errorf("request = %v", *seen)
	}
	for _, want := range []string{
		"logo_url: https://cdn.example.com/logo.png",
		"  accent: #2563eb",
		"  font: Inter, sans-serif",
		`  button: {"background":"#2563eb","text":"#ffffff"}`,
		"plugins: reviews",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "  components:") {
		t.Errorf("components printed as a token:\n%s", out)
	}

	exit, out, _ = run(t, srv, "get", "--json")
	if exit != 0 {
		t.Fatalf("--json exit=%d", exit)
	}
	var env struct {
		OK      bool         `json:"ok"`
		Data    client.Brand `json:"data"`
		Summary string       `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if !env.OK || env.Data.LogoURL == nil || env.Data.Plugins["reviews"] == nil || env.Summary != "Brand: 3 core tokens, 1 plugin" {
		t.Errorf("--json = %s", out)
	}
}

func TestBrandBlank(t *testing.T) {
	srv, _ := serve(t, 200, `{"data":{"core":{},"plugins":{},"logo_url":null}}`)
	configHome(t)
	exit, out, _ := run(t, srv, "get")
	if exit != 0 {
		t.Fatalf("exit=%d", exit)
	}
	for _, want := range []string{"logo_url: (none)", "(no token set: the blank brand)", "plugins: (none)"} {
		if !strings.Contains(out, want) {
			t.Errorf("blank brand lacks %q:\n%s", want, out)
		}
	}
}

func TestBrandTerminalSafe(t *testing.T) {
	srv, _ := serve(t, 200, `{"data":{"core":{"font":"a\u001b[2Jb"},"plugins":{},"logo_url":null}}`)
	configHome(t)
	_, out, _ := run(t, srv, "get")
	if strings.Contains(out, "\x1b") {
		t.Errorf("an escape reached the terminal: %q", out)
	}
}

func TestBrandUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if exit := RunWith([]string{"set"}, "", false, &stdout, &stderr, nil); exit != 2 || !strings.Contains(stderr.String(), `unknown subcommand "set"`) {
		t.Errorf("brand set: exit=%d stderr=%s", exit, stderr.String())
	}
	stdout.Reset()
	if exit := RunWith([]string{"get", "--help"}, "", false, &stdout, &stderr, nil); exit != 0 || !strings.Contains(stdout.String(), "haij brand") {
		t.Errorf("brand get --help: exit=%d out=%s", exit, stdout.String())
	}
}

func TestBrandUnauthorized(t *testing.T) {
	srv, _ := serve(t, 401, `{"error":{"code":"unauthorized","message":"Invalid API key."}}`)
	configHome(t)
	if exit, _, _ := run(t, srv, "get"); exit != 4 {
		t.Errorf("401 exit=%d, want 4", exit)
	}
}
