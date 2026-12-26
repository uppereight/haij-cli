package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/catalog"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/mcptools"
	"github.com/uppereight/haij-cli/internal/profile"
	"github.com/uppereight/haij-cli/internal/skill"
)

// Tests for #124: consent_statement, the sentence beside a consent
// field's box, read and written per language by haij forms fields and the
// MCP field tools.

const (
	consentStatementText = "I agree to the terms."

	consentStatementConsent = `{"id":"f1","type":"consent","label":"Terms","placeholder":null,"hint":null,"required":true,"position":1,
		"consent_statement":"I agree to the terms.",
		"config":{"consent_kind":"data_processing","privacy_policy_url":"https://example.com/privacy"},
		"translations":{"en":{"label":"Terms","consent_statement":"I agree to the terms."},
			"sv":{"label":"Villkor","consent_statement":"Jag godkänner villkoren."}}}`

	consentStatementShortText = `{"id":"f2","type":"short_text","label":"Name","placeholder":null,"hint":null,"required":false,"position":2,
		"config":{},"translations":{"en":{"label":"Name"}}}`

	// consentStatementEscape holds an escape sequence in both places the
	// sentence is printed.
	consentStatementEscape = `{"id":"f1","type":"consent","label":"Terms","placeholder":null,"hint":null,"required":true,"position":1,
		"consent_statement":"I agree\u001b[2J.","config":{},
		"translations":{"en":{"label":"Terms","consent_statement":"I agree\u001b[2J."}}}`
)

// consentStatementRequest is one request the fake haij got.
type consentStatementRequest struct {
	method, path string
	body         map[string]any
}

// consentStatementFake is a fake haij with the form form1. It answers a
// field write with answer, by default the consent field.
type consentStatementFake struct {
	answer string

	mu       sync.Mutex
	requests []consentStatementRequest
}

func (f *consentStatementFake) sent() []consentStatementRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]consentStatementRequest(nil), f.requests...)
}

// start saves an isolated profile, serves the fake and returns a client
// factory for it.
func (f *consentStatementFake) start(t *testing.T) cmdutil.ClientFactory {
	t.Helper()
	if f.answer == "" {
		f.answer = consentStatementConsent
	}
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
		req := consentStatementRequest{method: r.Method, path: r.URL.Path}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &req.body); err != nil {
				t.Errorf("%s %s: body is not JSON: %v", r.Method, r.URL.Path, err)
			}
		}
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/forms/form1/fields":
			_, _ = io.WriteString(w, `{"data":[`+consentStatementConsent+`,`+consentStatementShortText+`]}`)
		case "POST /api/v1/forms/form1/fields":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"data":`+f.answer+`}`)
		case "PATCH /api/v1/forms/form1/fields/f1", "PATCH /api/v1/forms/form1/fields/f2":
			_, _ = io.WriteString(w, `{"data":`+f.answer+`}`)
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

// consentStatementWrite is one of the two field writes, as a command and
// as a tool call that both name the field and nothing to set.
type consentStatementWrite struct {
	name, method string
	cli          []string
	tool         string
	arguments    map[string]any
}

func consentStatementWrites() []consentStatementWrite {
	return []consentStatementWrite{
		{"add", "POST", []string{"fields", "add", "--form-id", "form1", "--type", "consent"},
			"haij_add_field", map[string]any{"form_id": "form1", "type": "consent"}},
		{"update", "PATCH", []string{"fields", "update", "f1", "--form-id", "form1"},
			"haij_update_field", map[string]any{"form_id": "form1", "field_id": "f1"}},
	}
}

// with returns the tool arguments with more laid over them.
func (w consentStatementWrite) with(more map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range w.arguments {
		out[k] = v
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

// consentStatementCLI runs haij forms with args, wants exit 0 and returns
// stdout.
func consentStatementCLI(t *testing.T, factory cmdutil.ClientFactory, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if exit := formscmd.RunWith(args, "", false, &stdout, &stderr, formscmd.ClientFactory(factory)); exit != 0 {
		t.Fatalf("haij forms %q: exit=%d stdout=%s stderr=%s", args, exit, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// consentStatementResult is the part of a tools/call result these tests
// read.
type consentStatementResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	Meta              struct {
		Haij struct {
			Code string `json:"code"`
		} `json:"haij"`
	} `json:"_meta"`
}

func consentStatementCall(t *testing.T, factory cmdutil.ClientFactory, tool string, arguments map[string]any) consentStatementResult {
	t.Helper()
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": arguments}})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if exit := mcpcmd.RunServeWith(nil, "", false, strings.NewReader(string(req)+"\n"), &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
	}
	var answer struct {
		Result *consentStatementResult `json:"result"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil || answer.Result == nil {
		t.Fatalf("%s: no tool result (%v): %s", tool, err, stdout.String())
	}
	return *answer.Result
}

