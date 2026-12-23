package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envcmd"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #109: the address of the script a custom_script tag loads
// (src) reaches env pull, its tag table, the GA4 tag add and the two MCP
// tools, and is null, never missing, on a tag that has none.

const envTagSrcAddress = "https://cdn.example.com/widget.js"

// envTagSrcTags is what GET /api/v1/env lists: a script with an address,
// a script that only fires a pixel, a GA4 tag, and a tag from a server
// that does not send the key.
const envTagSrcTags = `{"kind":"custom_script","measurement_id":null,"category":"marketing","source":"tenant","src":"` + envTagSrcAddress + `"},` +
	`{"kind":"custom_script","measurement_id":null,"category":"marketing","source":"tenant","src":null},` +
	`{"kind":"ga4","measurement_id":"G-1A2BCD345E","category":"analytics","source":"tenant","src":null},` +
	`{"kind":"meta_pixel","measurement_id":null,"category":"marketing","source":"meta"}`

// envTagSrcFactory saves an isolated profile and returns a client factory
// for a fake haij that lists tags and answers a tag add with 201.
func envTagSrcFactory(t *testing.T, tags string) func(*profile.Profile, string) *client.Client {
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
			_, _ = io.WriteString(w, `{"data":{"plan":"advanced","api_keys":[],"webhooks":[],"plugins":[],`+
				`"sending_domain":null,"reviews":null,"email_layout_exists":false,"company_key":"pk_acme_123",`+
				`"allowed_domains":["shop.example.com"],"consent":{"installed":true,"enabled":true},"tags":[`+tags+`]}}`)
		case "POST /api/v1/tracking_tags":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"data":{"kind":"ga4","measurement_id":"G-1A2BCD345E","category":"analytics","source":"tenant","src":null}}`)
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

// envTagSrcCLI runs haij env with args and returns its stdout.
func envTagSrcCLI(t *testing.T, tags string, args ...string) string {
	t.Helper()
	factory := envTagSrcFactory(t, tags)
	var stdout, stderr bytes.Buffer
	if exit := envcmd.RunWith(args, "", false, &stdout, &stderr, envcmd.ClientFactory(factory)); exit != 0 {
		t.Fatalf("haij env %s: exit=%d stdout=%s stderr=%s", strings.Join(args, " "), exit, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// envTagSrcMCP calls one MCP tool and decodes its structuredContent into
// out.
func envTagSrcMCP(t *testing.T, tool, arguments string, out any) {
	t.Helper()
	factory := envTagSrcFactory(t, envTagSrcTags)
	stdin := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + arguments + `}}` + "\n")
	var stdout, stderr bytes.Buffer
	if exit := mcpcmd.RunServeWith(nil, "", false, stdin, &stdout, &stderr, cmdutil.ClientFactory(factory)); exit != 0 {
		t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
	}
	var answer struct {
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	envTagSrcDecode(t, stdout.String(), &answer)
	if answer.Result.IsError {
		t.Fatalf("%s failed: %s", tool, stdout.String())
	}
	envTagSrcDecode(t, string(answer.Result.StructuredContent), out)
}

func envTagSrcDecode(t *testing.T, raw string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("decode: %v\n%s", err, raw)
	}
}

// envTagSrcCheck wants the key src on every one of the four tags: the
// address on the first, null on the others.
func envTagSrcCheck(t *testing.T, tags []map[string]any) {
	t.Helper()
	if len(tags) != 4 {
		t.Fatalf("got %d tags, want 4: %v", len(tags), tags)
	}
	for i, tag := range tags {
		var want any
		if i == 0 {
			want = envTagSrcAddress
		}
		if got, ok := tag["src"]; !ok || got != want {
			t.Errorf("tag %d (%v): src = %v (present: %t), want %v", i, tag["kind"], got, ok, want)
		}
	}
}

func TestEnvTagSrcPullJSON(t *testing.T) {
	var env struct {
		Data struct {
			Tags []map[string]any `json:"tags"`
		} `json:"data"`
	}
	envTagSrcDecode(t, envTagSrcCLI(t, envTagSrcTags, "pull", "--json"), &env)
	envTagSrcCheck(t, env.Data.Tags)
}

func TestEnvTagSrcMCPGetEnv(t *testing.T) {
	var content struct {
		Tags []map[string]any `json:"tags"`
	}
	envTagSrcMCP(t, "haij_get_env", `{}`, &content)
	envTagSrcCheck(t, content.Tags)
}

func TestEnvTagSrcPullTable(t *testing.T) {
	out := envTagSrcCLI(t, envTagSrcTags, "pull")
	_, table, ok := strings.Cut(out, "\nTags:\n")
	if !ok {
		t.Fatalf("no tag table:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight(table, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d table lines, want a header and four rows:\n%s", len(lines), table)
	}
	for i, want := range []string{"SRC", envTagSrcAddress, "-", "-", "-"} {
		cells := strings.Fields(lines[i])
		if len(cells) != 5 || cells[4] != want {
			t.Errorf("table line %d = %q, want five cells ending in %q", i, lines[i], want)
		}
	}
}

// TestEnvTagSrcPullTableTerminalSafe: the address is third-party text, so
// an escape sequence in it must not reach the terminal.
func TestEnvTagSrcPullTableTerminalSafe(t *testing.T) {
	out := envTagSrcCLI(t, `{"kind":"custom_script","measurement_id":null,"category":"marketing","source":"tenant","src":"https://cdn.example.com/\u001b[31mred.js"}`, "pull")
	if strings.Contains(out, "\x1b") {
		t.Errorf("the output holds an ESC byte: %q", out)
	}
	if !strings.Contains(out, "https://cdn.example.com/?[31mred.js") {
		t.Errorf("the table lacks the address with its ESC replaced:\n%s", out)
	}
}

func TestEnvTagSrcAddGA4(t *testing.T) {
	check := func(t *testing.T, tag map[string]any) {
		t.Helper()
		if src, ok := tag["src"]; !ok || src != nil {
			t.Errorf("src = %v (present: %t), want null: %v", src, ok, tag)
		}
		if tag["added"] != true {
			t.Errorf("added = %v, want true", tag["added"])
		}
	}
	t.Run("cli", func(t *testing.T) {
		var env struct {
			Data map[string]any `json:"data"`
		}
		envTagSrcDecode(t, envTagSrcCLI(t, envTagSrcTags, "tags", "add", "--measurement-id", "G-1A2BCD345E", "--json"), &env)
		check(t, env.Data)
	})
	t.Run("mcp", func(t *testing.T) {
		var tag map[string]any
		envTagSrcMCP(t, "haij_add_ga4_tag", `{"measurement_id":"G-1A2BCD345E"}`, &tag)
		check(t, tag)
	})
}
