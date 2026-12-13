package formscmd

import (
	"strings"
	"testing"
)

// Tests for #52 (haij#2586): forms delete removes a form for good, and
// only with --yes.

func TestFormsDeleteNeedsYes(t *testing.T) {
	srv, seen := fieldsServer(t, 200, `{"data":{"id":"form1","deleted":true}}`)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"delete", "form1", "--json"}, "confirmation_required"},
		{[]string{"delete", "--id", "form1", "--json"}, "confirmation_required"},
		{[]string{"delete", "--yes", "--json"}, "missing_form_id"},
	} {
		exit, out, _ := runForms(t, srv, c.args...)
		if exit != 2 || !strings.Contains(out, `"code":"`+c.code+`"`) {
			t.Errorf("%v: exit=%d out=%s", c.args, exit, out)
		}
	}
	_, out, _ := runForms(t, srv, "delete", "form1", "--json")
	for _, want := range []string{"cannot be undone", "haij forms archive form1", "haij forms delete form1 --yes"} {
		if !strings.Contains(out, want) {
			t.Errorf("refusal lacks %q: %s", want, out)
		}
	}
	if n := len(seen()); n != 0 {
		t.Errorf("a refused delete sent %d request(s)", n)
	}
	// --help answers without --yes.
	if exit, out, _ := runForms(t, srv, "delete", "--help"); exit != 0 || !strings.Contains(out, "delete    Delete a form for good") {
		t.Errorf("--help: exit=%d out=%s", exit, out)
	}
}

func TestFormsDelete(t *testing.T) {
	srv, seen := fieldsServer(t, 200, `{"data":{"id":"form1","deleted":true}}`)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, errOut := runForms(t, srv, "delete", "form1", "--yes")
	if exit != 0 || out != "Deleted form form1 for good\n" {
		t.Fatalf("exit=%d out=%q err=%q", exit, out, errOut)
	}
	r := seen()[0]
	if r.Method != "POST" || r.Path != "/api/v1/forms/form1/deletion" || r.Key != "" {
		t.Errorf("request = %+v (no derived Idempotency-Key, #47)", r)
	}

	_, out, _ = runForms(t, srv, "delete", "--yes", "--id=form1", "--idempotency-key", "k1", "--json")
	if !strings.Contains(out, `"data":{"id":"form1","deleted":true}`) || !strings.Contains(out, `"summary":"Deleted form form1 for good"`) {
		t.Errorf("--json = %s", out)
	}
	if k := seen()[1].Key; k != "k1" {
		t.Errorf("Idempotency-Key = %q, want k1", k)
	}
}

// TestFormsDeleteRefused: haij's 422 for an app's form and 404 for a
// form that is gone reach the user as they are.
func TestFormsDeleteRefused(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		code   string
		exit   int
	}{
		{422, `{"error":{"code":"invalid_state","message":"This form belongs to the Withdrawal Button app. Uninstall the app to remove it."}}`, "invalid_state", 1},
		{404, `{"error":{"code":"not_found","message":"Form not found."}}`, "not_found", 5},
	} {
		srv, _ := fieldsServer(t, c.status, c.body)
		configHome(t)
		writeProfile(t, srv.URL, "test-token")
		exit, out, _ := runForms(t, srv, "delete", "form1", "--yes", "--json")
		if exit != c.exit || !strings.Contains(out, `"code":"`+c.code+`"`) {
			t.Errorf("%d: exit=%d out=%s", c.status, exit, out)
		}
		if c.status == 422 && !strings.Contains(out, "Uninstall the app") {
			t.Errorf("422 message lost: %s", out)
		}
	}
}
