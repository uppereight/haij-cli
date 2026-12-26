package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envcmd"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #125: an app's update that waits for an Owner or Admin, and
// the page where they install or approve it, reach env pull and
// haij_get_env. A haij older than the keys reads as null, which means
// unknown and is never told as "no update waits".

const (
	envUpdateApps = "https://app.haij.eu/c/acme/apps/"

	envUpdateSupportURL = envUpdateApps + "support/installation/new"
	envUpdateAdsURL     = envUpdateApps + "ads/installation/new"
	envUpdateAdsSetup   = envUpdateApps + "ads/credentials"

	// Three apps: an update waits, an update waits and the setup is not
	// done, and no update waits.
	envUpdatePlugins = `{"key":"support","name":"Support","version":3,"installed_at":"2026-04-01T12:00:00Z","settings_url":"` + envUpdateApps + `support/settings","setup_complete":null,"setup_url":null,"new_version_waiting":true,"new_version_url":"` + envUpdateSupportURL + `"},` +
		`{"key":"ads","name":"Ads","version":2,"installed_at":"2026-04-02T12:00:00Z","settings_url":"` + envUpdateApps + `ads/settings","setup_complete":false,"setup_url":"` + envUpdateAdsSetup + `","new_version_waiting":true,"new_version_url":"` + envUpdateAdsURL + `"},` +
		`{"key":"feedback","name":"Feedback","version":1,"installed_at":"2026-04-03T12:00:00Z","settings_url":"` + envUpdateApps + `feedback/settings","setup_complete":null,"setup_url":null,"new_version_waiting":false,"new_version_url":null}`

	// One app from a haij older than the two keys.
	envUpdateOldPlugins = `{"key":"feedback","name":"Feedback","version":1,"installed_at":"2026-04-03T12:00:00Z","settings_url":"` + envUpdateApps + `feedback/settings","setup_complete":null,"setup_url":null}`
)

// envUpdateFactory saves an isolated profile and returns a client factory
// for a fake haij whose GET /api/v1/env lists plugins.
func envUpdateFactory(t *testing.T, plugins string) func(*profile.Profile, string) *client.Client {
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
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/env" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"not found"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"plan":"advanced","api_keys":[],"webhooks":[],"plugins":[`+plugins+`],`+
			`"sending_domain":null,"reviews":null,"email_layout_exists":false,"company_key":"pk_acme_123",`+
			`"allowed_domains":["shop.example.com"],"consent":{"installed":true,"enabled":true},`+
			`"tags":[],"loader":null},"warnings":[]}`)
	}))
	t.Cleanup(srv.Close)
	return func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}
}

// envUpdatePull runs haij env pull with flags, wants exit 0 and returns
// stdout.
func envUpdatePull(t *testing.T, plugins string, flags ...string) string {
	t.Helper()
	factory := envUpdateFactory(t, plugins)
	var stdout, stderr bytes.Buffer
	if exit := envcmd.RunWith(append([]string{"pull"}, flags...), "", false, &stdout, &stderr, envcmd.ClientFactory(factory)); exit != 0 {
		t.Fatalf("haij env pull: exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	return stdout.String()
}

func envUpdateDecode(t *testing.T, raw string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("decode: %v\n%s", err, raw)
	}
}

// envUpdateBoth wants the two keys of each app, in order, from env pull
// --json and from haij_get_env. A missing key is not null.
func envUpdateBoth(t *testing.T, plugins string, want []map[string]any) {
	t.Helper()
	check := func(t *testing.T, got []map[string]any) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("plugins = %v, want %d", got, len(want))
		}
		for i, keys := range want {
			for key, value := range keys {
				if have, present := got[i][key]; !present || !reflect.DeepEqual(have, value) {
					t.Errorf("%v: %s = %v (present: %t), want %v", got[i]["key"], key, have, present, value)
				}
			}
		}
	}
	t.Run("cli", func(t *testing.T) {
		var env struct {
			Data struct {
				Plugins []map[string]any `json:"plugins"`
			} `json:"data"`
		}
		envUpdateDecode(t, envUpdatePull(t, plugins, "--json"), &env)
		check(t, env.Data.Plugins)
	})
	t.Run("mcp", func(t *testing.T) {
		factory := envUpdateFactory(t, plugins)
		stdin := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"haij_get_env","arguments":{}}}` + "\n")
		var stdout, stderr bytes.Buffer
		if exit := mcpcmd.RunServeWith(nil, "", false, stdin, &stdout, &stderr, cmdutil.ClientFactory(factory)); exit != 0 {
			t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
		}
		var reply struct {
			Result struct {
				IsError           bool `json:"isError"`
				StructuredContent struct {
					Plugins []map[string]any `json:"plugins"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		envUpdateDecode(t, stdout.String(), &reply)
		if reply.Result.IsError {
			t.Fatalf("haij_get_env failed: %s", stdout.String())
		}
		check(t, reply.Result.StructuredContent.Plugins)
	})
}

