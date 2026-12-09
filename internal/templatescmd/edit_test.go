package templatescmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/idemfake"
)

// Tests for editing a draft (#66, haij#2582). Every one runs on a fake.

const blockID = "019250f0-1c2e-7000-8000-0000000b1001"

const blockJSON = `{"id":"` + blockID + `","zone":"body","block_type":"button","position":2,"parent_block_id":null,` +
	`"column_index":null,"content":{"en":{"label":"Shop now","url":"https://example.com/shop"}},"body_html":{},"style":{}}`

// seen is one request an edit fake answered.
type seen struct {
	Method, URI, Key string
	Body             map[string]any
}

// editFake answers each "METHOD path" with a status and body, records
// every request, and fails the test on any other.
func editFake(t *testing.T, routes map[string]struct {
	status int
	body   string
}) (*httptest.Server, func() []seen) {
	t.Helper()
	var mu sync.Mutex
	var log []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s := seen{Method: r.Method, URI: r.RequestURI, Key: r.Header.Get("Idempotency-Key")}
		_ = json.Unmarshal(raw, &s.Body)
		mu.Lock()
		log = append(log, s)
		mu.Unlock()
		route, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(route.status)
		_, _ = w.Write([]byte(route.body))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []seen {
		mu.Lock()
		defer mu.Unlock()
		return append([]seen(nil), log...)
	}
}

type answer = struct {
	status int
	body   string
}

func inner(t *testing.T, s seen, key string) map[string]any {
	t.Helper()
	m, ok := s.Body[key].(map[string]any)
	if !ok {
		t.Fatalf("%s %s: body has no %q object: %v", s.Method, s.URI, key, s.Body)
	}
	return m
}

