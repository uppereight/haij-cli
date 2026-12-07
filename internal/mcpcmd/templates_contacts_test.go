package mcpcmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/mcpserve"
	"github.com/uppereight/haij-cli/internal/mcptools"
	"github.com/uppereight/haij-cli/internal/templatecheck"
)

// recorded is one request a handler sent.
type recorded struct {
	Method, Path, Query, Key string
	Body                     map[string]map[string]any
}

// handlerAgainst returns the live tools/call handler bound to a server
// that answers every request with status and body, and the requests it saw.
func handlerAgainst(t *testing.T, status int, body string) (mcpserve.ToolCallHandler, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var seen []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Key: r.Header.Get("Idempotency-Key")}
		_ = json.NewDecoder(r.Body).Decode(&rec.Body)
		mu.Lock()
		seen = append(seen, rec)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	h := newToolCallHandler(client.New(client.Config{BaseURL: srv.URL, Token: "t"}))
	return h, func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), seen...)
	}
}

func codeOf(err error) string {
	if ce, ok := err.(mcpserve.CodedError); ok {
		return ce.Code()
	}
	return ""
}

// TestEveryCatalogueToolHasAHandler: a tool listed by tools/list but
// missing from newToolCallHandler would answer tool_not_found when
// called.
func TestEveryCatalogueToolHasAHandler(t *testing.T) {
	h, _ := handlerAgainst(t, 200, `{"data":{}}`)
	for _, name := range mcptools.TOOL_NAMES {
		_, err := h(context.Background(), name, map[string]any{})
		if codeOf(err) == "tool_not_found" {
			t.Errorf("%s is catalogued but has no handler", name)
		}
	}
}

