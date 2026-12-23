package envcmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Tests for #24 items 5-7 (haij#2762): allowed domains, the consent
// banner and a GA4 tag.

type siteReq struct {
	Method, Path, Key string
	Body              map[string]map[string]string
}

func siteServer(t *testing.T, status int, body string) (*httptest.Server, *[]siteReq) {
	t.Helper()
	var seen []siteReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rq := siteReq{Method: r.Method, Path: r.URL.EscapedPath(), Key: r.Header.Get("Idempotency-Key")}
		b, _ := io.ReadAll(r.Body)
		if len(b) > 0 {
			_ = json.Unmarshal(b, &rq.Body)
		}
		seen = append(seen, rq)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusNoContent {
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")
	return srv, &seen
}

func runEnv(t *testing.T, srv *httptest.Server, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := RunWith(args, "", false, &stdout, &stderr, stubFactory(srv))
	return exit, stdout.String(), stderr.String()
}

func TestDomainsAdd(t *testing.T) {
	added := `{"data":{"domain":"shop.acme.com","allowed_domains":["acme.se","shop.acme.com"]}}`
	srv, seen := siteServer(t, 201, added)
	exit, out, _ := runEnv(t, srv, "domains", "add", "https://Shop.acme.com/x", "--idempotency-key", "k1")
	if exit != 0 {
		t.Fatalf("exit=%d out=%s", exit, out)
	}
	r := (*seen)[0]
	if r.Method != "POST" || r.Path != "/api/v1/allowed_domains" || r.Key != "k1" || r.Body["allowed_domain"]["domain"] != "https://Shop.acme.com/x" {
		t.Errorf("request = %+v", r)
	}
	if !strings.Contains(out, "Added shop.acme.com to the allowed domains") || !strings.Contains(out, "allowed_domains: acme.se, shop.acme.com\n") {
		t.Errorf("output:\n%s", out)
	}
	_, out, _ = runEnv(t, srv, "domains", "add", "shop.acme.com", "--json")
	if !strings.Contains(out, `"added":true`) || !strings.Contains(out, `"allowed_domains":["acme.se","shop.acme.com"]`) || (*seen)[1].Key != "" {
		t.Errorf("--json: %s (key %q: none is derived)", out, (*seen)[1].Key)
	}

	// 200: the list held it already.
	srv, _ = siteServer(t, 200, added)
	_, out, _ = runEnv(t, srv, "domains", "add", "shop.acme.com", "--json")
	if !strings.Contains(out, `"added":false`) || !strings.Contains(out, "was already an allowed domain; nothing changed") {
		t.Errorf("200: %s", out)
	}
}

// TestDomainsLimit: domain_limit_reached keeps haij's message and its
// details, and points at env pull and domains remove.
func TestDomainsLimit(t *testing.T) {
	srv, _ := siteServer(t, 422, `{"error":{"code":"domain_limit_reached","message":"The Basic plan allows 3 allowed domains and the list holds 3. Remove 1 domain to add this one, or change the plan.","details":{"limit":3,"count":3}}}`)
	exit, out, _ := runEnv(t, srv, "domains", "add", "new.example.com", "--json")
	for _, want := range []string{`"code":"domain_limit_reached"`, `"details":{"count":3,"limit":3}`, "Remove 1 domain", "haij env domains remove"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %s: %s", want, out)
		}
	}
	if exit != 1 {
		t.Errorf("exit=%d", exit)
	}
}

func TestDomainsRemove(t *testing.T) {
	srv, seen := siteServer(t, 204, "")
	exit, out, _ := runEnv(t, srv, "domains", "remove", "Shop.acme.com")
	if exit != 0 || (*seen)[0].Method != "DELETE" || (*seen)[0].Path != "/api/v1/allowed_domains/Shop.acme.com" {
		t.Errorf("exit=%d req=%+v", exit, *seen)
	}
	if !strings.Contains(out, "Shop.acme.com is not an allowed domain (any more)") {
		t.Errorf("output: %s", out)
	}
}

