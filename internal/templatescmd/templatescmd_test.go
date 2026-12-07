package templatescmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

const tplID = "019250f0-1c2e-7000-8000-0123456789ab"

func configHome(t *testing.T) {
	t.Helper()
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "") // an exported key would outrank this config
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	cfg := &profile.Config{
		Profiles: map[string]*profile.Profile{
			"default": {
				BaseURL:     "http://unused.invalid",
				Token:       "test-token",
				CompanyID:   "00000000-0000-7000-8000-000000000aaa",
				CompanySlug: "acme",
				Plan:        "advanced",
			},
		},
		DefaultProfile: "default",
	}
	if err := profile.Save(cfg); err != nil {
		t.Fatalf("save profile: %v", err)
	}
}

func stubFactory(srv *httptest.Server) cmdutil.ClientFactory {
	return func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}
}

// run executes the command family against srv and returns exit, stdout, stderr.
func run(t *testing.T, srv *httptest.Server, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := RunWith(args, "", false, &stdout, &stderr, stubFactory(srv))
	return exit, stdout.String(), stderr.String()
}

func envelopeOf(t *testing.T, out string) map[string]any {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("parse envelope: %v\n%s", err, out)
	}
	return env
}

func detail(status, generation string) string {
	return `{"data":{"id":"` + tplID + `","name":{"en":"Spring launch","sv":"Vårlansering"},"subject":{"en":"New in spring"},` +
		`"description":"brief","status":"` + status + `","category":"marketing","starter":false,"owner_plugin_key":null,"form_id":null,` +
		`"locales":["en","sv"],"sendable_by_api":false,"created_at":"2026-10-04T10:00:00Z","updated_at":"2026-10-04T10:00:00Z",` +
		`"generation":{"status":"` + generation + `"},"blocks":[]}}`
}

func TestTemplatesList(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/email_templates" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"` + tplID + `","name":{"sv":"Vårlansering","en":"Spring launch"},"subject":{},"status":"published","category":"marketing","locales":["sv","en"],"sendable_by_api":true}],"has_more":true,"next_cursor":"abc"}`))
	}))
	defer srv.Close()
	configHome(t)

	exit, out, errOut := run(t, srv, "list", "--status", "published", "--category=marketing", "--limit", "5")
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	for _, want := range []string{"status=published", "category=marketing", "limit=5"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query %q lacks %s", gotQuery, want)
		}
	}
	// The name shown is the template's first authored locale.
	if !strings.Contains(out, "Vårlansering") || !strings.Contains(out, "true") {
		t.Errorf("table misses name or sendable:\n%s", out)
	}

	exit, out, _ = run(t, srv, "list", "--json")
	if exit != 0 {
		t.Fatalf("json exit=%d", exit)
	}
	env := envelopeOf(t, out)
	rows := env["data"].([]any)
	name := rows[0].(map[string]any)["name"].(map[string]any)
	if name["en"] != "Spring launch" {
		t.Errorf("name is not a per-locale map: %v", rows[0])
	}
	crumbs := env["breadcrumbs"].([]any)
	if crumbs[0].(map[string]any)["cmd"] != "haij templates list --cursor abc" {
		t.Errorf("first breadcrumb is not the next page: %v", crumbs)
	}
}

func TestTemplatesGetAndPreview(t *testing.T) {
	var previewQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/email_templates/"+tplID:
			_, _ = w.Write([]byte(detail("draft", "completed")))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/email_templates/"+tplID+"/preview":
			previewQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"data":{"locale":"sv","html":"<p>Hej {{first_name}}</p>","text":"Hej {{first_name}}"}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	configHome(t)

	exit, out, errOut := run(t, srv, "get", tplID)
	if exit != 0 {
		t.Fatalf("get exit=%d stderr=%s", exit, errOut)
	}
	for _, want := range []string{"sendable_by_api: false", "generation:      completed", "en: Spring launch | sv: Vårlansering"} {
		if !strings.Contains(out, want) {
			t.Errorf("get output lacks %q:\n%s", want, out)
		}
	}

	exit, out, _ = run(t, srv, "preview", tplID, "--locale", "sv")
	if exit != 0 || strings.TrimSpace(out) != "<p>Hej {{first_name}}</p>" {
		t.Errorf("preview html: exit=%d out=%q", exit, out)
	}
	if previewQuery != "locale=sv" {
		t.Errorf("preview query = %q, want locale=sv", previewQuery)
	}
	exit, out, _ = run(t, srv, "preview", tplID, "--text")
	if exit != 0 || strings.TrimSpace(out) != "Hej {{first_name}}" {
		t.Errorf("preview --text: exit=%d out=%q", exit, out)
	}
	if previewQuery != "" {
		t.Errorf("preview without --locale sent %q; the server picks the template's own locale", previewQuery)
	}
}

