package mcpcmd

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/mcptools"
)

// The case tools (#100) over /api/v1/cases (haij PR #2821).

const caseBody = `{"data":{"id":"k1","number":1,"subject":"Printer on fire","status":"new","priority":"p2",` +
	`"waiting_on":"team","waiting_since":"2026-12-16T09:00:00Z","source":{"kind":"api","id":null,"path":null},` +
	`"contact_id":null,"requester_email":"ada@example.com","requester_name":"Ada","locale":"sv","assignee":null,` +
	`"first_response_at":null,"resolved_at":null,"created_at":"2026-12-16T09:00:00Z","updated_at":"2026-12-16T09:00:00Z"}}`

const casePageBody = `{"data":[` + `{"id":"k1","number":1,"subject":"Printer on fire","status":"new","priority":"p2"}` +
	`],"has_more":true,"next_cursor":"cur2"}`

const commentBody = `{"data":{"id":"cm1","case_id":"k1","author":"team","internal":false,"body":"On it","membership_id":"m1","created_at":"2026-12-16T09:05:00Z"}}`

const commentPageBody = `{"data":[{"id":"cm1","case_id":"k1","author":"team","internal":false,"body":"On it","membership_id":"m1","created_at":"2026-12-16T09:05:00Z"}],"has_more":false,"next_cursor":null}`

// TestCaseToolsReachTheirRoutes: each of the nine tools sends its
// method, path, query and body, and only haij_create_case sends an
// Idempotency-Key (#47: a key for creates only).
func TestCaseToolsReachTheirRoutes(t *testing.T) {
	for _, tc := range []struct {
		tool   string
		args   map[string]any
		status int
		answer string
		method string
		path   string
		query  map[string]string // nil: no query at all
		wrap   string            // the body's top-level key; "" for no body
		body   map[string]any    // exactly the fields under wrap
	}{
		{
			tool: "haij_list_cases",
			args: map[string]any{
				"status": "in_progress", "waiting_on": "team", "assigned_membership_id": "m1",
				"contact_id": "c1", "source": "api", "limit": float64(25), "cursor": "cur1",
			},
			status: 200, answer: casePageBody, method: "GET", path: "/api/v1/cases",
			query: map[string]string{
				"status": "in_progress", "waiting_on": "team", "assigned_membership_id": "m1",
				"contact_id": "c1", "source": "api", "limit": "25", "cursor": "cur1",
			},
		},
		{
			tool: "haij_get_case", args: map[string]any{"case_id": "k1"},
			status: 200, answer: caseBody, method: "GET", path: "/api/v1/cases/k1",
		},
		{
			tool: "haij_create_case",
			args: map[string]any{
				"subject": "Printer on fire", "body": "Smoke everywhere", "priority": "p1",
				"requester_email": "ada@example.com", "requester_name": "Ada", "locale": "sv", "contact_id": "c1",
			},
			status: 201, answer: caseBody, method: "POST", path: "/api/v1/cases",
			wrap: "case",
			body: map[string]any{
				"subject": "Printer on fire", "body": "Smoke everywhere", "priority": "p1",
				"requester_email": "ada@example.com", "requester_name": "Ada", "locale": "sv", "contact_id": "c1",
			},
		},
		{
			tool:   "haij_update_case",
			args:   map[string]any{"case_id": "k1", "priority": "p3", "status": "not_now"},
			status: 200, answer: caseBody, method: "PATCH", path: "/api/v1/cases/k1",
			wrap: "case", body: map[string]any{"priority": "p3", "status": "not_now"},
		},
		{
			tool:   "haij_assign_case",
			args:   map[string]any{"case_id": "k1", "email": "bo@example.com"},
			status: 200, answer: caseBody, method: "POST", path: "/api/v1/cases/k1/assignment",
			wrap: "assignment", body: map[string]any{"email": "bo@example.com"},
		},
		{
			tool:   "haij_assign_case",
			args:   map[string]any{"case_id": "k1", "membership_id": "m2"},
			status: 200, answer: caseBody, method: "POST", path: "/api/v1/cases/k1/assignment",
			wrap: "assignment", body: map[string]any{"membership_id": "m2"},
		},
		{
			tool:   "haij_assign_case",
			args:   map[string]any{"case_id": "k1", "nobody": true},
			status: 200, answer: caseBody, method: "DELETE", path: "/api/v1/cases/k1/assignment",
		},
		{
			tool: "haij_close_case", args: map[string]any{"case_id": "k1"},
			status: 200, answer: caseBody, method: "POST", path: "/api/v1/cases/k1/closure",
		},
		{
			tool: "haij_reopen_case", args: map[string]any{"case_id": "k1"},
			status: 200, answer: caseBody, method: "DELETE", path: "/api/v1/cases/k1/closure",
		},
		{
			tool:   "haij_list_case_comments",
			args:   map[string]any{"case_id": "k1", "limit": float64(2), "cursor": "cc1"},
			status: 200, answer: commentPageBody, method: "GET", path: "/api/v1/cases/k1/comments",
			query: map[string]string{"limit": "2", "cursor": "cc1"},
		},
		{
			tool:   "haij_comment_on_case",
			args:   map[string]any{"case_id": "k1", "body": "On it"},
			status: 201, answer: commentBody, method: "POST", path: "/api/v1/cases/k1/comments",
			wrap: "comment", body: map[string]any{"body": "On it"},
		},
		{
			tool:   "haij_comment_on_case",
			args:   map[string]any{"case_id": "k1", "body": "Checked the logs", "internal": true},
			status: 201, answer: commentBody, method: "POST", path: "/api/v1/cases/k1/comments",
			wrap: "comment", body: map[string]any{"body": "Checked the logs", "internal": true},
		},
		{
			tool:   "haij_comment_on_case",
			args:   map[string]any{"case_id": "k1", "body": "Still broken", "author": "customer"},
			status: 201, answer: commentBody, method: "POST", path: "/api/v1/cases/k1/comments",
			wrap: "comment", body: map[string]any{"body": "Still broken", "author": "customer"},
		},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			h, seen := handlerAgainst(t, tc.status, tc.answer)
			res, err := h(context.Background(), tc.tool, tc.args)
			if err != nil {
				t.Fatalf("%v: err = %v", tc.args, err)
			}
			reqs := seen()
			if len(reqs) != 1 {
				t.Fatalf("%v: %d requests, want 1", tc.args, len(reqs))
			}
			r := reqs[0]
			if r.Method != tc.method || r.Path != tc.path {
				t.Errorf("%v: request = %s %s, want %s %s", tc.args, r.Method, r.Path, tc.method, tc.path)
			}
			q, _ := url.ParseQuery(r.Query)
			if len(q) != len(tc.query) {
				t.Errorf("%v: query = %q, want %v", tc.args, r.Query, tc.query)
			}
			for k, v := range tc.query {
				if q.Get(k) != v {
					t.Errorf("%v: query %s = %q, want %q (%s)", tc.args, k, q.Get(k), v, r.Query)
				}
			}
			if tc.wrap == "" {
				if len(r.Body) != 0 {
					t.Errorf("%v: body = %v, want none", tc.args, r.Body)
				}
			} else {
				got := r.Body[tc.wrap]
				if len(r.Body) != 1 || len(got) != len(tc.body) {
					t.Errorf("%v: body = %v, want {%q: %v}", tc.args, r.Body, tc.wrap, tc.body)
				}
				for k, v := range tc.body {
					if got[k] != v {
						t.Errorf("%v: body %s = %v, want %v", tc.args, k, got[k], v)
					}
				}
			}
			if tc.tool == "haij_create_case" {
				if !strings.HasPrefix(r.Key, "haij-cli-") {
					t.Errorf("create sent Idempotency-Key %q, want a derived haij-cli- key", r.Key)
				}
			} else if r.Key != "" {
				t.Errorf("%s sent Idempotency-Key %q; only a create sends one (#47)", tc.tool, r.Key)
			}
			if got := structured(t, res); len(got) == 0 {
				t.Errorf("%s: empty result", tc.tool)
			}
		})
	}
}

