package contactscmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

const ctID = "019250f0-1c2e-7000-8000-00000000c0de"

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
	Method, Path, Query, IdempotencyKey string
	Body                                map[string]map[string]any
}

// fixture answers each "METHOD path" with a status and body and records
// every request.
func fixture(t *testing.T, routes map[string]struct {
	status int
	body   string
}) (*httptest.Server, func() []request) {
	t.Helper()
	var mu sync.Mutex
	var seen []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, IdempotencyKey: r.Header.Get("Idempotency-Key")}
		_ = json.Unmarshal(raw, &req.Body)
		mu.Lock()
		seen = append(seen, req)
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
	return srv, func() []request {
		mu.Lock()
		defer mu.Unlock()
		return append([]request(nil), seen...)
	}
}

type route = struct {
	status int
	body   string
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

const contactJSON = `{"id":"` + ctID + `","email":"ada@example.com","phone":null,"display_name":"Ada","preferred_locale":"sv",` +
	`"traits":{"plan":"pro"},"identifiers":[{"kind":"email","value":"ada@example.com"},{"kind":"external_id","value":"crm-1"}],` +
	`"first_seen_at":"2026-10-01T00:00:00Z","last_seen_at":"2026-10-01T00:00:00Z","last_engaged_at":null,` +
	`"consent":{"email_marketing":"unknown"},"created_at":"2026-10-01T00:00:00Z","updated_at":"2026-10-01T00:00:00Z"}`

func TestContactsListAndGet(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"GET /api/v1/contacts":         {200, `{"data":[` + contactJSON + `],"has_more":false,"next_cursor":null}`},
		"GET /api/v1/contacts/" + ctID: {200, `{"data":` + contactJSON + `}`},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "list", "--email", "Ada@Example.com", "--external-id=crm-1")
	if exit != 0 {
		t.Fatalf("list exit=%d stderr=%s", exit, errOut)
	}
	if q := seen()[0].Query; !strings.Contains(q, "email=Ada%40Example.com") || !strings.Contains(q, "external_id=crm-1") {
		t.Errorf("query = %q", q)
	}
	if !strings.Contains(out, "ada@example.com") || !strings.Contains(out, "unknown") {
		t.Errorf("table:\n%s", out)
	}

	exit, out, _ = run(t, srv, "get", ctID, "--json")
	if exit != 0 {
		t.Fatalf("get exit=%d", exit)
	}
	// Nullable fields stay null, not "".
	if !strings.Contains(out, `"phone":null`) || !strings.Contains(out, `"email_marketing":"unknown"`) {
		t.Errorf("get --json:\n%s", out)
	}
}

func TestContactsUpsert(t *testing.T) {
	status := 201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/contacts" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		c := body["contact"]
		traits, _ := c["traits"].(map[string]any)
		if c["email"] != "ada@example.com" || c["display_name"] != "Ada" || c["preferred_locale"] != "sv" || traits["plan"] != "pro" {
			t.Errorf("body = %v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"data":` + contactJSON + `}`))
	}))
	defer srv.Close()
	configHome(t)

	args := []string{"upsert", "--email", "ada@example.com", "--name", "Ada", "--locale", "sv", "--traits", `{"plan":"pro"}`}
	exit, out, errOut := run(t, srv, args...)
	if exit != 0 || !strings.HasPrefix(out, "Created contact "+ctID) {
		t.Errorf("201: exit=%d out=%s stderr=%s", exit, out, errOut)
	}
	status = 200
	exit, out, _ = run(t, srv, append(args, "--json")...)
	if exit != 0 || !strings.Contains(out, "Found existing contact") || !strings.Contains(out, "unchanged") {
		t.Errorf("200: exit=%d out=%s", exit, out)
	}
}

func TestContactsUpdate(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"PATCH /api/v1/contacts/" + ctID: {200, `{"data":` + contactJSON + `}`},
	})
	configHome(t)

	if exit, _, errOut := run(t, srv, "update", ctID, "--name", "Ada L", "--phone="); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	body := seen()[0].Body["contact"]
	if body["display_name"] != "Ada L" {
		t.Errorf("display_name = %v", body["display_name"])
	}
	// An empty value is sent, so the server clears the field; a flag not
	// given is not sent at all.
	if v, ok := body["phone"]; !ok || v != "" {
		t.Errorf("phone = %v (present=%v), want \"\"", v, ok)
	}
	if _, ok := body["preferred_locale"]; ok {
		t.Errorf("preferred_locale sent although not given: %v", body)
	}
}

