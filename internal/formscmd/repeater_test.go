package formscmd

import (
	"regexp"
	"strings"
	"testing"
)

// Tests for #79 (haij#2641): the repeater field and fields inside a
// columns or repeater field.

const repeaterChild = `{"data":{"id":"c1","type":"short_text","label":"Name","required":true,"position":1,` +
	`"parent_field_id":"rep1","column_index":0,"config":{}}}`

func TestFieldsAddInsideAContainer(t *testing.T) {
	srv, seen := fieldsServer(t, 201, repeaterChild)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, errOut := runForms(t, srv, "fields", "add", "--form-id", "form1", "--type", "short_text", "--label", "Name",
		"--parent-id", "rep1", "--column-index=0")
	if exit != 0 {
		t.Fatalf("exit=%d out=%s err=%s", exit, out, errOut)
	}
	f := seen()[0].Body["field"]
	if f["parent_field_id"] != "rep1" || f["column_index"] != 0.0 || f["field_type"] != "short_text" {
		t.Errorf("body = %v", seen()[0].Body)
	}
	for _, want := range []string{"parent:      rep1\n", "column:      0\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	// A repeater with its row settings and Add button text.
	_, _, _ = runForms(t, srv, "fields", "add", "--form-id", "form1", "--type", "repeater", "--label", "Attendees",
		"--config", `{"min_rows":1,"max_rows":5}`, "--add-row-label", "Add attendee")
	f = seen()[1].Body["field"]
	cfg, _ := f["config"].(map[string]any)
	if f["field_type"] != "repeater" || f["add_row_label"] != "Add attendee" || cfg["max_rows"] != 5.0 {
		t.Errorf("repeater body = %v", seen()[1].Body)
	}
	if _, sent := f["parent_field_id"]; sent {
		t.Errorf("parent_field_id sent although not given: %v", f)
	}
}

func TestFieldsUpdateMovesAField(t *testing.T) {
	srv, seen := fieldsServer(t, 200, repeaterChild)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	// Into a container: --parent-id alone is something to update.
	if exit, out, _ := runForms(t, srv, "fields", "update", "c1", "--form-id", "form1", "--parent-id", "rep1", "--json"); exit != 0 {
		t.Fatalf("move in: exit=%d out=%s", exit, out)
	}
	f := seen()[0].Body["field"]
	if f["parent_field_id"] != "rep1" || len(f) != 1 {
		t.Errorf("move in body = %v", seen()[0].Body)
	}

	// Out to the top level: parent_field_id is sent as null.
	if exit, out, _ := runForms(t, srv, "fields", "update", "c1", "--form-id", "form1", "--top-level", "--json"); exit != 0 {
		t.Fatalf("move out: exit=%d out=%s", exit, out)
	}
	f = seen()[1].Body["field"]
	if v, sent := f["parent_field_id"]; !sent || v != nil || len(f) != 1 {
		t.Errorf("move out body = %v", seen()[1].Body)
	}

	// Refused before any request.
	n := len(seen())
	for _, args := range [][]string{
		{"fields", "update", "c1", "--form-id", "form1", "--parent-id", "", "--json"},
		{"fields", "update", "c1", "--form-id", "form1", "--parent-id", "rep1", "--top-level", "--json"},
		{"fields", "update", "c1", "--form-id", "form1", "--top-level", "--column-index", "1", "--json"},
		{"fields", "update", "c1", "--form-id", "form1", "--column-index", "-1", "--json"},
		{"fields", "update", "c1", "--form-id", "form1", "--column-index", "x", "--json"},
	} {
		if exit, out, _ := runForms(t, srv, args...); exit != 2 || !strings.Contains(out, "validation_failed") {
			t.Errorf("%v: exit=%d out=%s", args, exit, out)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused update reached the server: %+v", seen()[n:])
	}
}

// TestFieldsListShowsTheTree: a container's fields follow it, indented,
// a columns child's column after its position; a field whose parent is
// not a top-level field of the list stays at the top level.
func TestFieldsListShowsTheTree(t *testing.T) {
	const list = `{"data":[` +
		`{"id":"c2","type":"email","label":"Email","required":false,"position":2,"parent_field_id":"rep1","column_index":0,"config":{}},` +
		`{"id":"top1","type":"short_text","label":"Company","required":true,"position":1,"parent_field_id":null,"column_index":null,"config":{}},` +
		`{"id":"c1","type":"short_text","label":"Name","required":true,"position":1,"parent_field_id":"rep1","column_index":0,"config":{}},` +
		`{"id":"rep1","type":"repeater","label":"Attendees","required":false,"position":2,"parent_field_id":null,"column_index":null,"config":{"min_rows":1}},` +
		`{"id":"col1","type":"columns","label":"","required":false,"position":3,"parent_field_id":null,"column_index":null,"config":{"column_count":2}},` +
		`{"id":"k2","type":"short_text","label":"Last","required":false,"position":1,"parent_field_id":"col1","column_index":1,"config":{}},` +
		`{"id":"k1","type":"short_text","label":"First","required":false,"position":1,"parent_field_id":"col1","column_index":0,"config":{}},` +
		`{"id":"lost","type":"short_text","label":"Orphan","required":false,"position":4,"parent_field_id":"gone","column_index":0,"config":{}},` +
		`{"id":"deep","type":"short_text","label":"Nested","required":false,"position":5,"parent_field_id":"c1","column_index":0,"config":{}}` +
		`]}`
	srv, _ := fieldsServer(t, 200, list)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, _ := runForms(t, srv, "fields", "list", "--form-id", "form1")
	if exit != 0 {
		t.Fatalf("exit=%d", exit)
	}
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		ids = append(ids, line)
	}
	order := []string{"top1", "rep1", "c1", "c2", "col1", "k1", "k2", "lost", "deep"}
	if len(ids) != len(order) {
		t.Fatalf("rows:\n%s", out)
	}
	for i, id := range order {
		if !strings.Contains(ids[i], " "+id+" ") {
			t.Errorf("row %d is not %s:\n%s", i, id, out)
		}
	}
	for _, want := range []string{`(?m)^  1\s+c1 `, `(?m)^  2\s+c2 `, `(?m)^  1 c0\s+k1 `, `(?m)^  1 c1\s+k2 `, `(?m)^4\s+lost `, `(?m)^2\s+rep1\s+repeater `} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("list lacks %s:\n%s", want, out)
		}
	}

	_, out, _ = runForms(t, srv, "fields", "list", "--form-id", "form1", "--json")
	if !strings.Contains(out, `"parent_field_id":"rep1","column_index":0`) || !strings.Contains(out, `"parent_field_id":null,"column_index":null`) {
		t.Errorf("--json lacks parent_field_id/column_index:\n%s", out)
	}
}