// envUpdateLine returns the one line of out that says an update waits.
func envUpdateLine(t *testing.T, out string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "an update waits") {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d lines say that an update waits, want 1:\n%q", len(found), out)
	}
	return found[0]
}

func TestEnvPluginUpdateKeys(t *testing.T) {
	envUpdateBoth(t, envUpdatePlugins, []map[string]any{
		{"key": "support", "new_version_waiting": true, "new_version_url": envUpdateSupportURL},
		{"key": "ads", "new_version_waiting": true, "new_version_url": envUpdateAdsURL},
		{"key": "feedback", "new_version_waiting": false, "new_version_url": nil},
	})
}

func TestEnvPluginUpdateKeysOlderHaij(t *testing.T) {
	envUpdateBoth(t, envUpdateOldPlugins, []map[string]any{
		{"key": "feedback", "new_version_waiting": nil, "new_version_url": nil},
	})
}

func TestEnvPluginUpdateText(t *testing.T) {
	out := envUpdatePull(t, envUpdatePlugins)
	for _, want := range []string{
		"\n  Support: an update waits for an Owner or Admin; install or approve it at " + envUpdateSupportURL + "\n",
		// The two lines of one app stand together, its setup first.
		"\n  Ads: setup is not done; finish it at " + envUpdateAdsSetup +
			"\n  Ads: an update waits for an Owner or Admin; install or approve it at " + envUpdateAdsURL + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\n  Feedback:") {
		t.Errorf("the output has a line on an app without a waiting update:\n%s", out)
	}
	if n := strings.Count(out, "an update waits"); n != 2 {
		t.Errorf("\"an update waits\" occurs %d times, want 2:\n%s", n, out)
	}
}

func TestEnvPluginUpdateTextOlderHaij(t *testing.T) {
	if out := envUpdatePull(t, envUpdateOldPlugins); strings.Contains(out, "update waits") {
		t.Errorf("the output speaks of an update an older haij says nothing about:\n%s", out)
	}
}

// TestEnvPluginUpdateTextTerminalSafe looks at the line below the table
// only: the table's own name cell is #107.
func TestEnvPluginUpdateTextTerminalSafe(t *testing.T) {
	line := envUpdateLine(t, envUpdatePull(t, `{"key":"support","name":"Sup\u001b[31mport","version":3,"installed_at":"2026-04-01T12:00:00Z","settings_url":null,"setup_complete":null,"setup_url":null,"new_version_waiting":true,"new_version_url":"`+envUpdateApps+`\u001b[0msupport"}`))
	if want := "  Sup?[31mport: an update waits for an Owner or Admin; install or approve it at " + envUpdateApps + "?[0msupport"; line != want {
		t.Errorf("line = %q, want %q", line, want)
	}
}

func TestEnvPluginUpdateTextNoAddress(t *testing.T) {
	line := envUpdateLine(t, envUpdatePull(t, `{"key":"support","name":"Support","version":3,"installed_at":"2026-04-01T12:00:00Z","settings_url":null,"setup_complete":null,"setup_url":null,"new_version_waiting":true,"new_version_url":null}`))
	if want := "  Support: an update waits for an Owner or Admin"; line != want {
		t.Errorf("line = %q, want %q", line, want)
	}
}

// TestEnvPluginUpdateTextSetUpApp: an app whose setup is done gets its
// line too, and none about its setup.
func TestEnvPluginUpdateTextSetUpApp(t *testing.T) {
	out := envUpdatePull(t, `{"key":"ads","name":"Ads","version":2,"installed_at":"2026-04-02T12:00:00Z","settings_url":"`+envUpdateApps+`ads/settings","setup_complete":true,"setup_url":"`+envUpdateAdsSetup+`","new_version_waiting":true,"new_version_url":"`+envUpdateAdsURL+`"}`)
	if line, want := envUpdateLine(t, out), "  Ads: an update waits for an Owner or Admin; install or approve it at "+envUpdateAdsURL; line != want {
		t.Errorf("line = %q, want %q", line, want)
	}
	if strings.Contains(out, "setup is not done") {
		t.Errorf("the output says that a finished setup is not done:\n%s", out)
	}
}