func TestTemplatesCreate(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]map[string]any
	var keys []string
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/email_templates":
			body := map[string]map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			bodies = append(bodies, body)
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(detail("draft", "pending")))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/email_templates/"+tplID:
			gets++
			gen := "running"
			if gets >= 2 {
				gen = "completed"
			}
			_, _ = w.Write([]byte(detail("draft", gen)))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	configHome(t)
	old := pollInterval
	pollInterval = time.Millisecond
	defer func() { pollInterval = old }()

	exit, out, errOut := run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring", "--category", "marketing", "--locale", "sv")
	if exit != 0 {
		t.Fatalf("create exit=%d stderr=%s", exit, errOut)
	}
	if got := bodies[0]["email_template"]; got["name"] != "Spring launch" || got["brief"] != "Announce spring" || got["category"] != "marketing" || got["locale"] != "sv" {
		t.Errorf("request body = %v", bodies[0])
	}
	if keys[0] == "" {
		t.Error("create sent no Idempotency-Key")
	}
	if !strings.Contains(out, "generation queued") || strings.Contains(strings.ToLower(out), "sent") {
		t.Errorf("create output:\n%s", out)
	}

	// The same create again sends the same key, so the server returns the
	// first draft and charges nothing.
	run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring", "--category", "marketing", "--locale", "sv")
	if keys[1] != keys[0] {
		t.Errorf("repeat create sent a different key: %q vs %q", keys[1], keys[0])
	}

	exit, out, errOut = run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring", "--wait", "--json")
	if exit != 0 {
		t.Fatalf("create --wait exit=%d stderr=%s out=%s", exit, errOut, out)
	}
	env := envelopeOf(t, out)
	gen := env["data"].(map[string]any)["generation"].(map[string]any)["status"]
	if gen != "completed" || gets < 2 {
		t.Errorf("--wait returned generation=%v after %d gets", gen, gets)
	}
	if !strings.Contains(env["summary"].(string), "publish it in haij") {
		t.Errorf("summary = %q", env["summary"])
	}
}

func TestTemplatesCreateWaitFailedAndTimeout(t *testing.T) {
	gen := "failed"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(detail("draft", "pending")))
			return
		}
		_, _ = w.Write([]byte(detail("draft", gen)))
	}))
	defer srv.Close()
	configHome(t)
	old := pollInterval
	pollInterval = time.Millisecond
	defer func() { pollInterval = old }()

	exit, out, _ := run(t, srv, "create", "--name", "n", "--brief", "b", "--wait", "--json")
	if exit != 1 || envelopeOf(t, out)["error"].(map[string]any)["code"] != "generation_failed" {
		t.Errorf("failed generation: exit=%d out=%s", exit, out)
	}

	gen = "running"
	exit, out, _ = run(t, srv, "create", "--name", "n", "--brief", "b", "--wait", "--timeout", "20ms", "--json")
	if exit != 1 || envelopeOf(t, out)["error"].(map[string]any)["code"] != "generation_pending" {
		t.Errorf("timeout: exit=%d out=%s", exit, out)
	}

	exit, _, errOut := run(t, srv, "create", "--name", "n", "--brief", "b", "--timeout", "soon")
	if exit != 2 || !strings.Contains(errOut, "--timeout") {
		t.Errorf("bad --timeout: exit=%d stderr=%s", exit, errOut)
	}
}