// consentStatementOK is a call that must succeed.
func consentStatementOK(t *testing.T, factory cmdutil.ClientFactory, tool string, arguments map[string]any) consentStatementResult {
	t.Helper()
	res := consentStatementCall(t, factory, tool, arguments)
	if res.IsError {
		t.Fatalf("%s %v failed: %+v", tool, arguments, res)
	}
	return res
}

// consentStatementRefused wants validation_failed and returns the text.
func consentStatementRefused(t *testing.T, res consentStatementResult) string {
	t.Helper()
	if !res.IsError || res.Meta.Haij.Code != "validation_failed" || len(res.Content) == 0 {
		t.Fatalf("answer = %+v, want the error validation_failed", res)
	}
	return res.Content[0].Text
}

// consentStatementField wants exactly one write, with method, and returns
// the field it sent. Reads do not count.
func consentStatementField(t *testing.T, f *consentStatementFake, method string) map[string]any {
	t.Helper()
	var writes []consentStatementRequest
	for _, r := range f.sent() {
		if r.method != "GET" {
			writes = append(writes, r)
		}
	}
	if len(writes) != 1 || writes[0].method != method {
		t.Fatalf("writes = %+v, want one %s", writes, method)
	}
	field, ok := writes[0].body["field"].(map[string]any)
	if !ok {
		t.Fatalf("body = %v, want a field object", writes[0].body)
	}
	return field
}

// consentStatementCheckSent wants the sentence and locale sv in the field
// sent, and no config.
func consentStatementCheckSent(t *testing.T, field map[string]any, sentence string) {
	t.Helper()
	if got, ok := field["consent_statement"]; !ok || got != sentence {
		t.Errorf("consent_statement = %v (sent: %t), want %q", got, ok, sentence)
	}
	if field["locale"] != "sv" {
		t.Errorf("locale = %v, want sv", field["locale"])
	}
	if cfg, ok := field["config"]; ok {
		t.Errorf("config = %v, want none", cfg)
	}
}

