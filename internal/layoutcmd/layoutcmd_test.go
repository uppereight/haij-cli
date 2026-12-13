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
// and says what makes one; get never asks the server to create it.
func TestLayoutNone(t *testing.T) {
	srv, seen := serve(t, 404, `{"error":{"code":"not_found","message":"This workspace has no email layout yet."}}`)
	configHome(t)

	exit, _, errOut := run(t, srv, "get")
	if exit != 5 || !strings.Contains(errOut, "no email layout yet") || !strings.Contains(errOut, "haij layout create makes it") {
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
	if exit := RunWith([]string{"destroy"}, "", false, &stdout, &stderr, nil); exit != 2 {
		t.Errorf("layout destroy: exit=%d", exit)
	}
	if exit := RunWith([]string{"blocks", "nope"}, "", false, &stdout, &stderr, nil); exit != 2 {
		t.Errorf("layout blocks nope: exit=%d", exit)
	}
	if exit := RunWith(nil, "", false, &stdout, &stderr, nil); exit != 0 || !strings.Contains(stdout.String(), "haij layout") {
		t.Errorf("layout: exit=%d out=%s", exit, stdout.String())
	}
}

// recordAll answers each "METHOD path" with a status and body and records
// the requests with their bodies.
type recorded struct {
	Method, Path, Key string
	Body              map[string]any
}

func recordAll(t *testing.T, routes map[string][2]string) (*httptest.Server, *[]recorded) {
	t.Helper()
	var seen []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{Method: r.Method, Path: r.URL.Path, Key: r.Header.Get("Idempotency-Key")}
		_ = json.NewDecoder(r.Body).Decode(&rec.Body)
		seen = append(seen, rec)
		route, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
			return
		}
		status := 200
		switch route[0] {
		case "201":
			status = 201
		case "204":
			status = 204
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(route[1]))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

const madeLayout = `{"data":{"id":"l1","design":{"accent_color":"#0f766e"},"blocks":[` +
	`{"id":"h1","zone":"header","block_type":"image","position":0,"parent_block_id":null,"column_index":null},` +
	`{"id":"f1","zone":"footer","block_type":"text","position":0,"parent_block_id":null,"column_index":null}],` +
	`"created_at":"x","updated_at":"y"}}`

// TestLayoutCreateAndUpdate: haij#2774's create (201 made, 200 there
// already) and the design merge; get lists the blocks' ids.
func TestLayoutCreateAndUpdate(t *testing.T) {
	srv, seen := recordAll(t, map[string][2]string{
		"POST /api/v1/email_layout":  {"201", madeLayout},
		"PATCH /api/v1/email_layout": {"200", madeLayout},
	})
	configHome(t)

	exit, out, _ := run(t, srv, "create", "--idempotency-key", "k1")
	if exit != 0 || !strings.Contains(out, "Made the company email layout l1") {
		t.Fatalf("create: exit=%d out=%s", exit, out)
	}
	for _, want := range []string{"  header    0  image           h1\n", "  footer    0  text            f1\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("create output lacks %q:\n%s", want, out)
		}
	}
	if (*seen)[0].Key != "k1" {
		t.Errorf("key = %q", (*seen)[0].Key)
	}
	_, out, _ = run(t, srv, "create", "--json")
	if !strings.Contains(out, `"id":"l1"`) || (*seen)[1].Key != "" {
		t.Errorf("--json: %s (key %q: none is derived)", out, (*seen)[1].Key)
	}

	exit, out, _ = run(t, srv, "update", "--design", `{"accent_color":"#0f766e","font_family":null}`, "--json")
	if exit != 0 || !strings.Contains(out, "Updated the design") {
		t.Fatalf("update: exit=%d out=%s", exit, out)
	}
	el, _ := (*seen)[2].Body["email_layout"].(map[string]any)
	d, _ := el["design"].(map[string]any)
	if v, sent := d["font_family"]; d["accent_color"] != "#0f766e" || !sent || v != nil {
		t.Errorf("update body = %v", (*seen)[2].Body)
	}

	// Refused unsent: no design, or not an object.
	n := len(*seen)
	for _, args := range [][]string{{"update", "--json"}, {"update", "--design", "[1]", "--json"}, {"update", "--design={}", "--json"}} {
		if exit, out, _ := run(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d out=%s", args, exit, out)
		}
	}
	if len(*seen) != n {
		t.Errorf("a refused update reached haij")
	}

	srv2, _ := recordAll(t, map[string][2]string{"POST /api/v1/email_layout": {"200", madeLayout}})
	if _, out, _ = run(t, srv2, "create"); !strings.Contains(out, "already has company email layout l1; nothing changed") {
		t.Errorf("200: %s", out)
	}
}

// TestLayoutBlocks: the block commands on the layout's routes, with no
// template id.
func TestLayoutBlocks(t *testing.T) {
	block := `{"data":{"id":"f2","zone":"footer","block_type":"text","position":1,"parent_block_id":null,"column_index":null,"content":{},"body_html":{"en":"<p>x</p>"},"style":{}}}`
	srv, seen := recordAll(t, map[string][2]string{
		"POST /api/v1/email_layout/blocks":      {"201", block},
		"PATCH /api/v1/email_layout/blocks/f2":  {"200", block},
		"DELETE /api/v1/email_layout/blocks/f2": {"204", ""},
	})
	configHome(t)

	exit, out, _ := run(t, srv, "blocks", "add", "--zone", "footer", "--type", "text", "--body-html", "<p>x</p>", "--locale", "sv")
	if exit != 0 || !strings.Contains(out, "Added text block f2 to the company email layout (footer, position 1)") {
		t.Fatalf("add: exit=%d out=%s", exit, out)
	}
	b, _ := (*seen)[0].Body["block"].(map[string]any)
	if b["zone"] != "footer" || b["block_type"] != "text" || b["body_html"] != "<p>x</p>" || b["locale"] != "sv" {
		t.Errorf("add body = %v", b)
	}
	if exit, out, _ := run(t, srv, "blocks", "update", "f2", "--content", `{"align":"center"}`, "--json"); exit != 0 || !strings.Contains(out, "Updated block f2 of the company email layout") || !strings.Contains(out, `"cmd":"haij layout get"`) {
		t.Errorf("update: exit=%d out=%s", exit, out)
	}
	if exit, out, _ := run(t, srv, "blocks", "move", "f2", "--position", "0"); exit != 0 || !strings.Contains(out, "Moved block f2 of the company email layout to position 0") {
		t.Errorf("move: exit=%d out=%s", exit, out)
	}
	if exit, out, _ := run(t, srv, "blocks", "remove", "f2", "--json"); exit != 0 || !strings.Contains(out, `"data":{"block_id":"f2"}`) {
		t.Errorf("remove: exit=%d out=%s", exit, out)
	}
	if exit, out, _ := run(t, srv, "blocks", "update", "--json"); exit != 2 || !strings.Contains(out, `"code":"missing_block_id"`) {
		t.Errorf("no block id: exit=%d out=%s", exit, out)
	}
}