func TestContactsConsentGrant(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"POST /api/v1/contacts/" + ctID + "/consents": {201, `{"data":{"contact_id":"` + ctID + `","purpose":"email_marketing","state":"granted","basis":"Signed up at the Malmö fair","source":"api","occurred_at":"2026-09-30T10:00:00Z","recorded_at":"2026-10-04T08:00:00Z"}}`},
	})
	configHome(t)

	args := []string{"consent", "grant", ctID, "--basis", "Signed up at the Malmö fair",
		"--statement", "Yes, send me the newsletter", "--obtained-at", "2026-09-30T10:00:00Z", "--acknowledge"}
	exit, out, errOut := run(t, srv, args...)
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	req := seen()[0]
	c := req.Body["consent"]
	if c["purpose"] != "email_marketing" || c["acknowledged"] != true || c["statement"] != "Yes, send me the newsletter" || c["obtained_at"] != "2026-09-30T10:00:00Z" {
		t.Errorf("body = %v", req.Body)
	}
	// No key (#47): a derived one replayed a grant after a withdrawal.
	if req.IdempotencyKey != "" {
		t.Errorf("grant sent Idempotency-Key %q", req.IdempotencyKey)
	}
	for _, want := range []string{"granted", "basis:       Signed up at the Malmö fair", "statement:   Yes, send me the newsletter", "attestation"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	// Never assumed: without --acknowledge nothing is sent.
	before := len(seen())
	exit, _, errOut = run(t, srv, args[:len(args)-1]...)
	if exit != 2 || !strings.Contains(errOut, "--acknowledge") || len(seen()) != before {
		t.Errorf("no --acknowledge: exit=%d requests=%d stderr=%s", exit, len(seen())-before, errOut)
	}
	exit, _, errOut = run(t, srv, "consent", "grant", ctID, "--basis", "b", "--statement", "s", "--obtained-at", "yesterday", "--acknowledge")
	if exit != 2 || !strings.Contains(errOut, "ISO 8601") || len(seen()) != before {
		t.Errorf("bad --obtained-at: exit=%d stderr=%s", exit, errOut)
	}
	exit, _, errOut = run(t, srv, "consent", "grant", ctID, "--acknowledge")
	if exit != 2 || !strings.Contains(errOut, "--basis, --statement, --obtained-at") {
		t.Errorf("missing args: exit=%d stderr=%s", exit, errOut)
	}
}

func TestContactsConsentWithdraw(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"DELETE /api/v1/contacts/" + ctID + "/consents/email_marketing": {204, ``},
	})
	configHome(t)
	exit, out, errOut := run(t, srv, "consent", "withdraw", ctID, "--json")
	if exit != 0 || !strings.Contains(out, `"state":"withdrawn"`) {
		t.Errorf("exit=%d out=%s stderr=%s", exit, out, errOut)
	}
	if n := len(seen()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestContactsErrors(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		route  string
		status int
		body   string
		exit   int
		want   string
	}{
		{"missing scope", []string{"list"}, "GET /api/v1/contacts", 403,
			`{"error":{"code":"forbidden","message":"This API key does not have contacts scope."}}`, 3, "Settings → API keys"},
		{"suppressed", []string{"upsert", "--email", "x@example.com"}, "POST /api/v1/contacts", 422,
			`{"error":{"code":"contact_suppressed","message":"This email address is on the company's suppression list; nothing was created or changed."}}`, 1, "suppression list"},
		{"conflict", []string{"upsert", "--email", "x@example.com", "--external-id", "e"}, "POST /api/v1/contacts", 409,
			`{"error":{"code":"identifier_conflict","message":"The identifiers given belong to different existing contacts; merge them in the app first."}}`, 1, "merge them in the app"},
		{"invalid", []string{"upsert", "--phone", "1"}, "POST /api/v1/contacts", 422,
			`{"error":{"code":"validation_failed","message":"Contact validation failed.","details":{"preferred_locale":["must be one of: en, sv"],"phone":["is too long"]}}}`, 1, "\n  phone: is too long\n  preferred_locale: must be one of: en, sv"},
		{"withdrawn", []string{"consent", "grant", ctID, "--basis", "b", "--statement", "s", "--obtained-at", "2026-09-30T10:00:00Z", "--acknowledge"},
			"POST /api/v1/contacts/" + ctID + "/consents", 409,
			`{"error":{"code":"consent_withdrawn","message":"This contact has withdrawn email_marketing consent; the API cannot grant it again."}}`, 1, "cannot grant it again"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := fixture(t, map[string]route{tc.route: {tc.status, tc.body}})
			configHome(t)
			exit, _, errOut := run(t, srv, tc.args...)
			if exit != tc.exit || !strings.Contains(errOut, tc.want) {
				t.Errorf("exit=%d (want %d) stderr=%q, want it to contain %q", exit, tc.exit, errOut, tc.want)
			}
		})
	}
}

