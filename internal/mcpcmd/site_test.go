package mcpcmd

import (
	"context"
	"strings"
	"testing"
)

// TestSiteSetupTools: the four site setup tools (#24, haij#2762).
func TestSiteSetupTools(t *testing.T) {
	c, seen := fieldServer(t, 201, `{"data":{"domain":"shop.acme.com","allowed_domains":["shop.acme.com"]}}`)
	h := newToolCallHandler(c)
	ctx := context.Background()
	res, err := h(ctx, "haij_add_allowed_domain", map[string]any{"domain": "shop.acme.com"})
	if err != nil {
		t.Fatal(err)
	}
	if r := seen()[0]; r.Method != "POST" || r.Path != "/api/v1/allowed_domains" || r.Body["allowed_domain"]["domain"] != "shop.acme.com" {
		t.Errorf("add domain = %+v", r)
	}
	if text := res.(map[string]any)["content"].([]map[string]any)[0]["text"].(string); !strings.Contains(text, `"added": true`) {
		t.Errorf("result: %s", text)
	}
	for _, call := range []struct {
		tool         string
		args         map[string]any
		method, path string
	}{
		{"haij_remove_allowed_domain", map[string]any{"domain": "shop.acme.com"}, "DELETE", "/api/v1/allowed_domains/shop.acme.com"},
		{"haij_enable_consent", map[string]any{}, "POST", "/api/v1/consent/activation"},
		{"haij_add_ga4_tag", map[string]any{"measurement_id": "G-ABCD1234"}, "POST", "/api/v1/tracking_tags"},
	} {
		n := len(seen())
		if _, err := h(ctx, call.tool, call.args); err != nil {
			t.Fatalf("%s: %v", call.tool, err)
		}
		if r := seen()[n]; r.Method != call.method || r.Path != call.path {
			t.Errorf("%s = %+v", call.tool, r)
		}
	}
	if b := seen()[len(seen())-1].Body["tracking_tag"]; b["kind"] != "ga4" || b["measurement_id"] != "G-ABCD1234" {
		t.Errorf("tag body = %v", b)
	}
	n := len(seen())
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"haij_add_allowed_domain", map[string]any{"domain": " "}},
		{"haij_remove_allowed_domain", map[string]any{}},
		{"haij_add_ga4_tag", map[string]any{}},
	} {
		if _, err := h(ctx, call.tool, call.args); err == nil {
			t.Errorf("%s %v: accepted", call.tool, call.args)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused call reached the server")
	}
}
