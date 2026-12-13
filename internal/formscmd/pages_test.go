package formscmd

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// Tests for #80 (haij#1370): a form's sections (pages) and fields on them.

const pagesList = `{"data":[` +
	`{"id":"p0","position":0,"title":"About you","translations":{"en":{"title":"About you"},"sv":{"title":"Om dig"}},"show_heading":true,"next_button_label":null,"back_button_label":null},` +
	`{"id":"p1","position":1,"title":null,"translations":{},"show_heading":false,"next_button_label":"Send it","back_button_label":"Back"}]}`

const onePage = `{"data":{"id":"p1","position":1,"title":"Delivery","translations":{"en":{"title":"Delivery"}},"show_heading":false,"next_button_label":"Continue","back_button_label":null}}`

func TestPagesList(t *testing.T) {
	srv, seen := fieldsServer(t, 200, pagesList)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, _ := runForms(t, srv, "pages", "list", "--form-id", "form1")
	if exit != 0 || seen()[0].Method != "GET" || seen()[0].Path != "/api/v1/forms/form1/pages" {
		t.Fatalf("exit=%d req=%+v", exit, seen())
	}
	for _, want := range []string{`(?m)^POS\s+ID\s+TITLE\s+HEADING\s+NEXT\s+BACK$`, `(?m)^0\s+p0\s+About you\s+shown\s+-\s+-$`, `(?m)^1\s+p1\s+-\s+hidden\s+Send it\s+Back$`} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("list lacks %s:\n%s", want, out)
		}
	}
	_, out, _ = runForms(t, srv, "pages", "list", "--form-id", "form1", "--locale", "sv")
	if !regexp.MustCompile(`(?m)^0\s+p0\s+Om dig\s`).MatchString(out) || !regexp.MustCompile(`(?m)^1\s+p1\s+-\s`).MatchString(out) {
		t.Errorf("--locale sv:\n%s", out)
	}
	_, out, _ = runForms(t, srv, "pages", "list", "--form-id", "form1", "--json")
	if !strings.Contains(out, `"data":[{"id":"p0"`) || !strings.Contains(out, `"meta":{"has_more":false`) {
		t.Errorf("--json:\n%s", out)
	}
}

func TestPagesAddUpdateRemove(t *testing.T) {
	srv, seen := fieldsServer(t, 201, onePage)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, errOut := runForms(t, srv, "pages", "add", "--form-id", "form1", "--title", "Delivery", "--show-heading", "false",
		"--next-button-label", "Continue", "--locale=en", "--idempotency-key", "k1")
	if exit != 0 {
		t.Fatalf("add: exit=%d out=%s err=%s", exit, out, errOut)
	}
	r := seen()[0]
	p := r.Body["page"]
	if r.Method != "POST" || r.Path != "/api/v1/forms/form1/pages" || r.Key != "k1" ||
		p["title"] != "Delivery" || p["show_heading"] != false || p["next_button_label"] != "Continue" || p["locale"] != "en" || len(p) != 4 {
		t.Errorf("add request = %+v", r)
	}
	for _, want := range []string{"Added section p1 at position 1\n", "  1  Delivery  (id p1)\n     heading hidden; next: Continue\n     en  title: Delivery\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("add output lacks %q:\n%s", want, out)
		}
	}

	// update: position 0 is sent (an index, not "unset").
	if exit, out, _ := runForms(t, srv, "pages", "update", "p1", "--form-id", "form1", "--position", "0", "--json"); exit != 0 {
		t.Fatalf("update: exit=%d out=%s", exit, out)
	}
	r = seen()[1]
	if r.Method != "PATCH" || r.Path != "/api/v1/forms/form1/pages/p1" || r.Body["page"]["position"] != 0.0 || len(r.Body["page"]) != 1 {
		t.Errorf("update request = %+v", r)
	}

	// Refused before any request: nothing to set, a bad --show-heading,
	// a blank --locale, no page id.
	n := len(seen())
	for _, args := range [][]string{
		{"pages", "add", "--form-id", "form1", "--json"},
		{"pages", "update", "p1", "--form-id", "form1", "--json"},
		{"pages", "update", "p1", "--form-id", "form1", "--show-heading=maybe", "--json"},
		{"pages", "add", "--form-id", "form1", "--title", "x", "--locale", "", "--json"},
		{"pages", "remove", "--form-id", "form1", "--json"},
	} {
		if exit, out, _ := runForms(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d out=%s", args, exit, out)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused call reached the server: %+v", seen()[n:])
	}
}

func TestPagesRemove(t *testing.T) {
	srv, seen := fieldsServer(t, 204, "")
	configHome(t)
	writeProfile(t, srv.URL, "test-token")
	exit, out, _ := runForms(t, srv, "pages", "remove", "p1", "--form-id", "form1")
	if exit != 0 || seen()[0].Method != "DELETE" || seen()[0].Path != "/api/v1/forms/form1/pages/p1" || !strings.Contains(out, "Removed section p1") {
		t.Errorf("exit=%d out=%s req=%+v", exit, out, seen())
	}

	// A section with fields is refused by haij; the message is passed on.
	srv, _ = fieldsServer(t, 422, `{"error":{"code":"invalid_state","message":"This page still has fields. Move them to another page or delete them first."}}`)
	writeProfile(t, srv.URL, "test-token")
	exit, out, _ = runForms(t, srv, "pages", "remove", "p1", "--form-id", "form1", "--json")
	if exit != 1 || !strings.Contains(out, `"code":"invalid_state"`) || !strings.Contains(out, "still has fields") {
		t.Errorf("422: exit=%d out=%s", exit, out)
	}
}