func TestContactsUsage(t *testing.T) {
	srv, seen := fixture(t, map[string]route{})
	configHome(t)
	for _, args := range [][]string{
		{"upsert", "--name", "Ada"},
		{"upsert", "--email", "a@b.c", "--traits", "[1]"},
		{"update", ctID},
		{"update", "--name", "x"},
		{"get"},
		{"consent", "withdraw"},
		{"consent", "erase", ctID},
		{"delete", ctID},
	} {
		if exit, _, _ := run(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d, want 2", args, exit)
		}
	}
	if exit, out, _ := run(t, srv, "consent"); exit != 0 || !strings.Contains(out, "consent grant") {
		t.Errorf("bare consent: exit=%d out=%s", exit, out)
	}
	if n := len(seen()); n != 0 {
		t.Errorf("usage errors sent %d request(s)", n)
	}
}

// TestContactsTerminalSafe: a contact's fields can be typed by anyone
// into a public form, so text output neutralises escape sequences while
// --json keeps the value exact (JSON-escaped).
func TestContactsTerminalSafe(t *testing.T) {
	evil := `{"id":"` + ctID + `","email":"a@example.com","phone":null,"display_name":"\u001b]0;pwned\u0007\u001b[2JAda",` +
		`"preferred_locale":null,"traits":{},"identifiers":[{"kind":"external_id","value":"x\u001b[31m"}],` +
		`"last_engaged_at":null,"consent":{"email_marketing":"unknown"}}`
	srv, _ := fixture(t, map[string]route{
		"GET /api/v1/contacts":         {200, `{"data":[` + evil + `],"has_more":false,"next_cursor":null}`},
		"GET /api/v1/contacts/" + ctID: {200, `{"data":` + evil + `}`},
	})
	configHome(t)

	for _, args := range [][]string{{"get", ctID}, {"list"}} {
		_, out, _ := run(t, srv, args...)
		if strings.ContainsRune(out, 0x1b) || strings.ContainsRune(out, 0x07) {
			t.Errorf("%v printed a raw control character: %q", args, out)
		}
		if !strings.Contains(out, "?]0;pwned??[2JAda") {
			t.Errorf("%v: name not shown neutralised: %q", args, out)
		}
	}
	_, out, _ := run(t, srv, "get", ctID, "--json")
	if !strings.Contains(out, `\u001b]0;pwned\u0007\u001b[2JAda`) {
		t.Errorf("--json changed the value: %s", out)
	}
}