func TestTemplatesCreateErrors(t *testing.T) {
	cases := []struct {
		name, status, retryAfter, body, want string
		exit                                 int
	}{
		{"credits", "402", "", `{"error":{"code":"payment_required","message":"Not enough AI credits to generate an email template."}}`, "out of AI credits", 1},
		{"unavailable", "503", "", `{"error":{"code":"ai_unavailable","message":"AI email generation is not available right now."}}`, "AI generation is off for now", 1},
		{"busy", "409", "5", `{"error":{"code":"ai_busy","message":"Another AI request for this company is in progress."}}`, "Retry after 5s.", 1},
		{"rate", "429", "60", `{"error":{"code":"rate_limit_exceeded","message":"Too many template creations."}}`, "Retry after 60s.", 1},
		{"invalid", "422", "", `{"error":{"code":"validation_failed","message":"Email template validation failed.","details":{"brief":["is too long (maximum is 2000 characters)"],"name":["can't be blank"]}}}`, "\n  brief: is too long (maximum is 2000 characters)\n  name: can't be blank", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				code := map[string]int{"402": 402, "503": 503, "409": 409, "429": 429, "422": 422}[tc.status]
				w.WriteHeader(code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			configHome(t)

			exit, _, errOut := run(t, srv, "create", "--name", "n", "--brief", "b")
			if exit != tc.exit {
				t.Errorf("exit=%d want %d", exit, tc.exit)
			}
			if !strings.Contains(errOut, tc.want) {
				t.Errorf("stderr lacks %q:\n%s", tc.want, errOut)
			}
		})
	}
}

func TestTemplatesUsageErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("no request expected, got %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()
	configHome(t)

	for _, args := range [][]string{
		{"create", "--brief", "b"},
		{"create", "--name", "n"},
		{"create", "--name", "n", "--brief", "   "},
		{"get"},
		{"preview", "--text"},
	} {
		if exit, _, _ := run(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d, want 2", args, exit)
		}
	}
	if exit, _, _ := run(t, srv, "publish", tplID); exit != 2 {
		t.Errorf("templates publish must not exist (exit=%d)", exit)
	}
}

// blockedDetail is a generated template whose blocks hold the
// placeholders #33 is about, next to blocks that must not warn. The
// block shape is haij's serialize_block: content per locale.
func blockedDetail(generation string) string {
	blocks := `[` +
		// A button left at "#" in en; sv has a real link.
		`{"id":"b1","zone":"body","block_type":"button","position":1,"parent_block_id":null,"column_index":null,` +
		`"content":{"en":{"label":"Shop now","url":"#"},"sv":{"label":"Handla","url":"https://example.com/sv"}},"body_html":{},"style":{}},` +
		// A rating with no form in any slot.
		`{"id":"b2","zone":"body","block_type":"rating","position":2,"parent_block_id":null,"column_index":null,` +
		`"content":{"en":{"question":"How was it?","form_id":"","style":"stars"},"sv":{"question":"Hur var det?"}},"body_html":{},"style":{}},` +
		// A form CTA whose form sits in one slot only: a shared setting, so no warning.
		`{"id":"b3","zone":"body","block_type":"form_cta","position":3,"parent_block_id":null,"column_index":null,` +
		`"content":{"sv":{"form_id":"019250f0-0000-7000-8000-00000000f001","button_text":"Svara"}},"body_html":{},"style":{}},` +
		// An image with no link is not a link: no warning.
		`{"id":"b4","zone":"body","block_type":"image","position":4,"parent_block_id":null,"column_index":null,` +
		`"content":{"en":{"src":"https://example.com/a.png","link_url":""}},"body_html":{},"style":{}},` +
		// A button with no content at all renders href="#" too.
		`{"id":5,"zone":"body","block_type":"button","position":5,"parent_block_id":null,"column_index":null,` +
		`"content":{},"body_html":{},"style":{}}` +
		`]`
	return strings.Replace(detail("draft", generation), `"blocks":[]`, `"blocks":`+blocks, 1)
}