func TestTemplatesUpdate(t *testing.T) {
	srv, log := editFake(t, map[string]answer{
		"PATCH /api/v1/email_templates/" + tplID: {200, detail("draft", "completed")},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "update", tplID, "--locale", "sv", "--subject=God jul",
		"--design", `{"accent_color":"#0e1018","font_family":null}`, "--use-company-layout", "false", "--form-id", "", "--json")
	if exit != 0 {
		t.Fatalf("update exit=%d stderr=%s out=%s", exit, errOut, out)
	}
	r := log()[0]
	if r.Key != "" {
		t.Errorf("update sent an Idempotency-Key %q; a state change must not", r.Key)
	}
	body := inner(t, r, "email_template")
	if body["locale"] != "sv" || body["subject"] != "God jul" || body["use_company_layout"] != false {
		t.Errorf("body = %v", body)
	}
	if _, sent := body["name"]; sent {
		t.Errorf("--name not given but sent: %v", body)
	}
	if v, has := body["form_id"]; !has || v != nil {
		t.Errorf(`--form-id "" must send form_id null: %v`, body)
	}
	design, _ := body["design"].(map[string]any)
	if v, has := design["font_family"]; !has || v != nil || design["accent_color"] != "#0e1018" {
		t.Errorf("design = %v (null must stay, it removes the key)", design)
	}
	env := envelopeOf(t, out)
	if !strings.HasPrefix(env["summary"].(string), "Updated draft template") {
		t.Errorf("summary = %q", env["summary"])
	}
	if _, has := env["data"].(map[string]any)["warnings"]; !has {
		t.Errorf("update data has no warnings array: %s", out)
	}

	// Refused before a request: nothing to change, a design that is not an
	// object, a layout value that is not true/false.
	for _, tc := range []struct {
		args []string
		code string
	}{
		{[]string{"update", tplID}, "nothing_to_update"},
		{[]string{"update", tplID, "--design", `{}`}, "nothing_to_update"},
		{[]string{"update", tplID, "--design", `["x"]`}, "validation_failed"},
		{[]string{"update", tplID, "--use-company-layout", "yes"}, "validation_failed"},
		{[]string{"update", "--name", "x"}, "missing_template_id"},
		// A bare trailing --form-id is a forgotten value, not an unlink.
		{[]string{"update", tplID, "--form-id"}, "validation_failed"},
	} {
		exit, out, _ := run(t, srv, append(tc.args, "--json")...)
		if exit != 2 || envelopeOf(t, out)["error"].(map[string]any)["code"] != tc.code {
			t.Errorf("%v: exit=%d out=%s", tc.args, exit, out)
		}
	}
	if n := len(log()); n != 1 {
		t.Errorf("a refused update reached the server: %d requests", n)
	}
}

func TestTemplatesBlocksAddUpdateMoveRemove(t *testing.T) {
	base := "/api/v1/email_templates/" + tplID + "/blocks"
	srv, log := editFake(t, map[string]answer{
		"POST " + base:                   {201, `{"data":` + blockJSON + `}`},
		"PATCH " + base + "/" + blockID:  {200, `{"data":` + blockJSON + `}`},
		"DELETE " + base + "/" + blockID: {204, ``},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "blocks", "add", tplID, "--zone", "body", "--type=button", "--position", "2",
		"--content", `{"label":"Shop now","url":"https://example.com/shop","hidden":null}`, "--json")
	if exit != 0 {
		t.Fatalf("blocks add exit=%d stderr=%s out=%s", exit, errOut, out)
	}
	r := log()[0]
	b := inner(t, r, "block")
	if b["zone"] != "body" || b["block_type"] != "button" || b["position"] != float64(2) {
		t.Errorf("add body = %v", b)
	}
	if c, _ := b["content"].(map[string]any); c["label"] != "Shop now" {
		t.Errorf("add content = %v", b["content"])
	}
	if r.Key != "" {
		t.Errorf("blocks add derived an Idempotency-Key %q; two identical blocks are a fair request", r.Key)
	}
	if env := envelopeOf(t, out); !strings.HasPrefix(env["summary"].(string), "Added button block "+blockID) {
		t.Errorf("add summary = %q", env["summary"])
	}

	// Human output names the block's id, zone and position.
	_, out, _ = run(t, srv, "blocks", "add", tplID, "--zone", "body", "--type", "button")
	if !strings.Contains(out, "id:        "+blockID) || !strings.Contains(out, "position:  2") {
		t.Errorf("add human output:\n%s", out)
	}

	exit, out, _ = run(t, srv, "blocks", "update", tplID, blockID, "--locale", "sv", "--content", `{"label":"Handla"}`, "--style", `{"radius":null}`, "--json")
	if exit != 0 {
		t.Fatalf("blocks update exit=%d out=%s", exit, out)
	}
	u := inner(t, log()[2], "block")
	if u["locale"] != "sv" || u["zone"] != nil || u["block_type"] != nil || u["position"] != nil {
		t.Errorf("update body = %v (zone, type and position must not be sent)", u)
	}
	if st, _ := u["style"].(map[string]any); len(st) != 1 || st["radius"] != nil {
		t.Errorf("update style = %v", u["style"])
	}

	// main's flag check refuses anything but --position on move; even
	// past it, move sends position alone.
	exit, out, _ = run(t, srv, "blocks", "move", tplID, blockID, "--position", "0", "--content", `{"label":"x"}`, "--json")
	if exit != 0 {
		t.Fatalf("blocks move exit=%d out=%s", exit, out)
	}
	if m := inner(t, log()[3], "block"); len(m) != 1 || m["position"] != float64(0) {
		t.Errorf("move body = %v, want position alone", m)
	}
	if !strings.Contains(envelopeOf(t, out)["summary"].(string), "to position 0") {
		t.Errorf("move summary: %s", out)
	}

	exit, out, _ = run(t, srv, "blocks", "remove", tplID, blockID, "--json")
	if exit != 0 || log()[4].Method != http.MethodDelete {
		t.Fatalf("blocks remove exit=%d out=%s", exit, out)
	}
	if d := envelopeOf(t, out)["data"].(map[string]any); d["template_id"] != tplID || d["block_id"] != blockID {
		t.Errorf("remove data = %v", d)
	}

	for _, tc := range []struct {
		args []string
		code string
	}{
		{[]string{"blocks", "add", tplID, "--zone", "body"}, "validation_failed"},
		{[]string{"blocks", "add", tplID, "--zone", "body", "--type", "text", "--position", "-1"}, "validation_failed"},
		{[]string{"blocks", "add", tplID, "--zone", "body", "--type", "text", "--content", `"hi"`}, "validation_failed"},
		{[]string{"blocks", "add", "--zone", "body", "--type", "text"}, "missing_template_id"},
		{[]string{"blocks", "update", tplID, blockID}, "nothing_to_update"},
		{[]string{"blocks", "update", tplID, blockID, "--content", `{}`}, "nothing_to_update"},
		{[]string{"blocks", "update", tplID, "--content", `{"a":"b"}`}, "missing_block_id"},
		{[]string{"blocks", "move", tplID, blockID}, "validation_failed"},
		{[]string{"blocks", "move", tplID, blockID, "--position"}, "validation_failed"},
		{[]string{"blocks", "remove", tplID}, "missing_block_id"},
	} {
		exit, out, _ := run(t, srv, append(tc.args, "--json")...)
		if exit != 2 || envelopeOf(t, out)["error"].(map[string]any)["code"] != tc.code {
			t.Errorf("%v: exit=%d out=%s", tc.args, exit, out)
		}
	}
	if n := len(log()); n != 5 {
		t.Errorf("a refused block command reached the server: %d requests", n)
	}
}

// TestTemplatesBlocksAddIdempotencyKey: a key is sent only when given,
// and an answer haij replays from its key cache is marked (#47).
func TestTemplatesBlocksAddIdempotencyKey(t *testing.T) {
	creates := 0
	fake := idemfake.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		creates++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":` + blockJSON + `}`))
	}))
	srv := httptest.NewServer(fake)
	defer srv.Close()
	configHome(t)

	args := []string{"blocks", "add", tplID, "--zone", "body", "--type", "divider", "--json"}
	run(t, srv, args...)
	run(t, srv, args...)
	if creates != 2 {
		t.Errorf("two identical adds without a key made %d blocks, want 2", creates)
	}

	keyed := append(args, "--idempotency-key", "k-1")
	_, out, _ := run(t, srv, keyed...)
	if envelopeOf(t, out)["replayed"] == true {
		t.Errorf("a first keyed add is marked replayed: %s", out)
	}
	_, out, _ = run(t, srv, keyed...)
	env := envelopeOf(t, out)
	if env["replayed"] != true || creates != 3 {
		t.Errorf("a repeat keyed add: replayed=%v creates=%d\n%s", env["replayed"], creates, out)
	}
}

