package mcpcmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/idemfake"
	"github.com/uppereight/haij-cli/internal/mcptools"
)

// Tests for the contact tag tools (haij#2605) and the draft-template
// editing tools (haij#2582). All run on fakes.

const editBlockJSON = `{"data":{"id":"b1","zone":"body","block_type":"button","position":2,"parent_block_id":null,"column_index":null,"content":{"en":{"label":"Shop"}},"body_html":{},"style":{}}}`

func structured(t *testing.T, res any) map[string]any {
	t.Helper()
	text := res.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("result is not a JSON object: %v\n%s", err, text)
	}
	return m
}

func TestTagContactTools(t *testing.T) {
	for _, tc := range []struct {
		status int
		tagged bool
	}{{201, true}, {200, false}} {
		h, seen := handlerAgainst(t, tc.status, `{"data":{"id":"c1","tags":["VIP customers"]}}`)
		res, err := h(context.Background(), "haij_tag_contact", map[string]any{"contact_id": "c1", "name": "VIP customers"})
		if err != nil {
			t.Fatal(err)
		}
		r := seen()[0]
		if r.Method != "POST" || r.Path != "/api/v1/contacts/c1/tags" || r.Body["tag"]["name"] != "VIP customers" || r.Key != "" {
			t.Errorf("request = %+v", r)
		}
		got := structured(t, res)
		if got["tagged"] != tc.tagged {
			t.Errorf("%d: tagged = %v, want %v", tc.status, got["tagged"], tc.tagged)
		}
		if tags, _ := got["contact"].(map[string]any)["tags"].([]any); len(tags) != 1 {
			t.Errorf("contact.tags = %v", got["contact"])
		}
	}

	h, seen := handlerAgainst(t, 204, ``)
	res, err := h(context.Background(), "haij_untag_contact", map[string]any{"contact_id": "c1", "name": "VIP customers"})
	if err != nil {
		t.Fatal(err)
	}
	if r := seen()[0]; r.Method != "DELETE" || r.Path != "/api/v1/contacts/c1/tags/VIP customers" {
		t.Errorf("untag request = %+v", r)
	}
	if got := structured(t, res); got["contact_id"] != "c1" || got["tag"] != "VIP customers" {
		t.Errorf("untag result = %v", got)
	}

	for _, args := range []map[string]any{{"contact_id": "c1"}, {"contact_id": "c1", "name": "  "}, {"name": "VIP"}} {
		if _, err := h(context.Background(), "haij_tag_contact", args); codeOf(err) != "validation_failed" {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	if len(seen()) != 1 {
		t.Errorf("a refused call reached the server: %d requests", len(seen()))
	}
}

func TestUpdateTemplateTool(t *testing.T) {
	h, seen := handlerAgainst(t, 200, `{"data":{"id":"tpl1","status":"draft","generation":{"status":"completed"},"blocks":[]}}`)
	res, err := h(context.Background(), "haij_update_template", map[string]any{
		"template_id": "tpl1", "locale": "sv", "subject": "God jul",
		"design": map[string]any{"accent_color": "#0e1018", "font_family": nil}, "form_id": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := seen()[0]
	b := r.Body["email_template"]
	if r.Method != "PATCH" || r.Path != "/api/v1/email_templates/tpl1" || r.Key != "" {
		t.Errorf("request = %+v", r)
	}
	if b["locale"] != "sv" || b["subject"] != "God jul" {
		t.Errorf("body = %v", b)
	}
	if v, has := b["form_id"]; !has || v != nil {
		t.Errorf("form_id null must be sent as null (unlink): %v", b)
	}
	if d, _ := b["design"].(map[string]any); d["accent_color"] != "#0e1018" {
		t.Errorf("design = %v", b["design"])
	} else if v, has := d["font_family"]; !has || v != nil {
		t.Errorf("design null must stay (it removes the key): %v", d)
	}
	for _, key := range []string{"name", "use_company_layout"} {
		if _, sent := b[key]; sent {
			t.Errorf("%s sent although not given: %v", key, b)
		}
	}
	if _, has := structured(t, res)["warnings"]; !has {
		t.Errorf("result has no warnings array")
	}

	for _, args := range []map[string]any{{"template_id": "tpl1"}, {"template_id": "tpl1", "design": map[string]any{}}, {"template_id": "tpl1", "design": "x"}, {"subject": "x"}} {
		if _, err := h(context.Background(), "haij_update_template", args); codeOf(err) != "validation_failed" {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	if len(seen()) != 1 {
		t.Errorf("a refused update reached the server: %d requests", len(seen()))
	}
}

func TestTemplateBlockTools(t *testing.T) {
	h, seen := handlerAgainst(t, 201, editBlockJSON)
	res, err := h(context.Background(), "haij_add_template_block", map[string]any{
		"template_id": "tpl1", "zone": "body", "block_type": "button", "position": float64(2),
		"content": map[string]any{"label": "Shop", "url": "https://example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := seen()[0]
	b := r.Body["block"]
	if r.Method != "POST" || r.Path != "/api/v1/email_templates/tpl1/blocks" || b["zone"] != "body" || b["block_type"] != "button" || b["position"] != float64(2) {
		t.Errorf("add request = %+v", r)
	}
	if r.Key != "" {
		t.Errorf("add derived an Idempotency-Key %q; two identical blocks are a fair request", r.Key)
	}
	if structured(t, res)["id"] != "b1" {
		t.Errorf("add result = %v", structured(t, res))
	}

	for _, args := range []map[string]any{
		{"template_id": "tpl1", "zone": "body"},
		{"template_id": "tpl1", "zone": "body", "block_type": "text", "position": float64(1.5)},
		{"template_id": "tpl1", "zone": "body", "block_type": "text", "position": float64(-1)},
		{"template_id": "tpl1", "zone": "body", "block_type": "text", "content": "hi"},
	} {
		if _, err := h(context.Background(), "haij_add_template_block", args); codeOf(err) != "validation_failed" {
			t.Errorf("%v: err = %v", args, err)
		}
	}

	h, seen = handlerAgainst(t, 200, editBlockJSON)
	if _, err := h(context.Background(), "haij_update_template_block", map[string]any{"template_id": "tpl1", "block_id": "b1", "position": float64(0)}); err != nil {
		t.Fatal(err)
	}
	if r := seen()[0]; r.Method != "PATCH" || r.Path != "/api/v1/email_templates/tpl1/blocks/b1" || len(r.Body["block"]) != 1 || r.Body["block"]["position"] != float64(0) {
		t.Errorf("move request = %+v (want position alone)", r)
	}
	if _, err := h(context.Background(), "haij_update_template_block", map[string]any{"template_id": "tpl1", "block_id": "b1", "locale": "sv",
		"content": map[string]any{"label": "Handla", "old": nil}}); err != nil {
		t.Fatal(err)
	}
	if c, _ := seen()[1].Body["block"]["content"].(map[string]any); c["label"] != "Handla" {
		t.Errorf("update content = %v", seen()[1].Body)
	} else if v, has := c["old"]; !has || v != nil {
		t.Errorf("content null must stay: %v", c)
	}
	if _, err := h(context.Background(), "haij_update_template_block", map[string]any{"template_id": "tpl1", "block_id": "b1", "locale": "sv"}); codeOf(err) != "validation_failed" {
		t.Errorf("nothing to update: err = %v", err)
	}

	h, seen = handlerAgainst(t, 204, ``)
	res, err = h(context.Background(), "haij_remove_template_block", map[string]any{"template_id": "tpl1", "block_id": "b1"})
	if err != nil {
		t.Fatal(err)
	}
	if r := seen()[0]; r.Method != "DELETE" || r.Path != "/api/v1/email_templates/tpl1/blocks/b1" {
		t.Errorf("remove request = %+v", r)
	}
	if got := structured(t, res); got["template_id"] != "tpl1" || got["block_id"] != "b1" {
		t.Errorf("remove result = %v", got)
	}
}

// TestAddTemplateBlockToolIdempotencyKey: a key only when given, and a
// replayed answer is flagged (#47).
func TestAddTemplateBlockToolIdempotencyKey(t *testing.T) {
	creates := 0
	srv := httptest.NewServer(idemfake.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		creates++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(editBlockJSON))
	})))
	defer srv.Close()
	h := newToolCallHandler(client.New(client.Config{BaseURL: srv.URL, Token: "t"}))

	args := map[string]any{"template_id": "tpl1", "zone": "body", "block_type": "divider"}
	for i := 0; i < 2; i++ {
		if _, err := h(context.Background(), "haij_add_template_block", args); err != nil {
			t.Fatal(err)
		}
	}
	if creates != 2 {
		t.Errorf("two adds without a key made %d blocks, want 2", creates)
	}
	args["idempotency_key"] = "k-1"
	first, _ := h(context.Background(), "haij_add_template_block", args)
	again, _ := h(context.Background(), "haij_add_template_block", args)
	if _, flagged := first.(map[string]any)["_meta"]; flagged {
		t.Errorf("a first keyed add is flagged as a replay")
	}
	if meta, _ := again.(map[string]any)["_meta"].(map[string]any); meta["haij/replayed"] != true || creates != 3 {
		t.Errorf("a repeat keyed add: _meta=%v creates=%d", again.(map[string]any)["_meta"], creates)
	}
}

func TestAddTemplateLocaleTool(t *testing.T) {
	status := http.StatusCreated
	var bodies []map[string]any
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"data":{"id":"tpl1","locales":["en","de"],"generation":{"status":"completed"},"blocks":[]}}`))
	}))
	defer srv.Close()
	h := newToolCallHandler(client.New(client.Config{BaseURL: srv.URL, Token: "t"}))

	for _, tc := range []struct {
		status int
		added  bool
	}{{http.StatusCreated, true}, {http.StatusOK, false}} {
		status = tc.status
		res, err := h(context.Background(), "haij_add_template_locale", map[string]any{"template_id": "tpl1", "locale": "de"})
		if err != nil {
			t.Fatal(err)
		}
		got := structured(t, res)
		if got["added"] != tc.added {
			t.Errorf("%d: added = %v", tc.status, got["added"])
		}
		if tpl, _ := got["template"].(map[string]any); tpl["id"] != "tpl1" {
			t.Errorf("template = %v", got["template"])
		} else if _, has := tpl["warnings"]; !has {
			t.Errorf("template has no warnings array: %v", tpl)
		}
	}
	if paths[0] != "POST /api/v1/email_templates/tpl1/locales" || bodies[0]["locale"] != "de" {
		t.Errorf("request = %s %v", paths[0], bodies[0])
	}
	if _, err := h(context.Background(), "haij_add_template_locale", map[string]any{"template_id": "tpl1"}); codeOf(err) != "validation_failed" || len(paths) != 2 {
		t.Errorf("no locale: err = %v, requests = %d", err, len(paths))
	}
}

// TestEditToolsAreWrites: the new tools are writes, so `mcp serve
// --read-only` neither lists nor runs them, and the remove tool says it
// destroys.
func TestEditToolsAreWrites(t *testing.T) {
	want := map[string]bool{ // destructive?
		"haij_tag_contact": false, "haij_untag_contact": false,
		"haij_update_template": false, "haij_add_template_block": false, "haij_update_template_block": false,
		"haij_remove_template_block": true, "haij_add_template_locale": false,
	}
	found := 0
	for _, tool := range mcptools.All().Tools {
		destructive, ok := want[tool.Name]
		if !ok {
			continue
		}
		found++
		if tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is marked read-only", tool.Name)
		}
		if tool.Annotations.DestructiveHint != destructive {
			t.Errorf("%s: destructiveHint = %v, want %v", tool.Name, tool.Annotations.DestructiveHint, destructive)
		}
		if !strings.Contains(tool.Description, "draft") && strings.Contains(tool.Name, "template") {
			t.Errorf("%s does not say it edits drafts only", tool.Name)
		}
	}
	if found != len(want) {
		t.Errorf("found %d of the %d new tools in the catalogue", found, len(want))
	}
}

// TestUpdateFormTool: haij_update_form sends only the arguments given
// (false included), refuses an empty call before any request, and is a
// write that --read-only hides.
func TestUpdateFormTool(t *testing.T) {
	h, seen := handlerAgainst(t, 200, `{"data":{"id":"F1","title":"Lead capture","status":"published","display_mode":"one_per_page","save_progress_on_device":false}}`)
	res, err := h(context.Background(), "haij_update_form", map[string]any{
		"form_id": "F1", "display_mode": "one_per_page", "save_progress_on_device": false, "description": "",
	})
	if err != nil {
		t.Fatal(err)
	}
	r := seen()[0]
	f := r.Body["form"]
	if r.Method != "PATCH" || r.Path != "/api/v1/forms/F1" || r.Key != "" {
		t.Errorf("request = %+v", r)
	}
	if f["display_mode"] != "one_per_page" || f["save_progress_on_device"] != false || f["description"] != "" {
		t.Errorf("body = %v (false and \"\" must be sent)", f)
	}
	if _, sent := f["title"]; sent {
		t.Errorf("title sent although not given: %v", f)
	}
	if got := structured(t, res); got["id"] != "F1" || got["save_progress_on_device"] != false {
		t.Errorf("result = %v", got)
	}

	for _, args := range []map[string]any{{"form_id": "F1"}, {"title": "x"}} {
		if _, err := h(context.Background(), "haij_update_form", args); codeOf(err) != "validation_failed" {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	if len(seen()) != 1 {
		t.Errorf("a refused update reached the server: %d requests", len(seen()))
	}

	for _, tool := range mcptools.All().Tools {
		if tool.Name == "haij_update_form" && (tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint || !tool.Annotations.IdempotentHint) {
			t.Errorf("haij_update_form annotations = %+v, want a non-destructive idempotent write", tool.Annotations)
		}
	}
}

// TestFormTextToolsInALocale pins #31 (haij#2568) in MCP: locale and the
// texts reach the body, "" is sent (it removes a language's text), a blank
// locale is refused, and haij_get_form keeps the fields and translations.
func TestFormTextToolsInALocale(t *testing.T) {
	h, seen := handlerAgainst(t, 200, `{"data":{"id":"F1","title":"Contact us","locales":["en","sv"],"translations":{"sv":{"title":"Kontakta oss"}},`+
		`"fields":[{"id":"f1","type":"short_text","label":"Name","placeholder":null,"hint":null,"required":false,"position":1,"config":{},"translations":{"sv":{"label":"Namn"}}}]}}`)
	if _, err := h(context.Background(), "haij_update_form", map[string]any{"form_id": "F1", "locale": "sv", "success_message": "Tack!", "back_button_label": ""}); err != nil {
		t.Fatal(err)
	}
	f := seen()[0].Body["form"]
	if f["locale"] != "sv" || f["success_message"] != "Tack!" {
		t.Errorf("update_form body = %v", f)
	}
	if v, sent := f["back_button_label"]; !sent || v != "" {
		t.Errorf(`"" must be sent: %v`, f)
	}
	if _, err := h(context.Background(), "haij_update_form", map[string]any{"form_id": "F1", "locale": " ", "title": "x"}); codeOf(err) != "validation_failed" {
		t.Errorf("blank locale: err = %v", err)
	}

	if _, err := h(context.Background(), "haij_update_field", map[string]any{"form_id": "F1", "field_id": "f1", "locale": "sv", "alt_text": "Logga"}); err != nil {
		t.Fatal(err)
	}
	if b := seen()[1].Body["field"]; b["locale"] != "sv" || b["alt_text"] != "Logga" {
		t.Errorf("update_field body = %v", b)
	}
	if n := len(seen()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}

	res, err := h(context.Background(), "haij_get_form", map[string]any{"form_id": "F1"})
	if err != nil {
		t.Fatal(err)
	}
	got := structured(t, res)
	fields, _ := got["fields"].([]any)
	if len(fields) != 1 || got["locales"] == nil {
		t.Fatalf("haij_get_form dropped fields or locales: %v", got)
	}
	if tr, _ := fields[0].(map[string]any)["translations"].(map[string]any); tr["sv"].(map[string]any)["label"] != "Namn" {
		t.Errorf("field translations = %v", fields[0])
	}
}