// consentStatementData is the data of a --json answer.
func consentStatementData(t *testing.T, stdout string) any {
	t.Helper()
	var env struct {
		Data any `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("decode: %v\n%s", err, stdout)
	}
	return env.Data
}

// consentStatementCheckAnswer wants the sentence in an answered consent
// field, and no such key, not even null, in any other field.
func consentStatementCheckAnswer(t *testing.T, raw any) {
	t.Helper()
	field, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("answer = %v, want a field", raw)
	}
	got, has := field["consent_statement"]
	if field["type"] == "consent" {
		if got != consentStatementText {
			t.Errorf("consent_statement = %v (present: %t), want %q", got, has, consentStatementText)
		}
	} else if has {
		t.Errorf("a %v field has consent_statement %v, want no such key", field["type"], got)
	}
}

// consentStatementCheckList does the same for a list of the two fields.
func consentStatementCheckList(t *testing.T, raw any) {
	t.Helper()
	items, _ := raw.([]any)
	if len(items) != 2 {
		t.Fatalf("data = %v, want two fields", raw)
	}
	for _, item := range items {
		consentStatementCheckAnswer(t, item)
	}
}

func TestConsentStatementFlag(t *testing.T) {
	const flag = "--consent-statement"
	for _, w := range consentStatementWrites() {
		for _, sentence := range []string{"Jag godkänner.", ""} {
			for name, given := range map[string][]string{
				"two words": {flag, sentence},
				"one word":  {flag + "=" + sentence},
			} {
				t.Run(w.name+"/"+name+"/"+sentence, func(t *testing.T) {
					fake := &consentStatementFake{}
					args := append(append(w.cli, given...), "--locale", "sv")
					consentStatementCLI(t, fake.start(t), args...)
					consentStatementCheckSent(t, consentStatementField(t, fake, w.method), sentence)
				})
			}
		}
	}
}

func TestConsentStatementFlagAlone(t *testing.T) {
	fake := &consentStatementFake{}
	consentStatementCLI(t, fake.start(t), "fields", "update", "f1", "--form-id", "form1", "--consent-statement", "Yes.")
	if field, want := consentStatementField(t, fake, "PATCH"), (map[string]any{"consent_statement": "Yes."}); !reflect.DeepEqual(field, want) {
		t.Errorf("field = %v, want %v", field, want)
	}
}

func TestConsentStatementArgument(t *testing.T) {
	for _, w := range consentStatementWrites() {
		for _, sentence := range []string{"Jag godkänner.", ""} {
			t.Run(w.name+"/"+sentence, func(t *testing.T) {
				fake := &consentStatementFake{}
				consentStatementOK(t, fake.start(t), w.tool, w.with(map[string]any{"consent_statement": sentence, "locale": "sv"}))
				consentStatementCheckSent(t, consentStatementField(t, fake, w.method), sentence)
			})
		}
	}
}

func TestConsentStatementArgumentAlone(t *testing.T) {
	fake := &consentStatementFake{}
	consentStatementOK(t, fake.start(t), "haij_update_field",
		map[string]any{"form_id": "form1", "field_id": "f1", "consent_statement": "Yes."})
	if field, want := consentStatementField(t, fake, "PATCH"), (map[string]any{"consent_statement": "Yes."}); !reflect.DeepEqual(field, want) {
		t.Errorf("field = %v, want %v", field, want)
	}
}

func TestConsentStatementNotGiven(t *testing.T) {
	check := func(t *testing.T, fake *consentStatementFake, method string) {
		t.Helper()
		field := consentStatementField(t, fake, method)
		if got, ok := field["consent_statement"]; ok {
			t.Errorf("consent_statement = %v was sent, want no such key", got)
		}
		if field["label"] != "Terms" {
			t.Errorf("label = %v, want Terms", field["label"])
		}
	}
	for _, w := range consentStatementWrites() {
		t.Run("cli/"+w.name, func(t *testing.T) {
			fake := &consentStatementFake{}
			consentStatementCLI(t, fake.start(t), append(w.cli, "--label", "Terms")...)
			check(t, fake, w.method)
		})
		t.Run("mcp/"+w.name, func(t *testing.T) {
			fake := &consentStatementFake{}
			consentStatementOK(t, fake.start(t), w.tool, w.with(map[string]any{"label": "Terms"}))
			check(t, fake, w.method)
		})
	}
}

func TestConsentStatementAnswer(t *testing.T) {
	for typ, answer := range map[string]string{"consent": consentStatementConsent, "short_text": consentStatementShortText} {
		for _, w := range consentStatementWrites() {
			t.Run("cli/"+w.name+"/"+typ, func(t *testing.T) {
				factory := (&consentStatementFake{answer: answer}).start(t)
				stdout := consentStatementCLI(t, factory, append(w.cli, "--label", "Terms", "--json")...)
				consentStatementCheckAnswer(t, consentStatementData(t, stdout))
			})
			t.Run("mcp/"+w.name+"/"+typ, func(t *testing.T) {
				factory := (&consentStatementFake{answer: answer}).start(t)
				res := consentStatementOK(t, factory, w.tool, w.with(map[string]any{"label": "Terms"}))
				consentStatementCheckAnswer(t, res.StructuredContent)
			})
		}
	}
	t.Run("cli/list", func(t *testing.T) {
		stdout := consentStatementCLI(t, (&consentStatementFake{}).start(t), "fields", "list", "--form-id", "form1", "--json")
		consentStatementCheckList(t, consentStatementData(t, stdout))
	})
	t.Run("mcp/list", func(t *testing.T) {
		res := consentStatementOK(t, (&consentStatementFake{}).start(t), "haij_list_fields", map[string]any{"form_id": "form1"})
		consentStatementCheckList(t, res.StructuredContent["data"])
	})
}

func TestConsentStatementAnswerText(t *testing.T) {
	for _, w := range consentStatementWrites() {
		run := func(t *testing.T, answer string) string {
			t.Helper()
			return consentStatementCLI(t, (&consentStatementFake{answer: answer}).start(t), append(w.cli, "--label", "Terms")...)
		}
		t.Run(w.name+"/consent", func(t *testing.T) {
			stdout := run(t, consentStatementConsent)
			head, texts, ok := strings.Cut(stdout, "\ntexts:\n")
			if !ok {
				t.Fatalf("stdout has no texts: block:\n%s", stdout)
			}
			if !strings.Contains(head+"\n", "\nstatement:   "+consentStatementText+"\n") {
				t.Errorf("stdout lacks the statement: line:\n%s", stdout)
			}
			for _, want := range []string{"consent_statement: " + consentStatementText + "\n", "consent_statement: Jag godkänner villkoren.\n"} {
				if !strings.Contains(texts, want) {
					t.Errorf("texts: lacks %q:\n%s", want, stdout)
				}
			}
		})
		t.Run(w.name+"/short_text", func(t *testing.T) {
			if stdout := run(t, consentStatementShortText); strings.Contains(stdout, "statement:") {
				t.Errorf("a short_text field shows a statement:\n%s", stdout)
			}
		})
		t.Run(w.name+"/escape", func(t *testing.T) {
			stdout := run(t, consentStatementEscape)
			if strings.Contains(stdout, "\x1b") {
				t.Errorf("stdout holds an ESC byte: %q", stdout)
			}
			for _, want := range []string{"\nstatement:   I agree?[2J.\n", "consent_statement: I agree?[2J.\n"} {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout lacks %q: %q", want, stdout)
				}
			}
		})
	}
}

// TestConsentStatementConfigNull: the merge would drop the null and haij
// would keep the sentence, so the call is refused before any request.
func TestConsentStatementConfigNull(t *testing.T) {
	for name, config := range map[string]map[string]any{
		"alone":              {"consent_statement": nil},
		"beside another key": {"consent_statement": nil, "privacy_policy_url": "https://example.com/new"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &consentStatementFake{}
			text := consentStatementRefused(t, consentStatementCall(t, fake.start(t), "haij_update_field",
				map[string]any{"form_id": "form1", "field_id": "f1", "config": config}))
			for _, want := range []string{`consent_statement: ""`, "locale"} {
				if !strings.Contains(text, want) {
					t.Errorf("the message lacks %q: %s", want, text)
				}
			}
			if sent := fake.sent(); len(sent) != 0 {
				t.Errorf("the refused call sent %+v", sent)
			}
		})
	}
}

// TestConsentStatementConfigString: a sentence given in config goes as it
// was given, there and nowhere else.
func TestConsentStatementConfigString(t *testing.T) {
	check := func(t *testing.T, fake *consentStatementFake, config map[string]any) {
		t.Helper()
		if field, want := consentStatementField(t, fake, "PATCH"), (map[string]any{"config": config}); !reflect.DeepEqual(field, want) {
			t.Errorf("field = %v, want %v", field, want)
		}
	}
	t.Run("mcp", func(t *testing.T) {
		fake := &consentStatementFake{}
		consentStatementOK(t, fake.start(t), "haij_update_field",
			map[string]any{"form_id": "form1", "field_id": "f1", "config": map[string]any{"consent_statement": "Yes."}})
		check(t, fake, map[string]any{
			"consent_kind": "data_processing", "privacy_policy_url": "https://example.com/privacy", "consent_statement": "Yes.",
		})
	})
	t.Run("cli", func(t *testing.T) {
		fake := &consentStatementFake{}
		consentStatementCLI(t, fake.start(t), "fields", "update", "f1", "--form-id", "form1", "--config", `{"consent_statement":"Yes."}`)
		check(t, fake, map[string]any{"consent_statement": "Yes."})
	})
}

func TestConsentStatementNothingToUpdate(t *testing.T) {
	fake := &consentStatementFake{}
	text := consentStatementRefused(t, consentStatementCall(t, fake.start(t), "haij_update_field",
		map[string]any{"form_id": "form1", "field_id": "f1"}))
	if !strings.Contains(text, "consent_statement") {
		t.Errorf("the message does not name consent_statement: %s", text)
	}
	if sent := fake.sent(); len(sent) != 0 {
		t.Errorf("the refused call sent %+v", sent)
	}
}

func TestConsentStatementHelp(t *testing.T) {
	help := consentStatementCLI(t, (&consentStatementFake{}).start(t), "fields", "--help")
	if !strings.Contains(help, "--consent-statement") {
		t.Error("forms fields --help lacks --consent-statement")
	}
	_, after, ok := strings.Cut(help, "Common config keys:")
	if !ok {
		t.Fatal("forms fields --help has no Common config keys paragraph")
	}
	keys, _, _ := strings.Cut(after, "\n\n")
	if strings.Contains(keys, "consent_statement") {
		t.Errorf("consent_statement still stands among the config keys:%s", keys)
	}
	if !strings.Contains(keys, "privacy_policy_url") {
		t.Errorf("privacy_policy_url is gone from the config keys:%s", keys)
	}
}

func TestConsentStatementCatalogue(t *testing.T) {
	for _, name := range []string{"haij forms fields add", "haij forms fields update"} {
		row, ok := catalog.Find(name)
		if !ok {
			t.Errorf("no catalogue row %s", name)
			continue
		}
		typ := ""
		for _, f := range row.Flags {
			if f.Name == "--consent-statement" {
				typ = f.Type
			}
		}
		if typ != "string" {
			t.Errorf("%s: --consent-statement has the type %q, want string", name, typ)
		}
	}
}

func TestConsentStatementTools(t *testing.T) {
	tools := map[string]mcptools.Tool{}
	for _, tool := range mcptools.All().Tools {
		tools[tool.Name] = tool
	}
	for _, name := range []string{"haij_add_field", "haij_update_field"} {
		var schema struct {
			Properties map[string]struct {
				Type any `json:"type"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(tools[name].InputSchema, &schema); err != nil {
			t.Errorf("%s: input schema: %v", name, err)
			continue
		}
		if got := schema.Properties["consent_statement"].Type; got != "string" {
			t.Errorf("%s: consent_statement has the type %v, want string", name, got)
		}
	}
	if !strings.Contains(tools["haij_list_fields"].Description, "consent_statement") {
		t.Error("the description of haij_list_fields does not name consent_statement")
	}
}

