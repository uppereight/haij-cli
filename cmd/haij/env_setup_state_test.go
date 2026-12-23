package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envcmd"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #111: the setup state and addresses of the apps and tags, the
// loader advice and haij's warnings reach env pull, the GA4 tag add and
// the two MCP tools. A null setup_complete means "not judged" and is never
// told as a missing setup.

const (
	envSetupApps    = "https://app.haij.eu/c/acme/apps/"
	envSetupTagPage = "https://app.haij.eu/c/acme/settings/tracking_tags/"
	envSetupScanner = "https://app.haij.eu/c/acme/apps/consent/scanner"
	envSetupMessage = "2 hosts are loaded by your site's HTML and by haij. Remove them from the HTML: " + envSetupScanner

	// Three apps: set up, not set up, and one haij does not judge.
	envSetupPlugins = `{"key":"google_analytics","name":"Analytics","version":3,"installed_at":"2026-04-01T12:00:00Z","settings_url":"` + envSetupApps + `google_analytics/settings","setup_complete":true,"setup_url":"` + envSetupApps + `google_analytics/credentials"},` +
		`{"key":"ads","name":"Ads","version":2,"installed_at":"2026-04-02T12:00:00Z","settings_url":"` + envSetupApps + `ads/settings","setup_complete":false,"setup_url":"` + envSetupApps + `ads/credentials"},` +
		`{"key":"feedback","name":"Feedback","version":1,"installed_at":"2026-04-03T12:00:00Z","settings_url":"` + envSetupApps + `feedback/settings","setup_complete":null,"setup_url":null}`

	// Three tags: with rules, with none, and a kind that sends no events.
	envSetupTags = `{"kind":"ga4","measurement_id":"G-1A2BCD345E","src":null,"category":"analytics","source":"tenant","edit_url":"` + envSetupTagPage + `t1/edit","rules_count":2,"rules_url":"` + envSetupTagPage + `t1/rules/new"},` +
		`{"kind":"meta_pixel","measurement_id":null,"src":null,"category":"marketing","source":"tenant","edit_url":"` + envSetupTagPage + `t2/edit","rules_count":0,"rules_url":"` + envSetupTagPage + `t2/rules/new"},` +
		`{"kind":"custom_script","measurement_id":null,"src":"https://cdn.example.com/widget.js","category":"marketing","source":"tenant","edit_url":"` + envSetupTagPage + `t3/edit","rules_count":null,"rules_url":null}`

	envSetupLoader = `{"async":false,"reason":"theme_snippets","scanned_at":"2026-12-20T08:00:00Z","pre_consent":0,"managed_in_html":2}`
)

// envSetupAnswer is a GET /api/v1/env answer of a haij that sends every
// key; warnings is the inside of its top-level list.
func envSetupAnswer(loader, warnings string) string {
	return `{"data":{"plan":"advanced","api_keys":[],"webhooks":[],"plugins":[` + envSetupPlugins + `],` +
		`"sending_domain":null,"reviews":null,"email_layout_exists":false,"company_key":"pk_acme_123",` +
		`"allowed_domains":["shop.example.com"],"consent":{"installed":true,"enabled":true},` +
		`"tags":[` + envSetupTags + `],"loader":` + loader + `},"warnings":[` + warnings + `]}`
}

// envSetupWarning is one warning; message is written as inside a JSON
// string.
func envSetupWarning(message string) string {
	return `{"code":"script_loaded_twice","message":"` + message + `","count":2,"scanned_at":"2026-12-20T08:00:00Z","url":"` + envSetupScanner + `"}`
}

// envSetupOldAnswer comes from a haij older than these keys.
const envSetupOldAnswer = `{"data":{"plan":"advanced","api_keys":[],"webhooks":[],` +
	`"plugins":[{"key":"feedback","name":"Feedback","version":1,"installed_at":"2026-04-03T12:00:00Z"}],` +
	`"sending_domain":null,"reviews":null,"email_layout_exists":false,"company_key":"pk_acme_123",` +
	`"allowed_domains":["shop.example.com"],"consent":{"installed":true,"enabled":true},` +
	`"tags":[{"kind":"ga4","measurement_id":"G-1A2BCD345E","category":"analytics","source":"tenant"}]}}`

// envSetupFactory saves an isolated profile and returns a client factory
// for a fake haij that serves answer and answers a tag add with 201.
func envSetupFactory(t *testing.T, answer string) func(*profile.Profile, string) *client.Client {
	t.Helper()
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	if err := profile.Save(&profile.Config{
		DefaultProfile: "default",
		Profiles: map[string]*profile.Profile{
			"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"},
		},
	}); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/env":
			_, _ = io.WriteString(w, answer)
		case "POST /api/v1/tracking_tags":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"data":{"kind":"ga4","measurement_id":"G-1A2BCD345E","src":null,"category":"analytics","source":"tenant",`+
				`"edit_url":"`+envSetupTagPage+`t1/edit","rules_count":0,"rules_url":"`+envSetupTagPage+`t1/rules/new"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"not found"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	return func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}
}