// TestFieldsOnASection: --page-id puts a field on a section, --no-page
// takes it off (form_page_id null), and haij's warning reaches stderr,
// data.warnings and the summary.
func TestFieldsOnASection(t *testing.T) {
	const saved = `{"data":{"id":"f1","type":"short_text","label":"Name","required":false,"position":0,"parent_field_id":null,"column_index":null,"form_page_id":null,"config":{}},` +
		`"warnings":[{"code":"field_not_on_a_page","message":"The form shows its sections one at a time and this field is on none, so visitors will not see it."}]}`
	srv, seen := fieldsServer(t, 201, saved)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	if exit, _, _ := runForms(t, srv, "fields", "add", "--form-id", "form1", "--type", "short_text", "--label", "Name", "--page-id", "p0"); exit != 0 {
		t.Fatalf("add exit=%d", exit)
	}
	if v := seen()[0].Body["field"]["form_page_id"]; v != "p0" {
		t.Errorf("add body = %v", seen()[0].Body)
	}

	exit, out, errOut := runForms(t, srv, "fields", "update", "f1", "--form-id", "form1", "--no-page")
	if exit != 0 {
		t.Fatalf("update exit=%d", exit)
	}
	f := seen()[1].Body["field"]
	if v, sent := f["form_page_id"]; !sent || v != nil || len(f) != 1 {
		t.Errorf("--no-page body = %v", f)
	}
	if !strings.Contains(errOut, "warning: The form shows its sections one at a time and this field is on none, so visitors will not see it. (field_not_on_a_page)\n") ||
		strings.Contains(out, "warning") {
		t.Errorf("warning: stdout=%q stderr=%q", out, errOut)
	}

	_, out, _ = runForms(t, srv, "fields", "update", "f1", "--form-id", "form1", "--no-page", "--json")
	for _, want := range []string{`"warnings":[{"code":"field_not_on_a_page"`, `"form_page_id":null`, `; warning: The form shows its sections`, `"action":"put it on a section"`} {
		if !strings.Contains(out, want) {
			t.Errorf("--json lacks %s:\n%s", want, out)
		}
	}

	// A server without warnings: data.warnings is [], nothing on stderr.
	srv, _ = fieldsServer(t, 200, `{"data":{"id":"f1","type":"short_text","label":"Name","required":false,"position":0,"config":{}}}`)
	writeProfile(t, srv.URL, "test-token")
	_, out, errOut = runForms(t, srv, "fields", "update", "f1", "--form-id", "form1", "--label", "N", "--json")
	if !strings.Contains(out, `"warnings":[]`) || errOut != "" {
		t.Errorf("no warnings: out=%s err=%q", out, errOut)
	}

	n := len(seen())
	for _, args := range [][]string{
		{"fields", "update", "f1", "--form-id", "form1", "--page-id", "", "--json"},
		{"fields", "update", "f1", "--form-id", "form1", "--page-id", "p0", "--no-page", "--json"},
	} {
		if exit, out, _ := runForms(t, srv, args...); exit != 2 {
			t.Errorf("%v: exit=%d out=%s", args, exit, out)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused update reached the server")
	}
}

// TestFieldsListSectionColumn: once a field is on a section, list shows
// a SECTION column with the section's position (one more request); a
// field in a container shows none of its own.
func TestFieldsListSectionColumn(t *testing.T) {
	const fields = `{"data":[` +
		`{"id":"a","type":"short_text","label":"Name","required":false,"position":0,"parent_field_id":null,"column_index":null,"form_page_id":"p0","config":{}},` +
		`{"id":"r","type":"repeater","label":"People","required":false,"position":1,"parent_field_id":null,"column_index":null,"form_page_id":"p1","config":{}},` +
		`{"id":"rc","type":"email","label":"Email","required":false,"position":0,"parent_field_id":"r","column_index":0,"form_page_id":"p1","config":{}},` +
		`{"id":"x","type":"short_text","label":"Loose","required":false,"position":2,"parent_field_id":null,"column_index":null,"form_page_id":null,"config":{}}]}`
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/pages") {
			_, _ = w.Write([]byte(pagesList))
			return
		}
		_, _ = w.Write([]byte(fields))
	}))
	defer srv.Close()
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, _ := runForms(t, srv, "fields", "list", "--form-id", "form1")
	if exit != 0 {
		t.Fatalf("exit=%d", exit)
	}
	for _, want := range []string{`(?m)^POS.*REQUIRED\s+SECTION$`, `(?m)^0\s+a\s.*false\s+0$`, `(?m)^1\s+r\s.*false\s+1$`, `(?m)^  0\s+rc\s.*false\s*$`, `(?m)^2\s+x\s.*false\s+-$`} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("list lacks %s:\n%s", want, out)
		}
	}
	if strings.Join(paths, " ") != "/api/v1/forms/form1/fields /api/v1/forms/form1/pages" {
		t.Errorf("requests = %v", paths)
	}

	// No field on a section: no column and no pages request.
	srv2, seen := fieldsServer(t, 200, `{"data":[{"id":"a","type":"short_text","label":"Name","required":false,"position":0,"form_page_id":null,"config":{}}]}`)
	writeProfile(t, srv2.URL, "test-token")
	_, out, _ = runForms(t, srv2, "fields", "list", "--form-id", "form1")
	if strings.Contains(out, "SECTION") || len(seen()) != 1 {
		t.Errorf("no sections: %d requests\n%s", len(seen()), out)
	}
}