// TestConsentStatementMergeTexts: the merge rule names its one exception,
// and which consent_kind makes a field required.
func TestConsentStatementMergeTexts(t *testing.T) {
	var description string
	for _, tool := range mcptools.All().Tools {
		if tool.Name == "haij_update_field" {
			description = tool.Description
		}
	}
	_, merge, ok := strings.Cut(description, "a key set to null is removed")
	if !ok {
		t.Fatalf("haij_update_field does not give the merge rule: %s", description)
	}
	for _, want := range []string{"null is refused", `consent_statement as "" with locale`} {
		if !strings.Contains(merge, want) {
			t.Errorf("haij_update_field's merge rule lacks %q: %s", want, merge)
		}
	}
	manual := strings.Join(strings.Fields(skill.Markdown), " ")
	for _, want := range []string{
		"without `consent_kind` the field keeps its kind, while `consent_kind: null` or `\"data_processing\"` turns an Email marketing field into a required one",
		"send `consent_statement: \"\"` with `locale`",
		"(a key set to null is removed, except `consent_statement`",
	} {
		if !strings.Contains(manual, want) {
			t.Errorf("SKILL.md lacks %q", want)
		}
	}
}

func TestConsentStatementSkill(t *testing.T) {
	if !strings.Contains(skill.Markdown, "--consent-statement") {
		t.Error("SKILL.md lacks --consent-statement")
	}
}