// TestContactsTagConsentFilters pins haij#2558: --tag and --consent
// reach the query, a short consent page with has_more points at the next
// page with the same filters, and an unknown --consent never leaves the
// machine.
func TestContactsTagConsentFilters(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"GET /api/v1/contacts": {200, `{"data":[],"has_more":true,"next_cursor":"` + ctID + `"}`},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "list", "--tag", "VIP", "--consent=granted", "--limit", "50")
	if exit != 0 {
		t.Fatalf("list exit=%d stderr=%s", exit, errOut)
	}
	if q := seen()[0].Query; !strings.Contains(q, "tag=VIP") || !strings.Contains(q, "consent=granted") || !strings.Contains(q, "limit=50") {
		t.Errorf("query = %q", q)
	}
	// An empty consent page is not the end: the table is empty, stderr says where more is.
	want := "more: haij contacts list --tag VIP --consent granted --limit 50 --cursor " + ctID
	if !strings.Contains(errOut, want) {
		t.Errorf("stderr lacks %q:\n%s", want, errOut)
	}
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Errorf("empty page printed rows:\n%s", out)
	}

	exit, out, _ = run(t, srv, "list", "--consent", "withdrawn", "--tag", "two words", "--json")
	if exit != 0 {
		t.Fatalf("list --json exit=%d", exit)
	}
	var env struct {
		Summary     string `json:"summary"`
		Breadcrumbs []struct {
			Action, Cmd string
		} `json:"breadcrumbs"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if env.Breadcrumbs[0].Cmd != "haij contacts list --tag 'two words' --consent withdrawn --cursor "+ctID {
		t.Errorf("next page breadcrumb = %q", env.Breadcrumbs[0].Cmd)
	}
	if !strings.Contains(env.Summary, "follow meta.next_cursor") {
		t.Errorf("summary does not say a consent page can be short: %q", env.Summary)
	}
	if env.Breadcrumbs[1].Cmd != "haij contacts count --tag 'two words' --consent withdrawn" {
		t.Errorf("count breadcrumb = %q", env.Breadcrumbs[1].Cmd)
	}

	before := len(seen())
	exit, _, errOut = run(t, srv, "list", "--consent", "unknown")
	if exit != 2 || !strings.Contains(errOut, "granted, withdrawn, denied") {
		t.Errorf("--consent unknown: exit=%d stderr=%s", exit, errOut)
	}
	if len(seen()) != before {
		t.Error("an invalid --consent reached the server")
	}
}

func TestContactsCount(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"GET /api/v1/contacts/count": {200, `{"data":{"count":42}}`},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "count", "--tag=vip", "--consent", "granted", "--email", "a@b.se", "--external-id", "x1")
	if exit != 0 {
		t.Fatalf("count exit=%d stderr=%s", exit, errOut)
	}
	if strings.TrimSpace(out) != "42" {
		t.Errorf("count text = %q, want 42", out)
	}
	q := seen()[0].Query
	for _, want := range []string{"tag=vip", "consent=granted", "email=a%40b.se", "external_id=x1"} {
		if !strings.Contains(q, want) {
			t.Errorf("count query %q lacks %s", q, want)
		}
	}

	exit, out, _ = run(t, srv, "count", "--json")
	if exit != 0 || !strings.Contains(out, `"count":42`) || !strings.Contains(out, "42 contacts match") {
		t.Errorf("count --json: exit=%d out=%s", exit, out)
	}
	if q := seen()[1].Query; q != "" {
		t.Errorf("unfiltered count sent %q", q)
	}

	exit, _, errOut = run(t, srv, "count", "--consent=maybe")
	if exit != 2 || !strings.Contains(errOut, "--consent") {
		t.Errorf("count --consent maybe: exit=%d stderr=%s", exit, errOut)
	}
}

func TestContactsCountScopeError(t *testing.T) {
	srv, _ := fixture(t, map[string]route{
		"GET /api/v1/contacts/count": {403, `{"error":{"code":"forbidden","message":"This API key does not have contacts scope."}}`},
	})
	configHome(t)
	exit, _, errOut := run(t, srv, "count")
	if exit != 3 || !strings.Contains(errOut, "Settings → API keys") {
		t.Errorf("exit=%d stderr=%s", exit, errOut)
	}
}

// taggedJSON is contactJSON as haij#2605 answers it: with tags.
var taggedJSON = strings.Replace(contactJSON, `"identifiers":`, `"tags":["Newsletter","VIP customers"],"identifiers":`, 1)

// TestContactsTagAdd pins #64: POST …/tags with {tag:{name}}, 201 tagged,
// 200 already carried; the name is one quoted word, and a third word is
// refused before any request.
func TestContactsTagAdd(t *testing.T) {
	status := http.StatusCreated
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/contacts/"+ctID+"/tags" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"data":` + taggedJSON + `}`))
	}))
	defer srv.Close()
	configHome(t)

	exit, out, errOut := run(t, srv, "tag", "add", ctID, "VIP customers", "--json")
	if exit != 0 {
		t.Fatalf("tag add exit=%d stderr=%s", exit, errOut)
	}
	if tag, _ := bodies[0]["tag"].(map[string]any); tag["name"] != "VIP customers" {
		t.Errorf("body = %v", bodies[0])
	}
	var env map[string]any
	_ = json.Unmarshal([]byte(out), &env)
	if !strings.HasPrefix(env["summary"].(string), "Tagged contact") {
		t.Errorf("201 summary = %q", env["summary"])
	}
	if tags, _ := env["data"].(map[string]any)["tags"].([]any); len(tags) != 2 || tags[1] != "VIP customers" {
		t.Errorf("data.tags = %v", env["data"])
	}

	status = http.StatusOK
	exit, out, _ = run(t, srv, "tag", "add", ctID, "vip customers")
	if exit != 0 || !strings.Contains(out, "already had the tag") || !strings.Contains(out, "tags:             Newsletter, VIP customers") {
		t.Errorf("200 exit=%d out:\n%s", exit, out)
	}

	for _, tc := range []struct {
		args []string
		code string
	}{
		{[]string{"tag", "add"}, "missing_contact_id"},
		{[]string{"tag", "add", ctID}, "missing_tag_name"},
		{[]string{"tag", "add", ctID, "  "}, "missing_tag_name"},
		{[]string{"tag", "add", ctID, "VIP", "customers"}, "validation_failed"},
	} {
		exit, out, _ := run(t, srv, append(tc.args, "--json")...)
		var env map[string]any
		_ = json.Unmarshal([]byte(out), &env)
		if exit != 2 || env["error"].(map[string]any)["code"] != tc.code {
			t.Errorf("%v: exit=%d out=%s", tc.args, exit, out)
		}
	}
	if len(bodies) != 2 {
		t.Errorf("a refused call reached the server: %d requests", len(bodies))
	}
}

