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
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #110: what haij warns about on a form update reaches
// `haij forms update` and haij_update_form, and no other form answer
// changes its shape.

const (
	formWarnMessage = "2 fields are on no section, so visitors never see them."
	formWarnForm    = `{"id":"f1","title":"T","status":"draft","display_mode":"hybrid"}`

	// The three endings of the update's answer.
	formWarnSome  = `,"warnings":[{"code":"fields_not_on_a_page","message":"` + formWarnMessage + `","count":2,"field_ids":["x1","x2"]}]`
	formWarnNone  = `,"warnings":[]`
	formWarnNoKey = ``

	// The answer does not say which fields sit inside a container, and
	// those take no page of their own, so the command names no field.
	formWarnCrumb = "haij forms fields update <field_id> --form-id f1 --page-id <page_id>"
)

// formWarnItem is the item of formWarnSome as decoded JSON.
func formWarnItem() []any {
	return []any{map[string]any{
		"code": "fields_not_on_a_page", "message": formWarnMessage,
		"count": float64(2), "field_ids": []any{"x1", "x2"},
	}}
}

// formWarnCases are the three endings and the warnings each must give.
func formWarnCases() []struct {
	name, ending string
	want         []any
} {
	return []struct {
		name, ending string
		want         []any
	}{
		{"warning", formWarnSome, formWarnItem()},
		{"empty list", formWarnNone, []any{}},
		{"no key", formWarnNoKey, []any{}},
	}
}