// TestCaseListToolsAnswerAPage: a list answers its page, data plus
// has_more and next_cursor, the way haij_list_contacts does.
func TestCaseListToolsAnswerAPage(t *testing.T) {
	h, _ := handlerAgainst(t, 200, casePageBody)
	res, err := h(context.Background(), "haij_list_cases", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	got := structured(t, res)
	data, _ := got["data"].([]any)
	if len(data) != 1 || got["has_more"] != true || got["next_cursor"] != "cur2" {
		t.Errorf("haij_list_cases result = %v", got)
	}

	h, _ = handlerAgainst(t, 200, commentPageBody)
	res, err = h(context.Background(), "haij_list_case_comments", map[string]any{"case_id": "k1"})
	if err != nil {
		t.Fatal(err)
	}
	got = structured(t, res)
	data, _ = got["data"].([]any)
	if len(data) != 1 || got["has_more"] != false {
		t.Errorf("haij_list_case_comments result = %v", got)
	}
	if _, has := got["next_cursor"]; !has {
		t.Errorf("haij_list_case_comments result has no next_cursor: %v", got)
	}
}

// TestCreateCaseToolKey: the derived key is the same for the same
// arguments and differs for others; idempotency_key, when given, is sent
// as it is and not put in the body.
func TestCreateCaseToolKey(t *testing.T) {
	h, seen := handlerAgainst(t, 201, caseBody)
	args := map[string]any{"subject": "Printer on fire", "priority": "p1"}
	for _, a := range []map[string]any{
		args,
		{"subject": "Printer on fire", "priority": "p1"},
		{"subject": "Printer on fire", "priority": "p2"},
		{"subject": "Printer on fire", "priority": "p1", "idempotency_key": "given-key-1"},
	} {
		if _, err := h(context.Background(), "haij_create_case", a); err != nil {
			t.Fatalf("%v: err = %v", a, err)
		}
	}
	r := seen()
	if len(r) != 4 {
		t.Fatalf("%d requests, want 4", len(r))
	}
	if !strings.HasPrefix(r[0].Key, "haij-cli-") || r[0].Key != r[1].Key {
		t.Errorf("keys = %q, %q; want the same derived key", r[0].Key, r[1].Key)
	}
	if r[2].Key == r[0].Key || !strings.HasPrefix(r[2].Key, "haij-cli-") {
		t.Errorf("another priority sent key %q (first %q); want another derived key", r[2].Key, r[0].Key)
	}
	if r[3].Key != "given-key-1" {
		t.Errorf("idempotency_key given: sent %q", r[3].Key)
	}
	if _, sent := r[3].Body["case"]["idempotency_key"]; sent {
		t.Errorf("idempotency_key leaked into the body: %v", r[3].Body)
	}
}

// TestCaseToolsRefuseUnsent: every refusal is validation_failed and
// sends nothing.
func TestCaseToolsRefuseUnsent(t *testing.T) {
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"haij_get_case", map[string]any{}},
		{"haij_update_case", map[string]any{"priority": "p1"}},
		{"haij_assign_case", map[string]any{"email": "bo@example.com"}},
		{"haij_close_case", map[string]any{}},
		{"haij_reopen_case", map[string]any{}},
		{"haij_list_case_comments", map[string]any{}},
		{"haij_comment_on_case", map[string]any{"body": "On it"}},
		{"haij_create_case", map[string]any{"body": "no subject"}},
		{"haij_create_case", map[string]any{"subject": ""}},
		{"haij_comment_on_case", map[string]any{"case_id": "k1"}},
		{"haij_comment_on_case", map[string]any{"case_id": "k1", "body": ""}},
		{"haij_assign_case", map[string]any{"case_id": "k1"}},
		{"haij_assign_case", map[string]any{"case_id": "k1", "nobody": false}},
		{"haij_assign_case", map[string]any{"case_id": "k1", "email": "bo@example.com", "membership_id": "m2"}},
		{"haij_assign_case", map[string]any{"case_id": "k1", "email": "bo@example.com", "nobody": true}},
		{"haij_assign_case", map[string]any{"case_id": "k1", "membership_id": "m2", "nobody": true}},
		{"haij_update_case", map[string]any{"case_id": "k1", "status": "done"}},
		{"haij_update_case", map[string]any{"case_id": "k1"}},
		{"haij_comment_on_case", map[string]any{"case_id": "k1", "body": "Note", "internal": true, "author": "customer"}},
		// A wrong JSON type is refused, never read as the zero value: an
		// internal of "true" or 1 read as false records a public reply.
		{"haij_comment_on_case", map[string]any{"case_id": "k1", "body": "Note", "internal": "true"}},
		{"haij_comment_on_case", map[string]any{"case_id": "k1", "body": "Note", "internal": float64(1)}},
		{"haij_comment_on_case", map[string]any{"case_id": "k1", "body": "Note", "author": float64(1)}},
		// haij ignores a filter value it does not know and lists every case.
		{"haij_list_cases", map[string]any{"status": "open"}},
		{"haij_list_cases", map[string]any{"waiting_on": "agent"}},
		{"haij_list_cases", map[string]any{"status": []any{"new", "in_progress"}}},
	} {
		h, seen := handlerAgainst(t, 200, caseBody)
		_, err := h(context.Background(), tc.tool, tc.args)
		if codeOf(err) != "validation_failed" {
			t.Errorf("%s %v: err = %v, want validation_failed", tc.tool, tc.args, err)
		}
		if n := len(seen()); n != 0 {
			t.Errorf("%s %v: a refused call sent %d requests", tc.tool, tc.args, n)
		}
	}

	h, _ := handlerAgainst(t, 200, caseBody)
	_, err := h(context.Background(), "haij_update_case", map[string]any{"case_id": "k1", "status": "done"})
	if err == nil || !strings.Contains(err.Error(), "haij_close_case") {
		t.Errorf("status done: err = %v, want it to point at haij_close_case", err)
	}
}

// TestCaseToolsAnnotations: the three reads are read-only, the rest are
// writes that do not destroy.
func TestCaseToolsAnnotations(t *testing.T) {
	readOnly := map[string]bool{
		"haij_list_cases": true, "haij_get_case": true, "haij_list_case_comments": true,
		"haij_create_case": false, "haij_update_case": false, "haij_assign_case": false,
		"haij_close_case": false, "haij_reopen_case": false, "haij_comment_on_case": false,
	}
	found := 0
	for _, tool := range mcptools.All().Tools {
		want, ok := readOnly[tool.Name]
		if !ok {
			continue
		}
		found++
		if tool.Annotations.ReadOnlyHint != want {
			t.Errorf("%s: readOnlyHint = %v, want %v", tool.Name, tool.Annotations.ReadOnlyHint, want)
		}
		if tool.Annotations.DestructiveHint {
			t.Errorf("%s is marked destructive", tool.Name)
		}
	}
	if found != len(readOnly) {
		t.Errorf("found %d of the %d case tools in the catalogue", found, len(readOnly))
	}
}