// TestContactsTagRemove: DELETE …/tags/<name>, the name escaped as one
// path segment (a space, a slash), 204 either way.
func TestContactsTagRemove(t *testing.T) {
	var uris []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uris = append(uris, r.Method+" "+r.RequestURI)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	configHome(t)

	exit, out, errOut := run(t, srv, "tag", "remove", ctID, "VIP customers", "--json")
	if exit != 0 {
		t.Fatalf("tag remove exit=%d stderr=%s", exit, errOut)
	}
	var env map[string]any
	_ = json.Unmarshal([]byte(out), &env)
	if d := env["data"].(map[string]any); d["contact_id"] != ctID || d["tag"] != "VIP customers" {
		t.Errorf("data = %v", d)
	}
	exit, out, _ = run(t, srv, "tag", "remove", ctID, "a/b")
	if exit != 0 || !strings.Contains(out, "the tag itself stays") {
		t.Errorf("human exit=%d out=%s", exit, out)
	}
	want := []string{
		"DELETE /api/v1/contacts/" + ctID + "/tags/VIP%20customers",
		"DELETE /api/v1/contacts/" + ctID + "/tags/a%2Fb",
	}
	if strings.Join(uris, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(uris, "\n"), strings.Join(want, "\n"))
	}
}

// TestContactsUpdateTraits pins #64's merge: --traits is sent as an
// object with its nulls (null removes a key), alone or with other
// fields; {} or no object is nothing to send.
func TestContactsUpdateTraits(t *testing.T) {
	srv, seen := fixture(t, map[string]route{
		"PATCH /api/v1/contacts/" + ctID: {200, `{"data":` + taggedJSON + `}`},
	})
	configHome(t)

	exit, out, errOut := run(t, srv, "update", ctID, "--traits", `{"plan":"team","trial":null,"address":{"city":"Malmö"}}`)
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	traits, _ := seen()[0].Body["contact"]["traits"].(map[string]any)
	if v, has := traits["trial"]; !has || v != nil || traits["plan"] != "team" || traits["address"].(map[string]any)["city"] != "Malmö" {
		t.Errorf("traits sent = %v", seen()[0].Body)
	}
	if _, sent := seen()[0].Body["contact"]["display_name"]; sent {
		t.Errorf("--traits alone sent display_name: %v", seen()[0].Body)
	}
	if !strings.Contains(out, `traits:           {"plan":"pro"}`) || !strings.Contains(out, "tags:             Newsletter, VIP customers") {
		t.Errorf("human output:\n%s", out)
	}

	for _, raw := range []string{`["plan"]`, `null`, `"pro"`, `{bad`} {
		exit, out, _ := run(t, srv, "update", ctID, "--traits="+raw, "--json")
		if exit != 2 || !strings.Contains(out, `"validation_failed"`) || !strings.Contains(out, "null removes a key") {
			t.Errorf("--traits=%s: exit=%d out=%s", raw, exit, out)
		}
	}
	exit, out, _ = run(t, srv, "update", ctID, "--traits", `{}`, "--json")
	if exit != 2 || !strings.Contains(out, "nothing_to_update") {
		t.Errorf("--traits {}: exit=%d out=%s", exit, out)
	}
	if n := len(seen()); n != 1 {
		t.Errorf("a refused update reached the server: %d requests", n)
	}
}

// TestContactsListShowsTags: the table gains a TAGS column.
func TestContactsListShowsTags(t *testing.T) {
	srv, _ := fixture(t, map[string]route{
		"GET /api/v1/contacts": {200, `{"data":[` + taggedJSON + `],"has_more":false,"next_cursor":null}`},
	})
	configHome(t)
	exit, out, _ := run(t, srv, "list")
	if exit != 0 || !strings.Contains(out, "TAGS") || !strings.Contains(out, "Newsletter, VIP customers") {
		t.Errorf("exit=%d table:\n%s", exit, out)
	}
}