// TestToolSchemasAreWellFormed: every inputSchema is a JSON object
// schema whose required names are declared properties.
func TestToolSchemasAreWellFormed(t *testing.T) {
	for _, tool := range mcptools.All().Tools {
		var schema struct {
			Type       string                     `json:"type"`
			Required   []string                   `json:"required"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Errorf("%s: inputSchema is not JSON: %v", tool.Name, err)
			continue
		}
		if schema.Type != "object" {
			t.Errorf("%s: inputSchema type = %q", tool.Name, schema.Type)
		}
		for _, r := range schema.Required {
			if _, ok := schema.Properties[r]; !ok {
				t.Errorf("%s: requires %q, which is not a property", tool.Name, r)
			}
		}
	}
}

const tplDraft = `{"data":{"id":"tpl1","name":{"en":"Spring"},"subject":{},"status":"draft","locales":["en"],"sendable_by_api":false,"generation":{"status":"pending"}}}`

func TestCreateTemplateTool(t *testing.T) {
	h, seen := handlerAgainst(t, 202, tplDraft)
	args := map[string]any{"name": "Spring", "brief": "Announce spring", "category": "marketing"}
	res, err := h(context.Background(), "haij_create_template", args)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if _, err := h(context.Background(), "haij_create_template", args); err != nil {
		t.Fatalf("repeat err = %v", err)
	}
	reqs := seen()
	if reqs[0].Method != "POST" || reqs[0].Path != "/api/v1/email_templates" {
		t.Errorf("request = %s %s", reqs[0].Method, reqs[0].Path)
	}
	if b := reqs[0].Body["email_template"]; b["name"] != "Spring" || b["brief"] != "Announce spring" || b["category"] != "marketing" {
		t.Errorf("body = %v", reqs[0].Body)
	}
	// AI credits: a retried call must carry the same key.
	if reqs[0].Key == "" || reqs[0].Key != reqs[1].Key {
		t.Errorf("keys = %q, %q; want equal and non-empty", reqs[0].Key, reqs[1].Key)
	}
	sc := res.(map[string]any)["structuredContent"].(templatecheck.View)
	if sc.Generation == nil || sc.Generation.Status != "pending" || sc.Warnings == nil || len(sc.Warnings) != 0 {
		t.Errorf("structuredContent = %+v", sc)
	}

	_, err = h(context.Background(), "haij_create_template", map[string]any{"name": "x"})
	if codeOf(err) != "validation_failed" {
		t.Errorf("missing brief: err = %v", err)
	}
}

func TestTemplateReadTools(t *testing.T) {
	h, seen := handlerAgainst(t, 200, `{"data":{"locale":"sv","html":"<p>Hej</p>","text":"Hej"}}`)
	if _, err := h(context.Background(), "haij_preview_template", map[string]any{"template_id": "tpl1", "locale": "sv"}); err != nil {
		t.Fatal(err)
	}
	if req := seen()[0]; req.Path != "/api/v1/email_templates/tpl1/preview" || req.Query != "locale=sv" {
		t.Errorf("preview request = %s?%s", req.Path, req.Query)
	}

	h, seen = handlerAgainst(t, 200, `{"data":[],"has_more":false,"next_cursor":null}`)
	if _, err := h(context.Background(), "haij_list_templates", map[string]any{"status": "published", "limit": float64(5)}); err != nil {
		t.Fatal(err)
	}
	if req := seen()[0]; req.Path != "/api/v1/email_templates" || !strings.Contains(req.Query, "status=published") || !strings.Contains(req.Query, "limit=5") {
		t.Errorf("list request = %s?%s", req.Path, req.Query)
	}
}

const contactBody = `{"data":{"id":"c1","email":"ada@example.com","phone":null,"display_name":"Ada","preferred_locale":null,"traits":{},"identifiers":[],"last_engaged_at":null,"consent":{"email_marketing":"unknown"}}}`

func TestUpsertContactTool(t *testing.T) {
	for _, tc := range []struct {
		status  int
		created bool
	}{{201, true}, {200, false}} {
		h, seen := handlerAgainst(t, tc.status, contactBody)
		res, err := h(context.Background(), "haij_upsert_contact", map[string]any{"email": "ada@example.com", "traits": map[string]any{"plan": "pro"}})
		if err != nil {
			t.Fatal(err)
		}
		sc := res.(map[string]any)["structuredContent"].(map[string]any)
		if sc["created"] != tc.created {
			t.Errorf("status %d: created = %v, want %v", tc.status, sc["created"], tc.created)
		}
		if b := seen()[0].Body["contact"]; b["email"] != "ada@example.com" || b["traits"].(map[string]any)["plan"] != "pro" {
			t.Errorf("body = %v", seen()[0].Body)
		}
	}
	h, seen := handlerAgainst(t, 201, contactBody)
	if _, err := h(context.Background(), "haij_upsert_contact", map[string]any{"display_name": "Ada"}); codeOf(err) != "validation_failed" || len(seen()) != 0 {
		t.Errorf("no identifier: err=%v requests=%d", err, len(seen()))
	}
}

func TestUpdateContactAndWithdrawTools(t *testing.T) {
	h, seen := handlerAgainst(t, 200, contactBody)
	if _, err := h(context.Background(), "haij_update_contact", map[string]any{"contact_id": "c1", "phone": ""}); err != nil {
		t.Fatal(err)
	}
	req := seen()[0]
	if req.Method != "PATCH" || req.Path != "/api/v1/contacts/c1" {
		t.Errorf("request = %s %s", req.Method, req.Path)
	}
	if v, ok := req.Body["contact"]["phone"]; !ok || v != "" {
		t.Errorf("phone = %v (sent=%v); an empty string clears", v, ok)
	}
	if _, ok := req.Body["contact"]["display_name"]; ok {
		t.Errorf("display_name sent although not given: %v", req.Body)
	}

	h, seen = handlerAgainst(t, 204, ``)
	res, err := h(context.Background(), "haij_withdraw_consent", map[string]any{"contact_id": "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if req := seen()[0]; req.Method != "DELETE" || req.Path != "/api/v1/contacts/c1/consents/email_marketing" {
		t.Errorf("request = %s %s", req.Method, req.Path)
	}
	if sc := res.(map[string]any)["structuredContent"].(map[string]any); sc["state"] != "withdrawn" {
		t.Errorf("structuredContent = %v", sc)
	}
}

// TestContactsToolPassesScopeError: a key without the contacts scope
// gets the server's 403 code and message, not a generic failure.
func TestContactsToolPassesScopeError(t *testing.T) {
	h, _ := handlerAgainst(t, 403, `{"error":{"code":"forbidden","message":"This API key does not have contacts scope."}}`)
	_, err := h(context.Background(), "haij_list_contacts", map[string]any{"email": "a@b.c"})
	ce, ok := err.(mcpserve.CodedError)
	if !ok || ce.Code() != "forbidden" || ce.Status() != 403 || !strings.Contains(err.Error(), "contacts scope") {
		t.Errorf("err = %v", err)
	}
}

// TestNoConsentGrantTool pins the decision: an attested grant is made by
// a person with `haij contacts consent grant --acknowledge`, never by a
// tool an agent can call.
func TestNoConsentGrantTool(t *testing.T) {
	for _, name := range mcptools.TOOL_NAMES {
		if strings.Contains(name, "grant") {
			t.Errorf("%s: consent grants are not an MCP tool", name)
		}
	}
}

// tplWithPlaceholders is a generated template holding #33's placeholders:
// a "#" button and a rating with no form, next to a button that is fine.
const tplWithPlaceholders = `{"data":{"id":"tpl1","name":{"en":"Spring"},"subject":{"en":"Hi"},"status":"draft","locales":["en"],` +
	`"sendable_by_api":false,"generation":{"status":"completed"},"blocks":[` +
	`{"id":"b1","block_type":"button","content":{"en":{"label":"Shop","url":"#"}},"style":{}},` +
	`{"id":"b2","block_type":"rating","content":{"en":{"question":"How was it?","form_id":""}},"style":{}},` +
	`{"id":"b3","block_type":"button","content":{"en":{"label":"Read","url":"https://example.com"}},"style":{}}]}}`

// warningsOf reads a tool result's warnings the way a client does: from
// the JSON text block, which is what an MCP client sees.
func warningsOf(t *testing.T, res any) ([]map[string]any, bool) {
	t.Helper()
	text := res.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("result text is not JSON: %v\n%s", err, text)
	}
	if payload["id"] != "tpl1" {
		t.Errorf("result lost the template's own fields: %s", text)
	}
	raw, has := payload["warnings"]
	if !has {
		return nil, false
	}
	list, ok := raw.([]any)
	if !ok {
		t.Fatalf("warnings is not an array: %v", raw)
	}
	out := make([]map[string]any, len(list))
	for i, w := range list {
		out[i] = w.(map[string]any)
	}
	return out, true
}

func TestTemplateToolsWarnings(t *testing.T) {
	h, _ := handlerAgainst(t, 200, tplWithPlaceholders)
	res, err := h(context.Background(), "haij_get_template", map[string]any{"template_id": "tpl1"})
	if err != nil {
		t.Fatal(err)
	}
	got, has := warningsOf(t, res)
	if !has || len(got) != 2 ||
		got[0]["block_id"] != "b1" || got[0]["code"] != "placeholder_url" || got[0]["locale"] != "en" ||
		got[1]["block_id"] != "b2" || got[1]["code"] != "rating_without_form" {
		t.Errorf("get warnings = %v", got)
	}
	if _, ok := res.(map[string]any)["structuredContent"].(templatecheck.View); !ok {
		t.Errorf("structuredContent = %T, want templatecheck.View", res.(map[string]any)["structuredContent"])
	}

	// A clean template answers an empty array, never a missing key.
	h, _ = handlerAgainst(t, 200, `{"data":{"id":"tpl1","generation":{"status":"completed"},"blocks":[]}}`)
	res, err = h(context.Background(), "haij_get_template", map[string]any{"template_id": "tpl1"})
	if err != nil {
		t.Fatal(err)
	}
	if got, has := warningsOf(t, res); !has || len(got) != 0 {
		t.Errorf("clean get warnings = %v (present=%v)", got, has)
	}

	// A repeat create returns the first draft; finished, it is checked too.
	h, _ = handlerAgainst(t, 202, tplWithPlaceholders)
	res, err = h(context.Background(), "haij_create_template", map[string]any{"name": "Spring", "brief": "Announce spring"})
	if err != nil {
		t.Fatal(err)
	}
	if got, has := warningsOf(t, res); !has || len(got) != 2 {
		t.Errorf("finished create warnings = %v (present=%v)", got, has)
	}

	// A pending draft has no blocks to judge: warnings is the create's
	// own, an empty array when none was raised (haij#2578).
	h, _ = handlerAgainst(t, 202, tplDraft)
	res, err = h(context.Background(), "haij_create_template", map[string]any{"name": "Spring", "brief": "Announce spring"})
	if err != nil {
		t.Fatal(err)
	}
	if got, has := warningsOf(t, res); !has || len(got) != 0 {
		t.Errorf("pending create warnings = %v (present=%v)", got, has)
	}
}

// TestCreateTemplateToolFormAndRating pins haij#2578 in the MCP tool:
// form_id and rating reach the body and the key, and the 202's warnings
// come back as warnings with no block_id.
func TestCreateTemplateToolFormAndRating(t *testing.T) {
	body := strings.TrimSuffix(tplDraft, "}") +
		`,"warnings":[{"code":"form_without_rating_field","message":"The form has no Rating field."}]}`
	h, seen := handlerAgainst(t, 202, body)
	base := map[string]any{"name": "Spring", "brief": "Announce spring"}
	with := map[string]any{"name": "Spring", "brief": "Announce spring", "form_id": "f1", "rating": true}
	res, err := h(context.Background(), "haij_create_template", with)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h(context.Background(), "haij_create_template", base); err != nil {
		t.Fatal(err)
	}
	reqs := seen()
	if b := reqs[0].Body["email_template"]; b["form_id"] != "f1" || b["rating"] != true {
		t.Errorf("body = %v", reqs[0].Body)
	}
	if b := reqs[1].Body["email_template"]; b["form_id"] != nil || b["rating"] != nil {
		t.Errorf("a create without them sent form_id/rating: %v", reqs[1].Body)
	}
	if reqs[0].Key == reqs[1].Key {
		t.Error("form_id/rating did not change the Idempotency-Key")
	}
	got, has := warningsOf(t, res)
	if !has || len(got) != 1 || got[0]["code"] != "form_without_rating_field" {
		t.Fatalf("warnings = %v (present=%v)", got, has)
	}
	if _, named := got[0]["block_id"]; named {
		t.Errorf("a create warning names no block: %v", got[0])
	}
}

// TestContactFilterAndCountTools pins haij#2558 in the MCP tools: tag and
// consent reach haij_list_contacts, haij_count_contacts reads the count,
// and haij_preview_template passes contact_id.
func TestContactFilterAndCountTools(t *testing.T) {
	h, seen := handlerAgainst(t, 200, `{"data":[],"has_more":true,"next_cursor":"c9"}`)
	if _, err := h(context.Background(), "haij_list_contacts", map[string]any{"tag": "vip", "consent": "granted"}); err != nil {
		t.Fatal(err)
	}
	if req := seen()[0]; req.Path != "/api/v1/contacts" || !strings.Contains(req.Query, "tag=vip") || !strings.Contains(req.Query, "consent=granted") {
		t.Errorf("list request = %s?%s", req.Path, req.Query)
	}

	h, seen = handlerAgainst(t, 200, `{"data":{"count":7}}`)
	res, err := h(context.Background(), "haij_count_contacts", map[string]any{"tag": "vip"})
	if err != nil {
		t.Fatal(err)
	}
	if req := seen()[0]; req.Method != "GET" || req.Path != "/api/v1/contacts/count" || req.Query != "tag=vip" {
		t.Errorf("count request = %s %s?%s", req.Method, req.Path, req.Query)
	}
	b, _ := json.Marshal(res)
	if !strings.Contains(string(b), `"count":7`) {
		t.Errorf("count result = %s", b)
	}

	h, seen = handlerAgainst(t, 200, `{"data":{"locale":"en","html":"<p>Hi Ada</p>","text":"Hi Ada"}}`)
	if _, err := h(context.Background(), "haij_preview_template", map[string]any{"template_id": "tpl1", "contact_id": "c1"}); err != nil {
		t.Fatal(err)
	}
	if req := seen()[0]; req.Query != "contact_id=c1" {
		t.Errorf("preview query = %q", req.Query)
	}
}

// TestCreateTemplateToolUseCompanyLayout pins #62 in the MCP tool: absent
// sends nothing; a boolean is sent as given and changes the key.
func TestCreateTemplateToolUseCompanyLayout(t *testing.T) {
	h, seen := handlerAgainst(t, 202, tplDraft)
	for _, extra := range []map[string]any{{}, {"use_company_layout": false}, {"use_company_layout": true}} {
		args := map[string]any{"name": "Spring", "brief": "Announce spring"}
		for k, v := range extra {
			args[k] = v
		}
		if _, err := h(context.Background(), "haij_create_template", args); err != nil {
			t.Fatal(err)
		}
	}
	r := seen()
	if _, sent := r[0].Body["email_template"]["use_company_layout"]; sent {
		t.Errorf("absent sent use_company_layout: %v", r[0].Body)
	}
	if r[1].Body["email_template"]["use_company_layout"] != false || r[2].Body["email_template"]["use_company_layout"] != true {
		t.Errorf("bodies = %v / %v", r[1].Body, r[2].Body)
	}
	if r[0].Key == r[1].Key || r[1].Key == r[2].Key || r[0].Key == r[2].Key {
		t.Errorf("keys did not follow use_company_layout: %q %q %q", r[0].Key, r[1].Key, r[2].Key)
	}
}

// TestUpdateContactToolTraits pins #64: traits is sent as an object with
// its nulls; traits alone is enough, {} alone is not.
func TestUpdateContactToolTraits(t *testing.T) {
	h, seen := handlerAgainst(t, 200, `{"data":{"id":"c1","tags":["VIP"],"traits":{"plan":"team"}}}`)
	_, err := h(context.Background(), "haij_update_contact", map[string]any{"contact_id": "c1", "traits": map[string]any{"plan": "team", "trial": nil}})
	if err != nil {
		t.Fatal(err)
	}
	traits, _ := seen()[0].Body["contact"]["traits"].(map[string]any)
	if v, has := traits["trial"]; !has || v != nil || traits["plan"] != "team" {
		t.Errorf("body = %v", seen()[0].Body)
	}
	_, err = h(context.Background(), "haij_update_contact", map[string]any{"contact_id": "c1", "traits": map[string]any{}})
	if codeOf(err) != "validation_failed" || len(seen()) != 1 {
		t.Errorf("traits {}: err = %v, requests = %d", err, len(seen()))
	}
}
