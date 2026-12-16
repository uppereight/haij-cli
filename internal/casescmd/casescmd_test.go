package casescmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

const caseID = "019250f0-1c2e-7000-8000-00000000ca5e"

func configHome(t *testing.T) {
	t.Helper()
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "") // an exported key would outrank this config
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	cfg := &profile.Config{
		Profiles: map[string]*profile.Profile{
			"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"},
		},
		DefaultProfile: "default",
	}
	if err := profile.Save(cfg); err != nil {
		t.Fatalf("save profile: %v", err)
	}
}

// request is one call the fixture saw.
type request struct {
	Method, Path, Query, IdempotencyKey, RawBody string
	Body                                         map[string]map[string]any
}

// route is the fixture's answer to one "METHOD path".
type route struct {
	status int
	body   string
	header map[string]string
}

// fixture answers each "METHOD path" with its route and records every
// request.
func fixture(t *testing.T, routes map[string]route) (*httptest.Server, func() []request) {
	t.Helper()
	var mu sync.Mutex
	var seen []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
			IdempotencyKey: r.Header.Get("Idempotency-Key"), RawBody: string(raw)}
		_ = json.Unmarshal(raw, &req.Body)
		mu.Lock()
		seen = append(seen, req)
		mu.Unlock()
		rt, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		for k, v := range rt.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rt.status)
		_, _ = w.Write([]byte(rt.body))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []request {
		mu.Lock()
		defer mu.Unlock()
		return append([]request(nil), seen...)
	}
}

func run(t *testing.T, srv *httptest.Server, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})
	exit := RunWith(args, "", false, &stdout, &stderr, factory)
	return exit, stdout.String(), stderr.String()
}