func TestTemplatesBlockWarnings(t *testing.T) {
	gets := 0
	clean := false
	postGen := "pending"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case clean:
			_, _ = w.Write([]byte(detail("draft", "completed")))
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(blockedDetail(postGen)))
		default:
			gets++
			_, _ = w.Write([]byte(blockedDetail("completed")))
		}
	}))
	defer srv.Close()
	configHome(t)
	old := pollInterval
	pollInterval = time.Millisecond
	defer func() { pollInterval = old }()

	type want struct{ id, typ, locale, code string }
	wanted := []want{
		{"b1", "button", "en", "placeholder_url"},
		{"b2", "rating", "", "rating_without_form"},
		{"5", "button", "", "placeholder_url"},
	}
	checkJSON := func(name, out string) {
		t.Helper()
		env := envelopeOf(t, out)
		data := env["data"].(map[string]any)
		if data["id"] != tplID || data["blocks"] == nil {
			t.Errorf("%s: data lost the template's own fields: %v", name, data)
		}
		got, ok := data["warnings"].([]any)
		if !ok || len(got) != len(wanted) {
			t.Fatalf("%s: warnings = %v, want %d", name, data["warnings"], len(wanted))
		}
		for i, w := range wanted {
			g := got[i].(map[string]any)
			locale, _ := g["locale"].(string)
			if g["block_id"] != w.id || g["block_type"] != w.typ || locale != w.locale || g["code"] != w.code || g["message"] == "" {
				t.Errorf("%s: warning %d = %v, want %+v", name, i, g, w)
			}
		}
		if !strings.Contains(env["summary"].(string), "3 block warnings") {
			t.Errorf("%s: summary = %q", name, env["summary"])
		}
	}

	// get --json: the warnings ride in data, the exit code stays 0.
	exit, out, errOut := run(t, srv, "get", tplID, "--json")
	if exit != 0 {
		t.Fatalf("get --json exit=%d stderr=%s", exit, errOut)
	}
	checkJSON("get", out)

	// get for a person: one stderr line per warning.
	exit, out, errOut = run(t, srv, "get", tplID)
	if exit != 0 {
		t.Fatalf("get exit=%d stderr=%s", exit, errOut)
	}
	if !strings.Contains(out, "blocks:          5") {
		t.Errorf("get output:\n%s", out)
	}
	for _, line := range []string{
		`warning: block b1 (button, en): button block url is "#"`,
		`warning: block b2 (rating): rating block has no form_id`,
		`warning: block 5 (button): button block url is empty`,
	} {
		if !strings.Contains(errOut, line) {
			t.Errorf("stderr lacks %q:\n%s", line, errOut)
		}
	}
	if strings.Contains(errOut, "b3") || strings.Contains(errOut, "b4") || strings.Contains(errOut, ", sv)") {
		t.Errorf("stderr warns about a block that is fine:\n%s", errOut)
	}

	// create --wait: same warnings once generation completes, exit 0.
	exit, out, errOut = run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring", "--wait", "--json")
	if exit != 0 {
		t.Fatalf("create --wait exit=%d stderr=%s out=%s", exit, errOut, out)
	}
	checkJSON("create --wait", out)
	exit, _, errOut = run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring", "--wait")
	if exit != 0 || strings.Count(errOut, "warning: ") != 3 {
		t.Errorf("create --wait (human) exit=%d stderr:\n%s", exit, errOut)
	}

	// create without --wait has no generated blocks to judge: its blocks
	// are not checked, and warnings is the create's own (none asked for
	// here), an empty array as haij answers it (haij#2578).
	_, out, _ = run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring", "--json")
	if got, has := envelopeOf(t, out)["data"].(map[string]any)["warnings"].([]any); !has || len(got) != 0 {
		t.Errorf("create without --wait: warnings = %v (present=%v)\n%s", got, has, out)
	}

	// A repeat create returns the first draft; once it has finished
	// generating, it is checked without --wait too.
	postGen = "completed"
	exit, out, errOut = run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring", "--json")
	if exit != 0 {
		t.Fatalf("finished create exit=%d stderr=%s", exit, errOut)
	}
	checkJSON("finished create", out)
	if _, _, errOut = run(t, srv, "create", "--name", "Spring launch", "--brief", "Announce spring"); strings.Count(errOut, "warning: ") != 3 {
		t.Errorf("finished create (human) stderr:\n%s", errOut)
	}

	// A clean template answers an empty array, never null.
	clean = true
	_, out, errOut = run(t, srv, "get", tplID, "--json")
	if !strings.Contains(out, `"warnings": []`) && !strings.Contains(out, `"warnings":[]`) {
		t.Errorf("clean template warnings not []: %s", out)
	}
	if _, _, errOut = run(t, srv, "get", tplID); errOut != "" {
		t.Errorf("clean template printed warnings: %s", errOut)
	}
}

