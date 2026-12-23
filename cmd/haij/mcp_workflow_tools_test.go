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

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
	"github.com/uppereight/haij-cli/internal/workflowscmd"
)

// Tests for #111: haij_list_workflows, haij_get_workflow and
// haij_create_workflow, and edit_url, a workflow's page in haij, in
// every workflow answer of the CLI and the MCP server.

const mcpWorkflowEditURL = "https://app.haij.eu/c/acme/workflows/w1/edit"

// mcpWorkflowRequest is one request the fake haij got.
type mcpWorkflowRequest struct {
	method, path, query, key string
	body                     map[string]any
}

// mcpWorkflowFake is a fake haij with one workflow, w1.
type mcpWorkflowFake struct {
	editURL  string // the workflow's edit_url
	replayed bool   // a create answers 200 with Idempotent-Replayed: true

	mu       sync.Mutex
	requests []mcpWorkflowRequest
}

// sent returns the requests so far.
func (f *mcpWorkflowFake) sent() []mcpWorkflowRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mcpWorkflowRequest(nil), f.requests...)
}

// start saves an isolated profile, serves the fake and returns a client
// factory for it.
func (f *mcpWorkflowFake) start(t *testing.T) cmdutil.ClientFactory {
	t.Helper()
	if f.editURL == "" {
		f.editURL = mcpWorkflowEditURL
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
	workflow, err := json.Marshal(map[string]any{
		"id": "w1", "name": "Lead follow-up", "status": "draft", "trigger_type": "form_submission",
		"form_id": nil, "published_at": nil, "edit_url": f.editURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	one := `{"data":` + string(workflow) + `}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := mcpWorkflowRequest{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, key: r.Header.Get("Idempotency-Key")}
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
		case "GET /api/v1/workflows":
			_, _ = io.WriteString(w, `{"data":[`+string(workflow)+`,`+string(workflow)+`],"has_more":true,"next_cursor":"c2"}`)
		case "GET /api/v1/workflows/w1", "PATCH /api/v1/workflows/w1", "DELETE /api/v1/workflows/w1/publication":
			_, _ = io.WriteString(w, one)
		case "POST /api/v1/workflows":
			if f.replayed {
				w.Header().Set("Idempotent-Replayed", "true")
			} else {
				w.WriteHeader(http.StatusCreated)
			}
			_, _ = io.WriteString(w, one)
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

// mcpWorkflowRPC sends one JSON-RPC request to `haij mcp serve <args>`
// and decodes its result into out.
func mcpWorkflowRPC(t *testing.T, factory cmdutil.ClientFactory, args []string, method string, params, out any) {
	t.Helper()
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if exit := mcpcmd.RunServeWith(args, "", false, strings.NewReader(string(req)+"\n"), &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
		t.Fatalf("not a JSON-RPC answer: %v\n%s", err, stdout.String())
	}
	if answer.Error != nil {
		t.Fatalf("%s %v answered an error: %s", method, params, answer.Error)
	}
	if err := json.Unmarshal(answer.Result, out); err != nil {
		t.Fatalf("decode the result: %v\n%s", err, answer.Result)
	}
}

// mcpWorkflowResult is the part of a tools/call result these tests read.
type mcpWorkflowResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	Meta              map[string]any `json:"_meta"`
}

// code is the error code of a refused call.
func (r mcpWorkflowResult) code() any {
	haij, _ := r.Meta["haij"].(map[string]any)
	return haij["code"]
}

func mcpWorkflowCall(t *testing.T, factory cmdutil.ClientFactory, tool string, arguments map[string]any) mcpWorkflowResult {
	t.Helper()
	var res mcpWorkflowResult
	mcpWorkflowRPC(t, factory, nil, "tools/call", map[string]any{"name": tool, "arguments": arguments}, &res)
	return res
}

// mcpWorkflowOnly wants exactly one request and returns it.
func mcpWorkflowOnly(t *testing.T, f *mcpWorkflowFake) mcpWorkflowRequest {
	t.Helper()
	sent := f.sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d requests, want 1: %+v", len(sent), sent)
	}
	return sent[0]
}

func TestMCPWorkflowToolsListed(t *testing.T) {
	factory := (&mcpWorkflowFake{}).start(t)
	list := func(args ...string) map[string]bool {
		var res struct {
			Tools []struct {
				Name        string `json:"name"`
				Annotations struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
		}
		mcpWorkflowRPC(t, factory, args, "tools/list", map[string]any{}, &res)
		hints := map[string]bool{}
		for _, tool := range res.Tools {
			hints[tool.Name] = tool.Annotations.ReadOnlyHint
		}
		return hints
	}
	all, readOnly := list(), list("--read-only")
	for name, reads := range map[string]bool{
		"haij_list_workflows":  true,
		"haij_get_workflow":    true,
		"haij_create_workflow": false,
	} {
		if hint, ok := all[name]; !ok || hint != reads {
			t.Errorf("%s: listed %t with readOnlyHint %t, want listed with %t", name, ok, hint, reads)
		}
		if _, ok := readOnly[name]; ok != reads {
			t.Errorf("%s: listed with --read-only: %t, want %t", name, ok, reads)
		}
	}
}

func TestMCPWorkflowList(t *testing.T) {
	fake := &mcpWorkflowFake{}
	res := mcpWorkflowCall(t, fake.start(t), "haij_list_workflows", map[string]any{"limit": 2, "cursor": "c1"})
	if res.IsError {
		t.Fatalf("haij_list_workflows failed: %+v", res)
	}
	if r := mcpWorkflowOnly(t, fake); r.method != "GET" || r.path != "/api/v1/workflows" || r.query != "cursor=c1&limit=2" {
		t.Errorf("sent %s %s?%s, want GET /api/v1/workflows?cursor=c1&limit=2", r.method, r.path, r.query)
	}
	items, _ := res.StructuredContent["data"].([]any)
	if len(items) != 2 {
		t.Fatalf("data = %v, want two workflows", res.StructuredContent["data"])
	}
	for i, raw := range items {
		if item, _ := raw.(map[string]any); item["edit_url"] != mcpWorkflowEditURL {
			t.Errorf("workflow %d: edit_url = %v, want %s", i, item["edit_url"], mcpWorkflowEditURL)
		}
	}
	if res.StructuredContent["has_more"] != true || res.StructuredContent["next_cursor"] != "c2" {
		t.Errorf("has_more = %v, next_cursor = %v, want true and c2",
			res.StructuredContent["has_more"], res.StructuredContent["next_cursor"])
	}
}

func TestMCPWorkflowGet(t *testing.T) {
	fake := &mcpWorkflowFake{}
	res := mcpWorkflowCall(t, fake.start(t), "haij_get_workflow", map[string]any{"workflow_id": "w1"})
	if res.IsError {
		t.Fatalf("haij_get_workflow failed: %+v", res)
	}
	if r := mcpWorkflowOnly(t, fake); r.method != "GET" || r.path != "/api/v1/workflows/w1" {
		t.Errorf("sent %s %s, want GET /api/v1/workflows/w1", r.method, r.path)
	}
	if res.StructuredContent["id"] != "w1" || res.StructuredContent["edit_url"] != mcpWorkflowEditURL {
		t.Errorf("answer = %v, want w1 with its edit_url", res.StructuredContent)
	}
}

func TestMCPWorkflowCreate(t *testing.T) {
	fake := &mcpWorkflowFake{}
	factory := fake.start(t)
	plain := map[string]any{"name": "Lead follow-up", "trigger_type": "form_submission"}
	withForm := map[string]any{"name": "Lead follow-up", "trigger_type": "form_submission", "form_id": "f1"}
	calls := []struct {
		arguments, body map[string]any
	}{
		{plain, plain},
		{plain, plain},
		{withForm, withForm},
		{map[string]any{"name": "Lead follow-up", "trigger_type": "form_submission", "idempotency_key": "my-key"}, plain},
	}
	for i, call := range calls {
		res := mcpWorkflowCall(t, factory, "haij_create_workflow", call.arguments)
		if res.IsError {
			t.Fatalf("call %d failed: %+v", i, res)
		}
		if res.StructuredContent["edit_url"] != mcpWorkflowEditURL {
			t.Errorf("call %d: edit_url = %v, want %s", i, res.StructuredContent["edit_url"], mcpWorkflowEditURL)
		}
		if _, ok := res.Meta["haij/replayed"]; ok {
			t.Errorf("call %d: a fresh create is marked as a replay", i)
		}
	}
	sent := fake.sent()
	if len(sent) != len(calls) {
		t.Fatalf("sent %d requests, want %d", len(sent), len(calls))
	}
	for i, r := range sent {
		if r.method != "POST" || r.path != "/api/v1/workflows" {
			t.Errorf("call %d sent %s %s, want POST /api/v1/workflows", i, r.method, r.path)
		}
		if want := map[string]any{"workflow": calls[i].body}; !reflect.DeepEqual(r.body, want) {
			t.Errorf("call %d: body = %v, want %v", i, r.body, want)
		}
	}
	if !strings.HasPrefix(sent[0].key, "haij-cli-") {
		t.Errorf("derived key = %q, want it to start with haij-cli-", sent[0].key)
	}
	if sent[1].key != sent[0].key {
		t.Errorf("the same arguments gave the keys %q and %q", sent[0].key, sent[1].key)
	}
	if sent[2].key == sent[0].key {
		t.Errorf("other arguments gave the same key %q", sent[2].key)
	}
	if sent[3].key != "my-key" {
		t.Errorf("key = %q, want the given my-key", sent[3].key)
	}
}

func TestMCPWorkflowCreateReplayed(t *testing.T) {
	fake := &mcpWorkflowFake{replayed: true}
	res := mcpWorkflowCall(t, fake.start(t), "haij_create_workflow",
		map[string]any{"name": "Lead follow-up", "trigger_type": "form_submission"})
	if res.IsError || res.Meta["haij/replayed"] != true {
		t.Errorf("isError = %t, _meta = %v, want haij/replayed true", res.IsError, res.Meta)
	}
}

func TestMCPWorkflowRefusedBeforeAnyRequest(t *testing.T) {
	fake := &mcpWorkflowFake{}
	factory := fake.start(t)
	for _, tc := range []struct {
		name, tool string
		arguments  map[string]any
	}{
		{"get without workflow_id", "haij_get_workflow", map[string]any{}},
		{"create without name", "haij_create_workflow", map[string]any{"trigger_type": "schedule"}},
		{"create with a blank name", "haij_create_workflow", map[string]any{"name": " ", "trigger_type": "schedule"}},
		{"create without trigger_type", "haij_create_workflow", map[string]any{"name": "N"}},
		{"create with a form_id that is no string", "haij_create_workflow",
			map[string]any{"name": "N", "trigger_type": "form_submission", "form_id": 7}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if res := mcpWorkflowCall(t, factory, tc.tool, tc.arguments); !res.IsError || res.code() != "validation_failed" {
				t.Errorf("isError = %t, code = %v, want validation_failed", res.IsError, res.code())
			}
		})
	}
	if sent := fake.sent(); len(sent) != 0 {
		t.Errorf("the refused calls sent %d requests: %+v", len(sent), sent)
	}
}

func TestMCPWorkflowRetiredTools(t *testing.T) {
	factory := (&mcpWorkflowFake{}).start(t)
	for _, tool := range []string{"haij_update_workflow", "haij_delete_workflow"} {
		res := mcpWorkflowCall(t, factory, tool, map[string]any{"workflow_id": "w1"})
		if !res.IsError || res.code() != "tool_deprecated" || len(res.Content) == 0 {
			t.Errorf("%s: %+v, want tool_deprecated", tool, res)
			continue
		}
		for _, stale := range []string{"REST-only", "only exposes haij_run_workflow"} {
			if strings.Contains(res.Content[0].Text, stale) {
				t.Errorf("%s: the text still says %q: %s", tool, stale, res.Content[0].Text)
			}
		}
	}
}

// mcpWorkflowCLI runs haij workflows with args, wants exit 0 and returns
// stdout and stderr.
func mcpWorkflowCLI(t *testing.T, factory cmdutil.ClientFactory, args ...string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if exit := workflowscmd.RunWith(args, "", false, &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("haij workflows %s: exit=%d stdout=%s stderr=%s", strings.Join(args, " "), exit, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

func TestMCPWorkflowCLIJSON(t *testing.T) {
	factory := (&mcpWorkflowFake{}).start(t)
	for _, args := range [][]string{
		{"list"},
		{"get", "w1"},
		{"create", "--name", "Lead follow-up", "--trigger-type", "form_submission"},
		{"update", "w1", "--name", "Lead follow-up"},
		{"unpublish", "w1"},
	} {
		t.Run(args[0], func(t *testing.T) {
			stdout, _ := mcpWorkflowCLI(t, factory, append(args, "--json")...)
			var env struct {
				Data any `json:"data"`
			}
			if err := json.Unmarshal([]byte(stdout), &env); err != nil {
				t.Fatalf("decode: %v\n%s", err, stdout)
			}
			workflows, isList := env.Data.([]any)
			if !isList {
				workflows = []any{env.Data}
			}
			if len(workflows) == 0 {
				t.Fatalf("no workflow in %s", stdout)
			}
			for i, raw := range workflows {
				if wf, _ := raw.(map[string]any); wf["edit_url"] != mcpWorkflowEditURL {
					t.Errorf("workflow %d: edit_url = %v, want %s", i, wf["edit_url"], mcpWorkflowEditURL)
				}
			}
		})
	}
}

// TestMCPWorkflowCLIText: get and create print the address, and an escape
// sequence in it does not reach the terminal.
func TestMCPWorkflowCLIText(t *testing.T) {
	for _, tc := range []struct{ name, editURL, want string }{
		{"address", mcpWorkflowEditURL, mcpWorkflowEditURL},
		{"escape", "https://app.haij.eu/\x1b[31mw1", "https://app.haij.eu/?[31mw1"},
	} {
		for _, args := range [][]string{
			{"get", "w1"},
			{"create", "--name", "Lead follow-up", "--trigger-type", "form_submission"},
		} {
			t.Run(tc.name+"/"+args[0], func(t *testing.T) {
				stdout, stderr := mcpWorkflowCLI(t, (&mcpWorkflowFake{editURL: tc.editURL}).start(t), args...)
				if !strings.Contains(stdout, tc.want) {
					t.Errorf("stdout lacks %q:\n%s", tc.want, stdout)
				}
				if strings.Contains(stdout+stderr, "\x1b") {
					t.Errorf("the output holds an ESC byte: stdout=%q stderr=%q", stdout, stderr)
				}
			})
		}
	}
}