// envSetupCLI runs haij env with args, wants exit 0 and returns stdout
// and stderr.
func envSetupCLI(t *testing.T, answer string, args ...string) (string, string) {
	t.Helper()
	factory := envSetupFactory(t, answer)
	var stdout, stderr bytes.Buffer
	if exit := envcmd.RunWith(args, "", false, &stdout, &stderr, envcmd.ClientFactory(factory)); exit != 0 {
		t.Fatalf("haij env %s: exit=%d stdout=%s stderr=%s", strings.Join(args, " "), exit, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// envSetupMCP calls one MCP tool and returns its structuredContent.
func envSetupMCP(t *testing.T, answer, tool, arguments string) map[string]any {
	t.Helper()
	factory := envSetupFactory(t, answer)
	stdin := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + arguments + `}}` + "\n")
	var stdout, stderr bytes.Buffer
	if exit := mcpcmd.RunServeWith(nil, "", false, stdin, &stdout, &stderr, cmdutil.ClientFactory(factory)); exit != 0 {
		t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
	}
	var reply struct {
		Result struct {
			IsError           bool           `json:"isError"`
			StructuredContent map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	envSetupDecode(t, stdout.String(), &reply)
	if reply.Result.IsError {
		t.Fatalf("%s failed: %s", tool, stdout.String())
	}
	return reply.Result.StructuredContent
}

func envSetupDecode(t *testing.T, raw string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("decode: %v\n%s", err, raw)
	}
}

// envSetupPullJSON runs env pull --json and returns data and summary.
func envSetupPullJSON(t *testing.T, answer string) (map[string]any, string) {
	t.Helper()
	out, _ := envSetupCLI(t, answer, "pull", "--json")
	var env struct {
		Data    map[string]any `json:"data"`
		Summary string         `json:"summary"`
	}
	envSetupDecode(t, out, &env)
	return env.Data, env.Summary
}

// envSetupBoth runs check on the data of env pull --json and on the
// structuredContent of haij_get_env.
func envSetupBoth(t *testing.T, answer string, check func(*testing.T, map[string]any)) {
	t.Helper()
	t.Run("cli", func(t *testing.T) {
		data, _ := envSetupPullJSON(t, answer)
		check(t, data)
	})
	t.Run("mcp", func(t *testing.T) {
		check(t, envSetupMCP(t, answer, "haij_get_env", `{}`))
	})
}

// envSetupKeys wants each key of want in got, present and equal; null is
// a value, a missing key is not.
func envSetupKeys(t *testing.T, name string, got any, want map[string]any) {
	t.Helper()
	m, ok := got.(map[string]any)
	if !ok {
		t.Errorf("%s = %v, want an object", name, got)
		return
	}
	for key, value := range want {
		if have, present := m[key]; !present || !reflect.DeepEqual(have, value) {
			t.Errorf("%s: %s = %v (present: %t), want %v", name, key, have, present, value)
		}
	}
}

// envSetupList returns data[key], a list of n items.
func envSetupList(t *testing.T, data map[string]any, key string, n int) []any {
	t.Helper()
	list, ok := data[key].([]any)
	if !ok || len(list) != n {
		t.Fatalf("%s = %v, want a list of %d", key, data[key], n)
	}
	return list
}

func TestEnvSetupStateFull(t *testing.T) {
	envSetupBoth(t, envSetupAnswer(envSetupLoader, envSetupWarning(envSetupMessage)), func(t *testing.T, data map[string]any) {
		plugins := envSetupList(t, data, "plugins", 3)
		envSetupKeys(t, "plugin 1", plugins[0], map[string]any{"settings_url": envSetupApps + "google_analytics/settings", "setup_complete": true, "setup_url": envSetupApps + "google_analytics/credentials"})
		envSetupKeys(t, "plugin 2", plugins[1], map[string]any{"settings_url": envSetupApps + "ads/settings", "setup_complete": false, "setup_url": envSetupApps + "ads/credentials"})
		envSetupKeys(t, "plugin 3", plugins[2], map[string]any{"settings_url": envSetupApps + "feedback/settings", "setup_complete": nil, "setup_url": nil})

		tags := envSetupList(t, data, "tags", 3)
		envSetupKeys(t, "tag 1", tags[0], map[string]any{"edit_url": envSetupTagPage + "t1/edit", "rules_count": 2.0, "rules_url": envSetupTagPage + "t1/rules/new"})
		envSetupKeys(t, "tag 2", tags[1], map[string]any{"edit_url": envSetupTagPage + "t2/edit", "rules_count": 0.0, "rules_url": envSetupTagPage + "t2/rules/new"})
		envSetupKeys(t, "tag 3", tags[2], map[string]any{"edit_url": envSetupTagPage + "t3/edit", "rules_count": nil, "rules_url": nil})

		wantLoader := map[string]any{"async": false, "reason": "theme_snippets", "scanned_at": "2026-12-20T08:00:00Z", "pre_consent": 0.0, "managed_in_html": 2.0}
		if !reflect.DeepEqual(data["loader"], wantLoader) {
			t.Errorf("loader = %v, want %v", data["loader"], wantLoader)
		}
		wantWarnings := []any{map[string]any{"code": "script_loaded_twice", "message": envSetupMessage, "count": 2.0, "scanned_at": "2026-12-20T08:00:00Z", "url": envSetupScanner}}
		if !reflect.DeepEqual(data["warnings"], wantWarnings) {
			t.Errorf("warnings = %v, want %v", data["warnings"], wantWarnings)
		}
	})
}

// TestEnvSetupStateLoaderNoScan: without a finished scan the loader's
// three scan keys are null, not 0 or "".
func TestEnvSetupStateLoaderNoScan(t *testing.T) {
	loader := `{"async":false,"reason":"no_scan","scanned_at":null,"pre_consent":null,"managed_in_html":null}`
	envSetupBoth(t, envSetupAnswer(loader, ""), func(t *testing.T, data map[string]any) {
		envSetupKeys(t, "loader", data["loader"], map[string]any{"async": false, "reason": "no_scan", "scanned_at": nil, "pre_consent": nil, "managed_in_html": nil})
	})
}

func TestEnvSetupStateOlderHaij(t *testing.T) {
	envSetupBoth(t, envSetupOldAnswer, func(t *testing.T, data map[string]any) {
		envSetupKeys(t, "plugin", envSetupList(t, data, "plugins", 1)[0], map[string]any{"settings_url": nil, "setup_complete": nil, "setup_url": nil})
		envSetupKeys(t, "tag", envSetupList(t, data, "tags", 1)[0], map[string]any{"edit_url": nil, "rules_count": nil, "rules_url": nil})
		envSetupKeys(t, "data", data, map[string]any{"loader": nil, "warnings": []any{}})
	})
}

func TestEnvSetupStateSummary(t *testing.T) {
	if _, summary := envSetupPullJSON(t, envSetupAnswer(envSetupLoader, envSetupWarning(envSetupMessage))); !strings.Contains(summary, "; warning: "+envSetupMessage) {
		t.Errorf("the summary lacks the warning: %q", summary)
	}
	if _, summary := envSetupPullJSON(t, envSetupAnswer(envSetupLoader, "")); strings.Contains(summary, "warning") {
		t.Errorf("the summary names a warning although there is none: %q", summary)
	}
}

// envSetupTable returns the cells of the table under heading, header row
// first. Columns are two or more spaces apart, so "not done" is one cell.
func envSetupTable(t *testing.T, out, heading string, rows int) [][]string {
	t.Helper()
	_, table, ok := strings.Cut("\n"+out, "\n"+heading+"\n")
	if !ok {
		t.Fatalf("no %q in:\n%s", heading, out)
	}
	lines := strings.Split(table, "\n")
	if len(lines) < rows+1 {
		t.Fatalf("the table under %q has fewer than %d rows:\n%s", heading, rows, out)
	}
	gap := regexp.MustCompile(` {2,}`)
	cells := make([][]string, rows+1)
	for i := range cells {
		cells[i] = gap.Split(strings.TrimSpace(lines[i]), -1)
	}
	return cells
}

// envSetupLastCells wants the table's rows to end in want.
func envSetupLastCells(t *testing.T, cells [][]string, want [][]string) {
	t.Helper()
	for i, w := range want {
		row := cells[i]
		if len(row) < len(w) || !reflect.DeepEqual(row[len(row)-len(w):], w) {
			t.Errorf("row %d = %q, want it to end in %q", i, row, w)
		}
	}
}

func TestEnvSetupStatePluginTable(t *testing.T) {
	out, _ := envSetupCLI(t, envSetupAnswer("null", ""), "pull")
	envSetupLastCells(t, envSetupTable(t, out, "Plugins:", 3), [][]string{
		{"SETUP", "SETTINGS_URL"},
		{"done", envSetupApps + "google_analytics/settings"},
		{"not done", envSetupApps + "ads/settings"},
		{"-", envSetupApps + "feedback/settings"},
	})
	if want := "\n  Ads: setup is not done; finish it at " + envSetupApps + "ads/credentials\n"; !strings.Contains(out, want) {
		t.Errorf("the output lacks %q:\n%s", want, out)
	}
	if strings.Contains(out, envSetupApps+"google_analytics/credentials") {
		t.Errorf("the output names the setup page of an app that is set up:\n%s", out)
	}
	// One "not done" cell and one line, both for the second app: nothing
	// says so of the third.
	if n := strings.Count(out, "not done"); n != 2 {
		t.Errorf("\"not done\" occurs %d times, want 2:\n%s", n, out)
	}
	if strings.Contains(out, "Feedback:") || strings.Contains(out, "missing") {
		t.Errorf("the output says something about a setup haij does not judge:\n%s", out)
	}
}

func TestEnvSetupStateTagTable(t *testing.T) {
	out, _ := envSetupCLI(t, envSetupAnswer("null", ""), "pull")
	envSetupLastCells(t, envSetupTable(t, out, "Tags:", 3), [][]string{
		{"RULES", "EDIT_URL"},
		{"2", envSetupTagPage + "t1/edit"},
		{"0", envSetupTagPage + "t2/edit"},
		{"-", envSetupTagPage + "t3/edit"},
	})
}

// envSetupLoaderLine returns the loader line of env pull, "" without one.
func envSetupLoaderLine(t *testing.T, loader string) string {
	t.Helper()
	out, _ := envSetupCLI(t, envSetupAnswer(loader, ""), "pull")
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "loader:") {
			return line
		}
	}
	return ""
}

func TestEnvSetupStateLoaderLine(t *testing.T) {
	for _, c := range []struct{ name, loader, want string }{
		{"async", `{"async":true,"reason":"managed_only","scanned_at":"2026-12-20T08:00:00Z","pre_consent":0,"managed_in_html":0}`,
			"  loader:          the plain async loader.js is enough (managed_only, scan of 2026-12-20T08:00:00Z)"},
		{"consent loader", envSetupLoader,
			"  loader:          the consent loader, first in <head> (theme_snippets, scan of 2026-12-20T08:00:00Z)"},
		{"no scan", `{"async":false,"reason":"no_scan","scanned_at":null,"pre_consent":null,"managed_in_html":null}`,
			"  loader:          the consent loader, first in <head> (no_scan)"},
		{"null", `null`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := envSetupLoaderLine(t, c.loader); got != c.want {
				t.Errorf("loader line = %q, want %q", got, c.want)
			}
		})
	}
}