// TestTemplatesLayoutAndDesign pins haij#2558: list and get show
// use_company_layout and the template's own design, and --json carries
// both as the server sent them.
func TestTemplatesLayoutAndDesign(t *testing.T) {
	body := `{"id":"` + tplID + `","name":{"en":"Welcome"},"subject":{"en":"Hi"},"description":null,"status":"published","category":null,` +
		`"starter":false,"owner_plugin_key":null,"form_id":null,"locales":["en"],"sendable_by_api":true,"use_company_layout":true,` +
		`"design":{"accent_color":"#ff0000","font_family":"Georgia"},"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/email_templates":
			_, _ = w.Write([]byte(`{"data":[` + body + `}],"has_more":false,"next_cursor":null}`))
		case "/api/v1/email_templates/" + tplID:
			_, _ = w.Write([]byte(`{"data":` + body + `,"generation":{"status":"none"},"blocks":[]}}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	configHome(t)

	exit, out, _ := run(t, srv, "list")
	if exit != 0 || !strings.Contains(out, "COMPANY_LAYOUT") {
		t.Fatalf("list: exit=%d\n%s", exit, out)
	}
	rows := strings.Split(strings.TrimSpace(out), "\n")
	if f := strings.Fields(rows[1]); f[len(f)-1] != "true" {
		t.Errorf("list row's company layout column = %q:\n%s", f[len(f)-1], out)
	}

	exit, out, _ = run(t, srv, "get", tplID)
	if exit != 0 {
		t.Fatalf("get exit=%d", exit)
	}
	for _, want := range []string{"company_layout:  true", `design:          {"accent_color":"#ff0000","font_family":"Georgia"}`} {
		if !strings.Contains(out, want) {
			t.Errorf("get lacks %q:\n%s", want, out)
		}
	}

	exit, out, _ = run(t, srv, "get", tplID, "--json")
	if exit != 0 {
		t.Fatalf("get --json exit=%d", exit)
	}
	data := envelopeOf(t, out)["data"].(map[string]any)
	if data["use_company_layout"] != true || data["design"].(map[string]any)["font_family"] != "Georgia" {
		t.Errorf("get --json data = %v", data)
	}
}

func TestTemplatesDesignBlank(t *testing.T) {
	if got := designLine(map[string]any{}); !strings.Contains(got, "follows the workspace brand") {
		t.Errorf("blank design = %q", got)
	}
	if got := designLine(map[string]any{"x": "a\x1b[31mb"}); strings.Contains(got, "\x1b") {
		t.Errorf("design line kept an escape: %q", got)
	}
}