func TestConsentEnable(t *testing.T) {
	srv, seen := siteServer(t, 201, `{"data":{"installed":true,"enabled":true}}`)
	exit, out, _ := runEnv(t, srv, "consent", "enable", "--json")
	if exit != 0 || (*seen)[0].Method != "POST" || (*seen)[0].Path != "/api/v1/consent/activation" {
		t.Fatalf("exit=%d req=%+v", exit, *seen)
	}
	if !strings.Contains(out, `"data":{"installed":true,"enabled":true,"installed_now":true}`) || !strings.Contains(out, "Installed the Cookie Consent app") {
		t.Errorf("201: %s", out)
	}
	srv, _ = siteServer(t, 200, `{"data":{"installed":true,"enabled":true}}`)
	if _, out, _ = runEnv(t, srv, "consent", "enable"); out != "The cookie consent banner is on\n" {
		t.Errorf("200: %q", out)
	}

	// Never a charge: 403 and 402 are passed on with their exit codes.
	for _, c := range []struct {
		status int
		code   string
		exit   int
	}{
		{403, "forbidden", 3},
		{402, "payment_required", 1},
	} {
		srv, _ = siteServer(t, c.status, `{"error":{"code":"`+c.code+`","message":"Install the Cookie Consent app in haij, where its price is shown."}}`)
		exit, out, _ := runEnv(t, srv, "consent", "enable", "--json")
		if exit != c.exit || !strings.Contains(out, `"code":"`+c.code+`"`) {
			t.Errorf("%d: exit=%d out=%s", c.status, exit, out)
		}
	}
}

func TestTagsAdd(t *testing.T) {
	srv, seen := siteServer(t, 201, `{"data":{"kind":"ga4","measurement_id":"G-1A2BCD345E","category":"analytics","source":"tenant"}}`)
	exit, out, _ := runEnv(t, srv, "tags", "add", "--measurement-id", "g-1a2bcd345e", "--kind=ga4")
	if exit != 0 {
		t.Fatalf("exit=%d out=%s", exit, out)
	}
	r := (*seen)[0]
	if r.Method != "POST" || r.Path != "/api/v1/tracking_tags" || r.Body["tracking_tag"]["kind"] != "ga4" || r.Body["tracking_tag"]["measurement_id"] != "g-1a2bcd345e" {
		t.Errorf("request = %+v", r)
	}
	if out != "Added GA4 tag G-1A2BCD345E (consent category analytics)\n" {
		t.Errorf("output: %q", out)
	}
	_, out, _ = runEnv(t, srv, "tags", "add", "--measurement-id=G-1A2BCD345E", "--json")
	if !strings.Contains(out, `"measurement_id":"G-1A2BCD345E","category":"analytics","source":"tenant","src":null,"edit_url":null,"rules_count":null,"rules_url":null,"added":true`) {
		t.Errorf("--json: %s", out)
	}
}

// TestSiteWritesRefusedUnsent: a missing argument, or a tag kind the API
// does not set, is refused before any request.
func TestSiteWritesRefusedUnsent(t *testing.T) {
	srv, seen := siteServer(t, 200, `{}`)
	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"domains", "add", "--json"}, "missing_domain"},
		{[]string{"domains", "remove", "--json"}, "missing_domain"},
		{[]string{"tags", "add", "--json"}, "missing_measurement_id"},
		{[]string{"tags", "add", "--kind", "gtm", "--measurement-id", "GTM-1", "--json"}, "validation_failed"},
	} {
		exit, out, _ := runEnv(t, srv, c.args...)
		if exit != 2 || !strings.Contains(out, `"code":"`+c.code+`"`) {
			t.Errorf("%v: exit=%d out=%s", c.args, exit, out)
		}
	}
	if exit, _, errOut := runEnv(t, srv, "domains", "nope"); exit != 2 || !strings.Contains(errOut, `unknown subcommand "nope"`) {
		t.Errorf("unknown verb: exit=%d err=%s", exit, errOut)
	}
	if exit, out, _ := runEnv(t, srv, "consent", "enable", "--help"); exit != 0 || !strings.Contains(out, "consent enable") {
		t.Errorf("--help: exit=%d", exit)
	}
	if len(*seen) != 0 {
		t.Errorf("a refused line sent %d request(s)", len(*seen))
	}
}