func TestTemplatesLocalesAdd(t *testing.T) {
	status := http.StatusCreated
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/email_templates/"+tplID+"/locales" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(detail("draft", "completed")))
	}))
	defer srv.Close()
	configHome(t)

	exit, out, _ := run(t, srv, "locales", "add", tplID, "de", "--json")
	if exit != 0 || bodies[0]["locale"] != "de" {
		t.Fatalf("locales add exit=%d body=%v out=%s", exit, bodies, out)
	}
	if s := envelopeOf(t, out)["summary"].(string); !strings.HasPrefix(s, "Added de to template") {
		t.Errorf("201 summary = %q", s)
	}
	status = http.StatusOK
	_, out, _ = run(t, srv, "locales", "add", tplID, "de")
	if !strings.Contains(out, "already has de; nothing changed") {
		t.Errorf("200 output:\n%s", out)
	}

	exit, out, _ = run(t, srv, "locales", "add", tplID, "--json")
	if exit != 2 || envelopeOf(t, out)["error"].(map[string]any)["code"] != "validation_failed" {
		t.Errorf("no locale: exit=%d out=%s", exit, out)
	}
	if len(bodies) != 2 {
		t.Errorf("a locales add without a locale reached the server: %d requests", len(bodies))
	}
}

// TestTemplatesLocaleLeftToHaij: the CLI keeps no language list. `ar`
// reaches haij, which refuses it since haij#2609 with the languages it
// takes; a person sees them. And an edit in a language the template
// already has goes through, whatever it is.
func TestTemplatesLocaleLeftToHaij(t *testing.T) {
	const refusal = `{"error":{"code":"validation_failed","message":"Unknown locale.","details":{"locale":["must be one of: en, es, fr, de, it, pt, nl, pl, sv, no, da, fi"]}}}`
	srv, log := editFake(t, map[string]answer{
		"POST /api/v1/email_templates/" + tplID + "/locales":            {422, refusal},
		"PATCH /api/v1/email_templates/" + tplID:                        {200, detail("draft", "completed")},
		"PATCH /api/v1/email_templates/" + tplID + "/blocks/" + blockID: {200, `{"data":` + blockJSON + `}`},
	})
	configHome(t)

	exit, _, errOut := run(t, srv, "locales", "add", tplID, "ar")
	if exit != 1 || !strings.Contains(errOut, "locale: must be one of: en, es, fr, de, it, pt, nl, pl, sv, no, da, fi") {
		t.Errorf("ar: exit=%d stderr:\n%s", exit, errOut)
	}
	if r := log()[0]; r.Body["locale"] != "ar" {
		t.Errorf("locales add sent %v", r.Body)
	}

	if exit, out, _ := run(t, srv, "update", tplID, "--locale", "ar", "--name", "x", "--json"); exit != 0 {
		t.Errorf("update --locale ar: exit=%d out=%s", exit, out)
	}
	if exit, out, _ := run(t, srv, "blocks", "update", tplID, blockID, "--locale", "ar", "--content", `{"a":"b"}`, "--json"); exit != 0 {
		t.Errorf("blocks update --locale ar: exit=%d out=%s", exit, out)
	}
	if got := inner(t, log()[1], "email_template")["locale"]; got != "ar" {
		t.Errorf("update sent locale %v", got)
	}
}