// envelopeOf decodes a --json answer.
type envelopeOf struct {
	OK       bool            `json:"ok"`
	Data     json.RawMessage `json:"data"`
	Meta     map[string]any  `json:"meta"`
	Replayed bool            `json:"replayed"`
	Summary  string          `json:"summary"`
	Crumbs   []struct {
		Action string `json:"action"`
		Cmd    string `json:"cmd"`
	} `json:"breadcrumbs"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decode(t *testing.T, out string) envelopeOf {
	t.Helper()
	var env envelopeOf
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("not a JSON envelope: %v\n%s", err, out)
	}
	return env
}

const caseJSON = `{"id":"` + caseID + `","number":7,"subject":"Printer on fire","status":"in_progress","priority":"p1",` +
	`"waiting_on":"team","waiting_since":"2026-12-01T10:00:00Z","source":{"kind":"api","id":null,"path":null},` +
	`"contact_id":null,"requester_email":"e@example.com","requester_name":"Eve","locale":"sv",` +
	`"assignee":{"membership_id":"m1","email":"ada@example.com"},"first_response_at":null,"resolved_at":null,` +
	`"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"}`

const otherCaseJSON = `{"id":"019250f0-1c2e-7000-8000-0000000000b2","number":8,"subject":"Login loop","status":"new","priority":"p2",` +
	`"waiting_on":"customer","waiting_since":"2026-12-02T10:00:00Z","source":{"kind":"manual","id":null,"path":null},` +
	`"contact_id":null,"requester_email":null,"requester_name":null,"locale":null,"assignee":null,` +
	`"first_response_at":null,"resolved_at":null,"created_at":"2026-12-02T10:00:00Z","updated_at":"2026-12-02T10:00:00Z"}`

const casePath = "/api/v1/cases/" + caseID

func TestCasesList(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"GET /api/v1/cases": {status: 200, body: `{"data":[` + caseJSON + `,` + otherCaseJSON + `],"has_more":true,"next_cursor":"cur2"}`},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "list", "--status", "in_progress", "--waiting-on", "team",
		"--assigned-membership-id", "m1", "--contact-id", "c1", "--source", "api", "--limit", "5", "--cursor", "x")
	if exit != 0 {
		t.Fatalf("list exit=%d stderr=%s", exit, errOut)
	}
	q, err := url.ParseQuery(seen()[0].Query)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"status": "in_progress", "waiting_on": "team", "assigned_membership_id": "m1",
		"contact_id": "c1", "source": "api", "limit": "5", "cursor": "x"}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("query %s = %q, want %q (query %q)", k, q.Get(k), v, seen()[0].Query)
		}
	}
	if seen()[0].IdempotencyKey != "" {
		t.Errorf("list sent Idempotency-Key %q", seen()[0].IdempotencyKey)
	}

	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("table has %d lines, want a header and 2 rows:\n%s", len(lines), out)
	}
	for _, col := range []string{"NUMBER", "ID", "STATUS", "PRIORITY", "WAITING_ON", "ASSIGNEE", "SUBJECT"} {
		if !strings.Contains(lines[0], col) {
			t.Errorf("header lacks %s: %q", col, lines[0])
		}
	}
	for _, w := range []string{"7", caseID, "in_progress", "p1", "team", "ada@example.com", "Printer on fire"} {
		if !strings.Contains(lines[1], w) {
			t.Errorf("row 1 lacks %q: %q", w, lines[1])
		}
	}
	if f := strings.Fields(lines[2]); len(f) < 6 || f[5] != "-" {
		t.Errorf("an unassigned case's assignee is not '-': %q", lines[2])
	}

	exit, out, _ = run(t, srv, "list", "--status=new", "--limit=2", "--json")
	if exit != 0 {
		t.Fatalf("list --json exit=%d", exit)
	}
	env := decode(t, out)
	var data []map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil || len(data) != 2 {
		t.Fatalf("data is not the list of 2 cases: %s", env.Data)
	}
	if env.Meta["has_more"] != true || env.Meta["next_cursor"] != "cur2" {
		t.Errorf("meta = %v", env.Meta)
	}
	if len(env.Crumbs) == 0 || env.Crumbs[0].Cmd != "haij cases list --status new --limit 2 --cursor cur2" {
		t.Errorf("next-page breadcrumb = %+v", env.Crumbs)
	}
	if q := seen()[1].Query; !strings.Contains(q, "status=new") || !strings.Contains(q, "limit=2") {
		t.Errorf("--x=v query = %q", q)
	}
}

func TestCasesGet(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"GET " + casePath:               {status: 200, body: `{"data":` + caseJSON + `}`},
		"GET /api/v1/cases/missing-one": {status: 404, body: `{"error":{"code":"not_found","message":"Case not found."}}`},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "get", caseID)
	if exit != 0 {
		t.Fatalf("get exit=%d stderr=%s", exit, errOut)
	}
	for _, w := range []string{caseID, "Printer on fire", "in_progress", "p1", "team", "ada@example.com", "e@example.com", "api"} {
		if !strings.Contains(out, w) {
			t.Errorf("get output lacks %q:\n%s", w, out)
		}
	}

	exit, out, _ = run(t, srv, "get", caseID, "--json")
	if exit != 0 {
		t.Fatalf("get --json exit=%d", exit)
	}
	var c map[string]any
	if err := json.Unmarshal(decode(t, out).Data, &c); err != nil || c["id"] != caseID || c["number"] != float64(7) {
		t.Errorf("data is not the case: %s", out)
	}

	exit, _, errOut = run(t, srv, "get", "missing-one")
	if exit != 5 || !strings.Contains(errOut, "Case not found") {
		t.Errorf("404: exit=%d stderr=%s", exit, errOut)
	}
	if n := len(seen()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}

func TestCasesCreate(t *testing.T) {
	replayed := false
	var mu sync.Mutex
	var seen []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := request{Method: r.Method, Path: r.URL.Path, IdempotencyKey: r.Header.Get("Idempotency-Key"), RawBody: string(raw)}
		_ = json.Unmarshal(raw, &req.Body)
		mu.Lock()
		seen = append(seen, req)
		mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/cases" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if replayed {
			w.Header().Set("Idempotent-Replayed", "true")
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusCreated)
		}
		_, _ = w.Write([]byte(`{"data":` + caseJSON + `}`))
	}))
	t.Cleanup(srv.Close)
	configHome(t)
	requests := func() []request {
		mu.Lock()
		defer mu.Unlock()
		return append([]request(nil), seen...)
	}

	args := []string{"create", "--subject", "S", "--body", "B", "--priority", "p1", "--requester-email", "e@x", "--locale", "sv"}
	exit, out, errOut := run(t, srv, args...)
	if exit != 0 {
		t.Fatalf("create exit=%d stderr=%s", exit, errOut)
	}
	if !strings.Contains(out, caseID) {
		t.Errorf("create output lacks the case id:\n%s", out)
	}
	first := requests()[0]
	c := first.Body["case"]
	for k, v := range map[string]string{"subject": "S", "body": "B", "priority": "p1", "requester_email": "e@x", "locale": "sv"} {
		if c[k] != v {
			t.Errorf("case.%s = %v, want %q (body %s)", k, c[k], v, first.RawBody)
		}
	}
	if !strings.HasPrefix(first.IdempotencyKey, "haij-cli-") {
		t.Errorf("derived Idempotency-Key = %q, want prefix haij-cli-", first.IdempotencyKey)
	}

	if exit, _, _ := run(t, srv, args...); exit != 0 {
		t.Fatalf("second create exit=%d", exit)
	}
	if k := requests()[1].IdempotencyKey; k != first.IdempotencyKey {
		t.Errorf("the same command twice sent %q then %q", first.IdempotencyKey, k)
	}

	if exit, _, _ := run(t, srv, append(args, "--idempotency-key", "K")...); exit != 0 {
		t.Fatal("create --idempotency-key failed")
	}
	if k := requests()[2].IdempotencyKey; k != "K" {
		t.Errorf("--idempotency-key K sent %q", k)
	}
	if exit, _, _ := run(t, srv, append(args, "--no-idempotency")...); exit != 0 {
		t.Fatal("create --no-idempotency failed")
	}
	if k := requests()[3].IdempotencyKey; k != "" {
		t.Errorf("--no-idempotency sent %q", k)
	}

	replayed = true
	exit, out, _ = run(t, srv, append(args, "--json")...)
	if exit != 0 {
		t.Fatalf("replayed create exit=%d", exit)
	}
	if env := decode(t, out); !env.Replayed {
		t.Errorf("a replayed answer is not marked replayed:\n%s", out)
	}
	replayed = false

	before := len(requests())
	exit, out, _ = run(t, srv, "create", "--body", "B", "--json")
	if env := decode(t, out); exit != 2 || env.Error.Code != "missing_subject" {
		t.Errorf("no --subject: exit=%d out=%s", exit, out)
	}
	exit, out, _ = run(t, srv, "create", "--subject", "S", "--priority", "p9", "--json")
	if env := decode(t, out); exit != 2 || env.Error.Code != "validation_failed" {
		t.Errorf("--priority p9: exit=%d out=%s", exit, out)
	}
	if n := len(requests()) - before; n != 0 {
		t.Errorf("a refused create sent %d request(s)", n)
	}
}

func TestCasesUpdate(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"PATCH " + casePath: {status: 200, body: `{"data":` + caseJSON + `}`},
	})
	configHome(t)

	exit, _, errOut := run(t, srv, "update", caseID, "--priority", "p3", "--status", "not_now", "--subject", "X")
	if exit != 0 {
		t.Fatalf("update exit=%d stderr=%s", exit, errOut)
	}
	req := seen()[0]
	c := req.Body["case"]
	if len(c) != 3 || c["priority"] != "p3" || c["status"] != "not_now" || c["subject"] != "X" {
		t.Errorf("update body = %s", req.RawBody)
	}
	if req.IdempotencyKey != "" {
		t.Errorf("update sent Idempotency-Key %q", req.IdempotencyKey)
	}

	exit, _, _ = run(t, srv, "update", caseID, "--priority=p2")
	if exit != 0 {
		t.Fatal("update --priority=p2 failed")
	}
	if c := seen()[1].Body["case"]; len(c) != 1 || c["priority"] != "p2" {
		t.Errorf("only --priority sent %s", seen()[1].RawBody)
	}

	before := len(seen())
	exit, _, errOut = run(t, srv, "update", caseID, "--status", "done")
	if exit != 2 || !strings.Contains(errOut, "haij cases close") {
		t.Errorf("--status done: exit=%d stderr=%s", exit, errOut)
	}
	exit, out, _ := run(t, srv, "update", caseID, "--json")
	if env := decode(t, out); exit != 2 || env.Error.Code != "nothing_to_update" {
		t.Errorf("no flag: exit=%d out=%s", exit, out)
	}
	if n := len(seen()) - before; n != 0 {
		t.Errorf("a refused update sent %d request(s)", n)
	}
}

func TestCasesAssign(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"POST " + casePath + "/assignment":   {status: 200, body: `{"data":` + caseJSON + `}`},
		"DELETE " + casePath + "/assignment": {status: 200, body: `{"data":` + otherCaseJSON + `}`},
	})
	configHome(t)

	if exit, _, errOut := run(t, srv, "assign", caseID, "--email", "ada@example.com"); exit != 0 {
		t.Fatalf("assign --email exit=%d stderr=%s", exit, errOut)
	}
	if exit, _, errOut := run(t, srv, "assign", caseID, "--membership-id=m1"); exit != 0 {
		t.Fatalf("assign --membership-id exit=%d stderr=%s", exit, errOut)
	}
	if exit, _, errOut := run(t, srv, "assign", caseID, "--nobody"); exit != 0 {
		t.Fatalf("assign --nobody exit=%d stderr=%s", exit, errOut)
	}
	got := seen()
	if a := got[0].Body["assignment"]; got[0].Method != "POST" || len(a) != 1 || a["email"] != "ada@example.com" {
		t.Errorf("--email sent %s %s", got[0].Method, got[0].RawBody)
	}
	if a := got[1].Body["assignment"]; got[1].Method != "POST" || len(a) != 1 || a["membership_id"] != "m1" {
		t.Errorf("--membership-id sent %s %s", got[1].Method, got[1].RawBody)
	}
	if got[2].Method != "DELETE" || got[2].Path != casePath+"/assignment" {
		t.Errorf("--nobody sent %s %s", got[2].Method, got[2].Path)
	}
	for i, r := range got {
		if r.IdempotencyKey != "" {
			t.Errorf("assign request %d sent Idempotency-Key %q", i, r.IdempotencyKey)
		}
	}

	before := len(seen())
	for _, args := range [][]string{
		{"assign", caseID},
		{"assign", caseID, "--email", "a@b.c", "--membership-id", "m1"},
		{"assign", caseID, "--email", "a@b.c", "--nobody"},
	} {
		if exit, _, _ := run(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d, want 2", args, exit)
		}
	}
	if n := len(seen()) - before; n != 0 {
		t.Errorf("a refused assign sent %d request(s)", n)
	}
}

func TestCasesCloseReopen(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"POST " + casePath + "/closure":   {status: 200, body: `{"data":` + caseJSON + `}`},
		"DELETE " + casePath + "/closure": {status: 200, body: `{"data":` + caseJSON + `}`},
	})
	configHome(t)

	if exit, _, errOut := run(t, srv, "close", caseID); exit != 0 {
		t.Fatalf("close exit=%d stderr=%s", exit, errOut)
	}
	if exit, _, errOut := run(t, srv, "reopen", caseID, "--json"); exit != 0 {
		t.Fatalf("reopen exit=%d stderr=%s", exit, errOut)
	}
	got := seen()
	if got[0].Method != "POST" || got[0].Path != casePath+"/closure" {
		t.Errorf("close sent %s %s", got[0].Method, got[0].Path)
	}
	if got[1].Method != "DELETE" || got[1].Path != casePath+"/closure" {
		t.Errorf("reopen sent %s %s", got[1].Method, got[1].Path)
	}
	for i, r := range got {
		if r.IdempotencyKey != "" || r.RawBody != "" {
			t.Errorf("request %d sent key %q and body %q", i, r.IdempotencyKey, r.RawBody)
		}
	}
}

func TestCasesComment(t *testing.T) {
	commentJSON := `{"id":"cm1","case_id":"` + caseID + `","author":"team","internal":false,"body":"B","membership_id":"m1","created_at":"2026-12-03T10:00:00Z"}`
	srv, seen := fixture(t, map[string]route{
		"POST " + casePath + "/comments": {status: 201, body: `{"data":` + commentJSON + `}`},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "comment", caseID, "--body", "B")
	if exit != 0 {
		t.Fatalf("comment exit=%d stderr=%s", exit, errOut)
	}
	if r := seen()[0]; r.RawBody != `{"comment":{"body":"B"}}` {
		t.Errorf("comment body = %s", r.RawBody)
	}
	if !strings.Contains(out, "recorded on the case; haij does not send it to the customer") {
		t.Errorf("a public team reply does not say it is not sent:\n%s", out)
	}

	if exit, _, _ := run(t, srv, "comment", caseID, "--body=B", "--customer"); exit != 0 {
		t.Fatal("comment --customer failed")
	}
	if c := seen()[1].Body["comment"]; c["author"] != "customer" || c["body"] != "B" {
		t.Errorf("--customer sent %s", seen()[1].RawBody)
	}
	if exit, _, _ := run(t, srv, "comment", caseID, "--body", "B", "--internal"); exit != 0 {
		t.Fatal("comment --internal failed")
	}
	if c := seen()[2].Body["comment"]; c["internal"] != true {
		t.Errorf("--internal sent %s", seen()[2].RawBody)
	}
	for i, r := range seen() {
		if r.IdempotencyKey != "" {
			t.Errorf("comment %d sent Idempotency-Key %q", i, r.IdempotencyKey)
		}
	}

	before := len(seen())
	for _, args := range [][]string{
		{"comment", caseID, "--body", "B", "--internal", "--customer"},
		{"comment", caseID},
		{"comment", caseID, "--internal"},
	} {
		if exit, _, _ := run(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d, want 2", args, exit)
		}
	}
	if n := len(seen()) - before; n != 0 {
		t.Errorf("a refused comment sent %d request(s)", n)
	}
}

func TestCasesComments(t *testing.T) {
	page := `{"data":[` +
		`{"id":"cm1","case_id":"` + caseID + `","author":"customer","internal":false,"body":"It is on fire\nstill","membership_id":null,"created_at":"2026-12-03T10:00:00Z"},` +
		`{"id":"cm2","case_id":"` + caseID + `","author":"team","internal":true,"body":"\u001b[31mcheck the toner","membership_id":"m1","created_at":"2026-12-03T11:00:00Z"}` +
		`],"has_more":true,"next_cursor":"cm2"}`
	srv, seen := fixture(t, map[string]route{
		"GET " + casePath + "/comments": {status: 200, body: page},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "comments", caseID, "--limit", "2")
	if exit != 0 {
		t.Fatalf("comments exit=%d stderr=%s", exit, errOut)
	}
	if r := seen()[0]; r.Method != "GET" || r.Path != casePath+"/comments" || r.Query != "limit=2" {
		t.Errorf("comments sent %s %s?%s", r.Method, r.Path, r.Query)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want one line per comment, got %d:\n%s", len(lines), out)
	}
	for _, w := range []string{"2026-12-03T10:00:00Z", "customer", "It is on fire"} {
		if !strings.Contains(lines[0], w) {
			t.Errorf("line 1 lacks %q: %q", w, lines[0])
		}
	}
	for _, w := range []string{"team", "internal", "check the toner"} {
		if !strings.Contains(lines[1], w) {
			t.Errorf("line 2 lacks %q: %q", w, lines[1])
		}
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("a comment body printed a raw escape: %q", out)
	}

	exit, out, _ = run(t, srv, "comments", caseID, "--json")
	if exit != 0 {
		t.Fatalf("comments --json exit=%d", exit)
	}
	env := decode(t, out)
	var data []map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil || len(data) != 2 {
		t.Errorf("data is not the 2 comments: %s", env.Data)
	}
	if env.Meta["has_more"] != true || env.Meta["next_cursor"] != "cm2" {
		t.Errorf("meta = %v", env.Meta)
	}
}

func TestCasesScopeError(t *testing.T) {
	srv, _ := fixture(t, map[string]route{
		"GET /api/v1/cases": {status: 403, body: `{"error":{"code":"forbidden","message":"This API key does not have contacts scope."}}`},
	})
	configHome(t)
	exit, _, errOut := run(t, srv, "list", "--contact-id", "c1")
	if exit != 3 || !strings.Contains(errOut, "does not have contacts scope") {
		t.Errorf("403: exit=%d stderr=%s", exit, errOut)
	}
}

func TestCasesHelpAndUsage(t *testing.T) {
	srv, seen := fixture(t, map[string]route{})
	configHome(t)

	for _, args := range [][]string{
		{},
		{"--help"},
		{"list", "--help"},
		{"create", "--subject", "S", "--help"},
		{"update", caseID, "--status", "done", "-h"},
		{"close", caseID, "--help"},
		{"comment", caseID, "--body", "B", "--help"},
	} {
		exit, out, _ := run(t, srv, args...)
		if exit != 0 || !strings.Contains(out, "haij cases") {
			t.Errorf("%v: exit=%d out=%s", args, exit, out)
		}
	}
	_, help, _ := run(t, srv, "--help")
	for _, w := range []string{"list", "get", "create", "update", "assign", "close", "reopen", "comment", "comments",
		"contacts scope", "Idempotency-Key", "update --status done"} {
		if !strings.Contains(help, w) {
			t.Errorf("help lacks %q", w)
		}
	}

	for _, args := range [][]string{
		{"delete", caseID},
		{"get"},
		{"close"},
		{"reopen"},
		{"comments"},
		{"update", "--priority", "p1"},
	} {
		if exit, _, _ := run(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d, want 2", args, exit)
		}
	}
	if n := len(seen()); n != 0 {
		t.Errorf("help and usage errors sent %d request(s)", n)
	}
}