// formWarnFactory saves an isolated profile and returns a client factory
// for a fake haij whose form update ends in ending.
func formWarnFactory(t *testing.T, ending string) func(*profile.Profile, string) *client.Client {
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
		case "PATCH /api/v1/forms/f1":
			_, _ = io.WriteString(w, `{"data":`+formWarnForm+ending+`}`)
		case "GET /api/v1/forms/f1", "POST /api/v1/forms/f1/publication":
			_, _ = io.WriteString(w, `{"data":`+formWarnForm+`}`)
		case "POST /api/v1/forms":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"data":`+formWarnForm+`}`)
		case "PATCH /api/v1/forms/f1/fields/x1":
			_, _ = io.WriteString(w, `{"data":{"id":"x1","type":"short_text","label":"L","required":false,"position":0,"config":{}},`+
				`"warnings":[{"code":"field_not_on_a_page","message":"The field is on no section."}]}`)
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

// formWarnCLI runs haij forms with args, wants exit 0 and returns stdout
// and stderr.
func formWarnCLI(t *testing.T, ending string, args ...string) (string, string) {
	t.Helper()
	factory := formWarnFactory(t, ending)
	var stdout, stderr bytes.Buffer
	if exit := formscmd.RunWith(args, "", false, &stdout, &stderr, formscmd.ClientFactory(factory)); exit != 0 {
		t.Fatalf("haij forms %s: exit=%d stdout=%s stderr=%s", strings.Join(args, " "), exit, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// formWarnEnvelope is the part of the --json envelope these tests read.
type formWarnEnvelope struct {
	Data        map[string]any `json:"data"`
	Summary     string         `json:"summary"`
	Breadcrumbs []struct {
		Cmd string `json:"cmd"`
	} `json:"breadcrumbs"`
}

func formWarnJSON(t *testing.T, ending string, args ...string) formWarnEnvelope {
	t.Helper()
	stdout, _ := formWarnCLI(t, ending, append(args, "--json")...)
	var env formWarnEnvelope
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("decode: %v\n%s", err, stdout)
	}
	return env
}

// formWarnCheck wants got["warnings"] to be exactly want: the same keys
// and values, and [] rather than null or a missing key.
func formWarnCheck(t *testing.T, got map[string]any, want []any) {
	t.Helper()
	w, ok := got["warnings"]
	if !ok || !reflect.DeepEqual(w, any(want)) {
		t.Errorf("warnings = %#v (present: %t), want %#v", w, ok, want)
	}
	if got["id"] != "f1" || got["display_mode"] != "hybrid" {
		t.Errorf("id = %v, display_mode = %v, want f1 and hybrid", got["id"], got["display_mode"])
	}
}

func TestFormWarnUpdateJSON(t *testing.T) {
	for _, tc := range formWarnCases() {
		t.Run(tc.name, func(t *testing.T) {
			env := formWarnJSON(t, tc.ending, "update", "f1", "--display-mode", "hybrid")
			formWarnCheck(t, env.Data, tc.want)
			crumbs := 0
			for _, c := range env.Breadcrumbs {
				if strings.HasPrefix(c.Cmd, "haij forms fields update") {
					crumbs++
					if c.Cmd != formWarnCrumb {
						t.Errorf("breadcrumb = %q, want %q", c.Cmd, formWarnCrumb)
					}
				}
			}
			if len(tc.want) == 0 {
				if strings.Contains(env.Summary, "warning") || crumbs != 0 {
					t.Errorf("summary %q and %d field breadcrumbs, want no warning and none", env.Summary, crumbs)
				}
				return
			}
			if !strings.Contains(env.Summary, formWarnMessage) {
				t.Errorf("summary %q lacks the message", env.Summary)
			}
			if crumbs != 1 {
				t.Errorf("got %d breadcrumbs that put a field on a section, want 1: %v", crumbs, env.Breadcrumbs)
			}
		})
	}
}

func TestFormWarnUpdateText(t *testing.T) {
	stdout, stderr := formWarnCLI(t, formWarnSome, "update", "f1", "--display-mode", "hybrid")
	if !strings.Contains(stderr, formWarnMessage) {
		t.Errorf("stderr lacks the message: %q", stderr)
	}
	if strings.Contains(stdout, formWarnMessage) {
		t.Errorf("stdout holds the message:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Updated form f1") {
		t.Errorf("stdout lacks the result:\n%s", stdout)
	}
	if _, stderr := formWarnCLI(t, formWarnNone, "update", "f1", "--display-mode", "hybrid"); stderr != "" {
		t.Errorf("stderr without a warning = %q, want it empty", stderr)
	}
}

// TestFormWarnUpdateTextTerminalSafe: an escape sequence in a message
// must not reach the terminal.
func TestFormWarnUpdateTextTerminalSafe(t *testing.T) {
	stdout, stderr := formWarnCLI(t,
		`,"warnings":[{"code":"fields_not_on_a_page","message":"never \u001b[31mshown","count":1,"field_ids":["x1"]}]`,
		"update", "f1", "--display-mode", "hybrid")
	if strings.Contains(stdout+stderr, "\x1b") {
		t.Errorf("the output holds an ESC byte: stdout=%q stderr=%q", stdout, stderr)
	}
	if !strings.Contains(stderr, "never ?[31mshown") {
		t.Errorf("stderr lacks the message with its ESC replaced: %q", stderr)
	}
}

func TestFormWarnMCPUpdateForm(t *testing.T) {
	for _, tc := range formWarnCases() {
		t.Run(tc.name, func(t *testing.T) {
			factory := formWarnFactory(t, tc.ending)
			stdin := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"haij_update_form","arguments":{"form_id":"f1","display_mode":"hybrid"}}}` + "\n")
			var stdout, stderr bytes.Buffer
			if exit := mcpcmd.RunServeWith(nil, "", false, stdin, &stdout, &stderr, cmdutil.ClientFactory(factory)); exit != 0 {
				t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
			}
			var answer struct {
				Result struct {
					IsError           bool           `json:"isError"`
					StructuredContent map[string]any `json:"structuredContent"`
				} `json:"result"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
				t.Fatalf("decode: %v\n%s", err, stdout.String())
			}
			if answer.Result.IsError {
				t.Fatalf("haij_update_form failed: %s", stdout.String())
			}
			formWarnCheck(t, answer.Result.StructuredContent, tc.want)
		})
	}
}

// TestFormWarnOtherAnswersUnchanged: only the update carries warnings.
func TestFormWarnOtherAnswersUnchanged(t *testing.T) {
	for _, args := range [][]string{
		{"get", "f1"},
		{"create", "--title", "T"},
		{"publish", "f1"},
	} {
		t.Run(args[0], func(t *testing.T) {
			env := formWarnJSON(t, formWarnNoKey, args...)
			if env.Data["id"] != "f1" {
				t.Errorf("data.id = %v, want f1", env.Data["id"])
			}
			if w, ok := env.Data["warnings"]; ok {
				t.Errorf("data has the key warnings: %v", w)
			}
		})
	}
}

// TestFormWarnFieldWarningUnchanged: a field write's warning has no count
// and no field_ids.
func TestFormWarnFieldWarningUnchanged(t *testing.T) {
	env := formWarnJSON(t, formWarnNoKey, "fields", "update", "x1", "--form-id", "f1", "--label", "L")
	want := []any{map[string]any{"code": "field_not_on_a_page", "message": "The field is on no section."}}
	if got := env.Data["warnings"]; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("warnings = %#v, want %#v", got, want)
	}
}