func TestEnvSetupStateWarningText(t *testing.T) {
	t.Run("as sent", func(t *testing.T) {
		stdout, stderr := envSetupCLI(t, envSetupAnswer(envSetupLoader, envSetupWarning(envSetupMessage)), "pull")
		if want := "warning: " + envSetupMessage + "\n"; stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if n := strings.Count(stdout+stderr, envSetupScanner); n != 1 {
			t.Errorf("the warning's address occurs %d times, want once:\n%s%s", n, stdout, stderr)
		}
	})
	t.Run("terminal-safe", func(t *testing.T) {
		stdout, stderr := envSetupCLI(t, envSetupAnswer(envSetupLoader, envSetupWarning(`Red \u001b[31mtext: `+envSetupScanner)), "pull")
		if strings.Contains(stdout+stderr, "\x1b") {
			t.Errorf("the output holds an ESC byte: %q", stdout+stderr)
		}
		if want := "warning: Red ?[31mtext: " + envSetupScanner + "\n"; stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	})
	t.Run("none", func(t *testing.T) {
		stdout, stderr := envSetupCLI(t, envSetupAnswer(envSetupLoader, ""), "pull")
		if stderr != "" {
			t.Errorf("stderr = %q, want it empty", stderr)
		}
		for _, word := range []string{"warning", "problem"} {
			if strings.Contains(strings.ToLower(stdout), word) {
				t.Errorf("stdout says %q although an empty list is no all-clear:\n%s", word, stdout)
			}
		}
	})
}

func TestEnvSetupStateAddGA4(t *testing.T) {
	want := map[string]any{"edit_url": envSetupTagPage + "t1/edit", "rules_count": 0.0, "rules_url": envSetupTagPage + "t1/rules/new", "added": true}
	t.Run("cli", func(t *testing.T) {
		out, _ := envSetupCLI(t, "", "tags", "add", "--measurement-id", "G-1A2BCD345E", "--json")
		var env struct {
			Data map[string]any `json:"data"`
		}
		envSetupDecode(t, out, &env)
		envSetupKeys(t, "tag", env.Data, want)
	})
	t.Run("mcp", func(t *testing.T) {
		envSetupKeys(t, "tag", envSetupMCP(t, "", "haij_add_ga4_tag", `{"measurement_id":"G-1A2BCD345E"}`), want)
	})
}
