package mcpcmd

import (
	"context"
	"strings"
	"testing"
)

// TestPageTools: the section tools reach the pages routes with the page
// body; a call with nothing to set is refused unsent (#80).
func TestPageTools(t *testing.T) {
	c, seen := fieldServer(t, 201, `{"data":{"id":"p1","position":0,"title":"About you","translations":{},"show_heading":true,"next_button_label":null,"back_button_label":null}}`)
	h := newToolCallHandler(c)
	ctx := context.Background()

	if _, err := h(ctx, "haij_add_page", map[string]any{"form_id": "form1", "title": "About you", "show_heading": false, "idempotency_key": "k"}); err != nil {
		t.Fatal(err)
	}
	r := seen()[0]
	if r.Method != "POST" || r.Path != "/api/v1/forms/form1/pages" || r.Key != "k" || r.Body["page"]["title"] != "About you" || r.Body["page"]["show_heading"] != false {
		t.Errorf("add = %+v", r)
	}
	if _, err := h(ctx, "haij_update_page", map[string]any{"form_id": "form1", "page_id": "p1", "position": 0.0}); err != nil {
		t.Fatal(err)
	}
	if r := seen()[1]; r.Method != "PATCH" || r.Path != "/api/v1/forms/form1/pages/p1" || r.Body["page"]["position"] != 0.0 {
		t.Errorf("update = %+v", r)
	}
	if _, err := h(ctx, "haij_remove_page", map[string]any{"form_id": "form1", "page_id": "p1"}); err != nil {
		t.Fatal(err)
	}
	if r := seen()[2]; r.Method != "DELETE" || r.Path != "/api/v1/forms/form1/pages/p1" {
		t.Errorf("remove = %+v", r)
	}

	n := len(seen())
	for _, args := range []map[string]any{
		{"form_id": "form1"},
		{"form_id": "form1", "page_id": "p1"},
		{"form_id": "form1", "page_id": "p1", "position": -1.0},
		{"form_id": "form1", "page_id": "p1", "title": "x", "locale": " "},
	} {
		name := "haij_update_page"
		if _, ok := args["page_id"]; !ok {
			name = "haij_add_page"
		}
		if _, err := h(ctx, name, args); err == nil {
			t.Errorf("%s %v: accepted", name, args)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused call reached the server: %+v", seen()[n:])
	}
}

// TestFieldToolsPage: form_page_id on the field tools, null taking a
// field off its section, and haij's warnings in the tool result.
func TestFieldToolsPage(t *testing.T) {
	c, seen := fieldServer(t, 200, `{"data":{"id":"f1","type":"email","label":"Email","required":false,"position":0,"form_page_id":null,"config":{}},`+
		`"warnings":[{"code":"field_not_on_a_page","message":"visitors will not see it"}]}`)
	h := newToolCallHandler(c)
	res, err := h(context.Background(), "haij_update_field", map[string]any{"form_id": "form1", "field_id": "f1", "form_page_id": nil})
	if err != nil {
		t.Fatal(err)
	}
	f := seen()[0].Body["field"]
	if v, sent := f["form_page_id"]; !sent || v != nil || len(f) != 1 {
		t.Errorf("body = %v", f)
	}
	text := res.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	if !strings.Contains(text, `"code": "field_not_on_a_page"`) {
		t.Errorf("result lacks the warning: %s", text)
	}
	if _, err := h(context.Background(), "haij_add_field", map[string]any{"form_id": "form1", "type": "email", "form_page_id": "p0"}); err != nil {
		t.Fatal(err)
	}
	if v := seen()[1].Body["field"]["form_page_id"]; v != "p0" {
		t.Errorf("add body = %v", seen()[1].Body)
	}
	if _, err := h(context.Background(), "haij_update_field", map[string]any{"form_id": "form1", "field_id": "f1", "form_page_id": ""}); err == nil {
		t.Errorf("blank form_page_id accepted")
	}
}