// TestTemplatesPreviewContact pins haij#2558: --contact sends
// contact_id, a locale fallback is reported, and a missing contacts scope
// says which key to use.
func TestTemplatesPreviewContact(t *testing.T) {
	var query string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == 403 {
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"This API key does not have contacts scope."}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"locale":"en","html":"<p>Hi Ada</p>","text":"Hi Ada"}}`))
	}))
	defer srv.Close()
	configHome(t)

	exit, out, errOut := run(t, srv, "preview", tplID, "--contact", "c-1", "--locale=de")
	if exit != 0 || strings.TrimSpace(out) != "<p>Hi Ada</p>" {
		t.Fatalf("preview --contact: exit=%d out=%q stderr=%s", exit, out, errOut)
	}
	if !strings.Contains(query, "contact_id=c-1") || !strings.Contains(query, "locale=de") {
		t.Errorf("query = %q", query)
	}
	if !strings.Contains(errOut, "no de copy; rendered in en") {
		t.Errorf("locale fallback not reported: %q", errOut)
	}

	exit, out, _ = run(t, srv, "preview", tplID, "--contact=c-1", "--json")
	if exit != 0 || !strings.Contains(envelopeOf(t, out)["summary"].(string), "for contact c-1") {
		t.Errorf("preview --json: exit=%d out=%s", exit, out)
	}

	status = 403
	exit, _, errOut = run(t, srv, "preview", tplID, "--contact", "c-1")
	if exit != 3 || !strings.Contains(errOut, "contacts scope to preview for a contact") {
		t.Errorf("403: exit=%d stderr=%s", exit, errOut)
	}
}

// TestTemplatesPreviewTerminalSafe: a contact's name typed into a public
// form reaches the preview body; an escape in it never reaches the
// terminal, and the line breaks stay. --json is left to encoding/json.
func TestTemplatesPreviewTerminalSafe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"locale":"en","html":"<p>Hi \u001b[2JAda</p>\n<p>Bye</p>","text":"Hi \u001b]0;pwned\u0007Ada\nBye"}}`))
	}))
	defer srv.Close()
	configHome(t)

	for _, args := range [][]string{{"preview", tplID, "--contact", "c-1"}, {"preview", tplID, "--contact", "c-1", "--text"}} {
		exit, out, _ := run(t, srv, args...)
		if exit != 0 || strings.ContainsAny(out, "\x1b\x07") || !strings.Contains(out, "\n") {
			t.Errorf("%v: exit=%d out=%q", args, exit, out)
		}
	}
	_, out, _ := run(t, srv, "preview", tplID, "--contact", "c-1", "--json")
	if !strings.Contains(out, `\u001b`) {
		t.Errorf("--json lost the server's text: %s", out)
	}
}

// TestTemplatesCreateFormAndRating pins haij#2578: --form-id and --rating
// reach the request body and the derived key, a create without them keeps
// the key it always had, and the 202's warnings land in data.warnings (no
// block_id), survive --wait, and reach a person on stderr.
func TestTemplatesCreateFormAndRating(t *testing.T) {
	const formID = "019634f2-6c1a-7000-8000-000000000000"
	const warn = `"warnings":[{"code":"rating_not_on_plan","message":"The plan does not include the Rating block. The draft has no Rating block."}]`
	var mu sync.Mutex
	var bodies []map[string]map[string]any
	var keys []string
	postBody := strings.TrimSuffix(detail("draft", "pending"), "}") + "," + warn + "}"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/email_templates":
			body := map[string]map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			bodies = append(bodies, body)
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(postBody))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/email_templates/"+tplID:
			_, _ = w.Write([]byte(detail("draft", "completed")))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	configHome(t)
	old := pollInterval
	pollInterval = time.Millisecond
	defer func() { pollInterval = old }()

	exit, out, errOut := run(t, srv, "create", "--name", "n", "--brief", "b", "--form-id", formID, "--rating", "--json")
	if exit != 0 {
		t.Fatalf("create exit=%d stderr=%s", exit, errOut)
	}
	if got := bodies[0]["email_template"]; got["form_id"] != formID || got["rating"] != true {
		t.Errorf("request body = %v", bodies[0])
	}
	env := envelopeOf(t, out)
	ws, _ := env["data"].(map[string]any)["warnings"].([]any)
	if len(ws) != 1 {
		t.Fatalf("data.warnings = %v", env["data"])
	}
	w0 := ws[0].(map[string]any)
	if w0["code"] != "rating_not_on_plan" || w0["message"] == "" {
		t.Errorf("warning = %v", w0)
	}
	if _, has := w0["block_id"]; has {
		t.Errorf("a create warning names no block: %v", w0)
	}
	if !strings.Contains(env["summary"].(string), "1 warning: see data.warnings") {
		t.Errorf("summary = %q", env["summary"])
	}

	// The key follows form and rating; without them it is the one a
	// create had before they existed.
	run(t, srv, "create", "--name", "n", "--brief", "b", "--form-id="+formID, "--json")
	run(t, srv, "create", "--name", "n", "--brief", "b", "--json")
	if keys[0] == keys[1] || keys[1] == keys[2] || keys[0] == keys[2] {
		t.Errorf("keys did not follow --form-id/--rating: %q", keys)
	}
	if want := client.IdempotencyKey("default", "templates.create", []string{"--name=n", "--brief=b"}); keys[2] != want {
		t.Errorf("plain create key = %q, want the pre-#57 key %q", keys[2], want)
	}
	if got := bodies[2]["email_template"]; got["form_id"] != nil || got["rating"] != nil {
		t.Errorf("a create without them sent form_id/rating: %v", got)
	}

	// --wait: haij's get never repeats the create's warnings; they carry over.
	exit, out, errOut = run(t, srv, "create", "--name", "n", "--brief", "b", "--form-id", formID, "--rating", "--wait", "--json")
	if exit != 0 {
		t.Fatalf("create --wait exit=%d stderr=%s", exit, errOut)
	}
	ws, _ = envelopeOf(t, out)["data"].(map[string]any)["warnings"].([]any)
	if len(ws) != 1 || ws[0].(map[string]any)["code"] != "rating_not_on_plan" {
		t.Errorf("create --wait warnings = %v", ws)
	}

	// A person sees it as a warning: line on stderr, not on stdout.
	exit, out, errOut = run(t, srv, "create", "--name", "n", "--brief", "b", "--form-id", formID, "--rating")
	if exit != 0 || !strings.Contains(errOut, "warning: The plan does not include the Rating block.") || strings.Contains(out, "warning:") {
		t.Errorf("human create exit=%d stdout=%s stderr=%s", exit, out, errOut)
	}
}