// TestTemplatesEditRefusals: haij's draft-only answers reach a person
// with what to do, and --json keeps the code and details as sent.
func TestTemplatesEditRefusals(t *testing.T) {
	cases := []struct {
		name, retryAfter, body, want string
		status                       int
	}{
		{"published", "", `{"error":{"code":"invalid_state","message":"Only a draft is edited over the API; this template is published. Edit it in the app."}}`,
			"The API edits drafts only", 422},
		{"generating", "5", `{"error":{"code":"generation_in_progress","message":"The AI is still writing this template."}}`,
			"Wait until haij templates get shows generation.status completed or failed. Retry after 5s.", 409},
		{"invalid", "", `{"error":{"code":"validation_failed","message":"Email template block validation failed.","details":{"content.url":["must be an http, https, mailto or tel link, # or one merge tag"],"content.column_count":["must be 1, 2 or 3, the counts the builder offers"]}}}`,
			"\n  content.column_count: must be 1, 2 or 3, the counts the builder offers\n  content.url: must be an http", 422},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			configHome(t)

			exit, _, errOut := run(t, srv, "blocks", "update", tplID, blockID, "--content", `{"url":"javascript:x"}`)
			if exit != 1 || !strings.Contains(errOut, tc.want) {
				t.Errorf("exit=%d stderr:\n%s\nwant it to contain %q", exit, errOut, tc.want)
			}
			_, out, _ := run(t, srv, "blocks", "update", tplID, blockID, "--content", `{"url":"javascript:x"}`, "--json")
			var want map[string]any
			_ = json.Unmarshal([]byte(tc.body), &want)
			got := envelopeOf(t, out)["error"].(map[string]any)
			if got["code"] != want["error"].(map[string]any)["code"] {
				t.Errorf("--json error = %v", got)
			}
		})
	}
}

// TestTemplatesGetListsBlocks: a person sees each block's id, by zone and
// position, a nested block under its parent, so they can edit one.
func TestTemplatesGetListsBlocks(t *testing.T) {
	blocks := `[` +
		`{"id":"b-foot","zone":"footer","block_type":"text","position":0,"parent_block_id":null,"column_index":null},` +
		`{"id":"b-col","zone":"body","block_type":"columns","position":1,"parent_block_id":null,"column_index":null},` +
		`{"id":"b-in1","zone":"body","block_type":"button","position":0,"parent_block_id":"b-col","column_index":1},` +
		`{"id":"b-in0","zone":"body","block_type":"image","position":0,"parent_block_id":"b-col","column_index":0},` +
		`{"id":"b-top","zone":"body","block_type":"heading","position":0,"parent_block_id":null,"column_index":null}]`
	body := strings.Replace(detail("draft", "completed"), `"blocks":[]`, `"blocks":`+blocks, 1)
	srv, _ := editFake(t, map[string]answer{"GET /api/v1/email_templates/" + tplID: {200, body}})
	configHome(t)

	exit, out, _ := run(t, srv, "get", tplID)
	if exit != 0 {
		t.Fatalf("get exit=%d", exit)
	}
	var ids []string
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[len(f)-1], "b-") {
			ids = append(ids, f[len(f)-1])
		}
	}
	if got := strings.Join(ids, " "); got != "b-top b-col b-in0 b-in1 b-foot" {
		t.Errorf("block order = %q\n%s", got, out)
	}
	if !strings.Contains(out, "    column 1") {
		t.Errorf("a nested block is not indented under its parent:\n%s", out)
	}
}
