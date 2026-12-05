package layoutcmd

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

const layoutJSON = `{"data":{"id":"019250f0-1c2e-7000-8000-00000000aaaa","design":{"background_color":"#f9fafb"},` +
	`"blocks":[{"id":"b1","zone":"footer","type":"text"},{"id":"b2","zone":"header","type":"image"},{"id":"b3","zone":"footer","type":"social"}],` +
	`"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-02T00:00:00Z"}}`

func TestLayoutGet(t *testing.T) {
	srv, seen := serve(t, 200, layoutJSON)
	configHome(t)

	exit, out, errOut := run(t, srv, "get")
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	if (*seen)[0] != "GET /api/v1/email_layout" {
		t.Errorf("request = %v", *seen)
	}
	for _, want := range []string{
		"id:         019250f0-1c2e-7000-8000-00000000aaaa",
		`design:     {"background_color":"#f9fafb"}`,
		"blocks:     3 (header 1, footer 2)",
		"updated_at: 2026-12-02T00:00:00Z",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}

	exit, out, _ = run(t, srv, "get", "--json")
	if exit != 0 {
		t.Fatalf("--json exit=%d", exit)
	}
	var env struct {
		Data    client.EmailLayout `json:"data"`
		Summary string             `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Data.Blocks) != 3 || env.Data.Design["background_color"] != "#f9fafb" || !strings.Contains(env.Summary, "3 blocks (header 1, footer 2)") {
		t.Errorf("--json = %s", out)
	}
}

// TestLayoutNone: a workspace without a layout answers 404, which exits 5
// and says what makes one; the CLI never asks the server to create it.
func TestLayoutNone(t *testing.T) {
	srv, seen := serve(t, 404, `{"error":{"code":"not_found","message":"This workspace has no email layout yet."}}`)
	configHome(t)

	exit, _, errOut := run(t, srv, "get")
	if exit != 5 || !strings.Contains(errOut, "no email layout yet") || !strings.Contains(errOut, "email builder first opens") {
		t.Errorf("exit=%d stderr=%s", exit, errOut)
	}
	exit, out, _ := run(t, srv, "get", "--json")
	if exit != 5 || !strings.Contains(out, `"code":"not_found"`) {
		t.Errorf("--json: exit=%d out=%s", exit, out)
	}
	for _, r := range *seen {
		if r != "GET /api/v1/email_layout" {
			t.Errorf("unexpected request %s", r)
		}
	}
}

func TestLayoutBlankDesignAndNoBlocks(t *testing.T) {
	srv, _ := serve(t, 200, `{"data":{"id":"l1","design":{},"blocks":[],"created_at":"x","updated_at":"y"}}`)
	configHome(t)
	_, out, _ := run(t, srv, "get")
	if !strings.Contains(out, "follows the workspace brand") || !strings.Contains(out, "blocks:     0 (none)") {
		t.Errorf("blank layout:\n%s", out)
	}
}

func TestLayoutUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if exit := RunWith([]string{"create"}, "", false, &stdout, &stderr, nil); exit != 2 {
		t.Errorf("layout create: exit=%d", exit)
	}
	if exit := RunWith(nil, "", false, &stdout, &stderr, nil); exit != 0 || !strings.Contains(stdout.String(), "haij layout") {
		t.Errorf("layout: exit=%d out=%s", exit, stdout.String())
	}
}