// TestTemplatesCreateUseCompanyLayout pins #62 (haij#2581): unset sends
// no use_company_layout, so haij's default applies; true and false are
// sent as booleans and are part of the derived key; any other value is
// refused before a request.
func TestTemplatesCreateUseCompanyLayout(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]map[string]any
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		body := map[string]map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(detail("draft", "pending")))
	}))
	defer srv.Close()
	configHome(t)

	for _, args := range [][]string{
		{"create", "--name", "n", "--brief", "b", "--json"},
		{"create", "--name", "n", "--brief", "b", "--use-company-layout", "false", "--json"},
		{"create", "--name", "n", "--brief", "b", "--use-company-layout=true", "--json"},
	} {
		if exit, out, errOut := run(t, srv, args...); exit != 0 {
			t.Fatalf("%v: exit=%d out=%s stderr=%s", args, exit, out, errOut)
		}
	}
	if _, sent := bodies[0]["email_template"]["use_company_layout"]; sent {
		t.Errorf("unset sent use_company_layout: %v", bodies[0])
	}
	if got := bodies[1]["email_template"]["use_company_layout"]; got != false {
		t.Errorf("--use-company-layout false sent %v (%T)", got, got)
	}
	if got := bodies[2]["email_template"]["use_company_layout"]; got != true {
		t.Errorf("--use-company-layout=true sent %v (%T)", got, got)
	}
	if want := client.IdempotencyKey("default", "templates.create", []string{"--name=n", "--brief=b"}); keys[0] != want {
		t.Errorf("unset key = %q, want the key a create had before #62: %q", keys[0], want)
	}
	if keys[0] == keys[1] || keys[1] == keys[2] || keys[0] == keys[2] {
		t.Errorf("keys did not follow --use-company-layout: %q", keys)
	}

	exit, out, _ := run(t, srv, "create", "--name", "n", "--brief", "b", "--use-company-layout", "off", "--json")
	if exit != 2 || envelopeOf(t, out)["error"].(map[string]any)["code"] != "validation_failed" || !strings.Contains(out, "true or false") {
		t.Errorf("bad value: exit=%d out=%s", exit, out)
	}
	if len(bodies) != 3 {
		t.Errorf("a bad value reached the server (%d requests)", len(bodies))
	}
}
