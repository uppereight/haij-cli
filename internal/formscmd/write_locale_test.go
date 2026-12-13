package formscmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Tests for haij#2666: every form answer names write_locale, the form
// detail lists its sections (read-only), and haij refuses a locale
// outside the form or field object (and on create at all).

const formDetailWithSections = `{"data":{"id":"form1","title":"Onboarding","description":"","status":"draft",` +
	`"display_mode":"hybrid","save_progress_on_device":false,"locales":["en","sv"],"write_locale":"en",` +
	`"translations":{"en":{"title":"Onboarding"},"sv":{"title":"Introduktion"}},` +
	`"sections":[{"id":"p1","position":1,"title":"About you","translations":{"en":{"title":"About you"},"sv":{"title":"Om dig"}}},` +
	`{"id":"p2","position":2,"title":"Your company","translations":{"en":{"title":"Your company"}}}],` +
	`"fields":[]}}`

func TestFormsGetShowsWriteLocaleAndSections(t *testing.T) {
	srv, _ := fieldsServer(t, 200, formDetailWithSections)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, _ := runForms(t, srv, "get", "form1")
	if exit != 0 {
		t.Fatalf("exit=%d", exit)
	}
	for _, want := range []string{
		"write_locale: en\n",
		"sections:\n  1  About you  (id p1)\n     en  title: About you\n     sv  title: Om dig\n  2  Your company  (id p2)\n     en  title: Your company\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("get output lacks %q:\n%s", want, out)
		}
	}

	_, out, _ = runForms(t, srv, "get", "form1", "--json")
	for _, want := range []string{`"write_locale":"en"`, `"sections":[{"id":"p1","position":1,"title":"About you","translations":{"en":{"title":"About you"},"sv":{"title":"Om dig"}}`} {
		if !strings.Contains(out, want) {
			t.Errorf("get --json lacks %s:\n%s", want, out)
		}
	}
}

// TestFormsGetWithoutSections: a server older than haij#2666 sends
// neither key, and get prints neither line.
func TestFormsGetWithoutSections(t *testing.T) {
	srv, _ := fieldsServer(t, 200, formDetailWithTexts)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	_, out, _ := runForms(t, srv, "get", "form1")
	if strings.Contains(out, "write_locale:") || strings.Contains(out, "sections:") {
		t.Errorf("get printed absent keys:\n%s", out)
	}
}

// rawReq is a request as sent: its query and its body's top-level keys.
type rawReq struct {
	Method, Path, Query string
	Body                map[string]any
}

func rawServer(t *testing.T, status int, body string) (*httptest.Server, func() []rawReq) {
	t.Helper()
	var mu sync.Mutex
	var seen []rawReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rq := rawReq{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery}
		if len(b) > 0 {
			if err := json.Unmarshal(b, &rq.Body); err != nil {
				t.Errorf("body is not a JSON object: %s", b)
			}
		}
		mu.Lock()
		seen = append(seen, rq)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []rawReq {
		mu.Lock()
		defer mu.Unlock()
		return append([]rawReq(nil), seen...)
	}
}

// TestFormsLocaleOnlyInsideTheObject: update, fields add and fields
// update send locale inside "form" / "field" and nowhere else; create
// sends none.
func TestFormsLocaleOnlyInsideTheObject(t *testing.T) {
	cases := []struct {
		name   string
		status int
		args   []string
		obj    string // the object locale belongs in; "" = no locale at all
	}{
		{"update", 200, []string{"update", "form1", "--locale", "sv", "--title", "Kontakta oss"}, "form"},
		{"fields add", 201, []string{"fields", "add", "--form-id", "form1", "--type", "short_text", "--label", "Namn", "--locale", "sv"}, "field"},
		{"fields update", 200, []string{"fields", "update", "f1", "--form-id", "form1", "--locale", "sv", "--label", "Namn"}, "field"},
		{"create", 201, []string{"create", "--title", "Contact us"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := `{"data":{"id":"form1","title":"Contact us","status":"draft"}}`
			if c.obj == "field" {
				resp = `{"data":{"id":"f1","type":"short_text","label":"Namn","required":false,"position":1,"config":{}}}`
			}
			srv, seen := rawServer(t, c.status, resp)
			configHome(t)
			writeProfile(t, srv.URL, "test-token")
			if exit, out, errOut := runForms(t, srv, c.args...); exit != 0 {
				t.Fatalf("exit=%d out=%s err=%s", exit, out, errOut)
			}
			reqs := seen()
			if len(reqs) != 1 {
				t.Fatalf("requests: %+v", reqs)
			}
			rq := reqs[0]
			if strings.Contains(rq.Query, "locale") {
				t.Errorf("locale in the query: %s", rq.Query)
			}
			for k, v := range rq.Body {
				if k == "locale" {
					t.Errorf("top-level locale in the body: %v", rq.Body)
				}
				obj, _ := v.(map[string]any)
				if _, has := obj["locale"]; has && k != c.obj {
					t.Errorf("locale inside %q: %v", k, rq.Body)
				}
			}
			if c.obj != "" {
				obj, _ := rq.Body[c.obj].(map[string]any)
				if obj["locale"] != "sv" {
					t.Errorf("%s.locale missing: %v", c.obj, rq.Body)
				}
			}
		})
	}
}
