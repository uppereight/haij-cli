package mcpcmd

import (
	"context"
	"strings"
	"testing"
)

// TestTemplateBlockInsideAnother: haij_add_template_block and
// haij_update_template_block take parent_block_id and column_index
// (haij#2773); null moves a block out; zone may be left out with a parent.
func TestTemplateBlockInsideAnother(t *testing.T) {
	h, seen := handlerAgainst(t, 201, `{"data":{"id":"b1","zone":"body","block_type":"text","position":0,"parent_block_id":"c1","column_index":1}}`)
	ctx := context.Background()
	if _, err := h(ctx, "haij_add_template_block", map[string]any{"template_id": "t1", "block_type": "text", "parent_block_id": "c1", "column_index": 1.0}); err != nil {
		t.Fatal(err)
	}
	b := seen()[0].Body["block"]
	if b["parent_block_id"] != "c1" || b["column_index"] != 1.0 {
		t.Errorf("add body = %v", b)
	}
	if _, sent := b["zone"]; sent {
		t.Errorf("zone sent: %v", b)
	}
	if _, err := h(ctx, "haij_update_template_block", map[string]any{"template_id": "t1", "block_id": "b1", "parent_block_id": nil}); err != nil {
		t.Fatal(err)
	}
	if b := seen()[1].Body["block"]; len(b) != 1 || b["parent_block_id"] != nil {
		t.Errorf("move out body = %v", b)
	} else if _, sent := b["parent_block_id"]; !sent {
		t.Errorf("null not sent: %v", b)
	}
	n := len(seen())
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"haij_add_template_block", map[string]any{"template_id": "t1", "block_type": "text"}},
		{"haij_update_template_block", map[string]any{"template_id": "t1", "block_id": "b1", "parent_block_id": ""}},
		{"haij_update_template_block", map[string]any{"template_id": "t1", "block_id": "b1", "column_index": -1.0}},
	} {
		if _, err := h(ctx, c.tool, c.args); err == nil {
			t.Errorf("%s %v: accepted", c.tool, c.args)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused call reached haij")
	}
}

// TestEmailLayoutTools: the five layout write tools (haij#2774) reach
// the layout's routes.
func TestEmailLayoutTools(t *testing.T) {
	h, seen := handlerAgainst(t, 201, `{"data":{"id":"l1","design":{},"blocks":[]}}`)
	ctx := context.Background()
	res, err := h(ctx, "haij_create_email_layout", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.(map[string]any)["content"].([]map[string]any)[0]["text"].(string); !strings.Contains(text, `"made": true`) {
		t.Errorf("create result: %s", text)
	}
	for _, c := range []struct {
		tool         string
		args         map[string]any
		method, path string
	}{
		{"haij_update_email_layout", map[string]any{"design": map[string]any{"accent_color": "#000000"}}, "PATCH", "/api/v1/email_layout"},
		{"haij_add_email_layout_block", map[string]any{"zone": "footer", "block_type": "text", "body_html": "<p>x</p>"}, "POST", "/api/v1/email_layout/blocks"},
		{"haij_update_email_layout_block", map[string]any{"block_id": "f1", "position": 0.0}, "PATCH", "/api/v1/email_layout/blocks/f1"},
		{"haij_remove_email_layout_block", map[string]any{"block_id": "f1"}, "DELETE", "/api/v1/email_layout/blocks/f1"},
	} {
		n := len(seen())
		if _, err := h(ctx, c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if r := seen()[n]; r.Method != c.method || r.Path != c.path {
			t.Errorf("%s = %s %s", c.tool, r.Method, r.Path)
		}
	}
	if r := seen()[0]; r.Method != "POST" || r.Path != "/api/v1/email_layout" {
		t.Errorf("create = %+v", r)
	}
	if d, _ := seen()[1].Body["email_layout"]["design"].(map[string]any); d["accent_color"] != "#000000" {
		t.Errorf("update body = %v", seen()[1].Body)
	}
	n := len(seen())
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"haij_update_email_layout", map[string]any{}},
		{"haij_add_email_layout_block", map[string]any{"block_type": "text"}},
		{"haij_update_email_layout_block", map[string]any{"block_id": "f1"}},
		{"haij_remove_email_layout_block", map[string]any{}},
	} {
		if _, err := h(ctx, c.tool, c.args); err == nil {
			t.Errorf("%s %v: accepted", c.tool, c.args)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused call reached haij")
	}
}
