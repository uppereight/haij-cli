package formscmd

import (
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
)

const formWithSaveProgress = `{"data":{"id":"form1","title":"T","description":"","status":"draft","display_mode":"all_on_page","save_progress_on_device":true}}`

// TestFormsSaveProgressOnDevice pins #70 (haij#2634): the flag's forms
// reach form.save_progress_on_device as a boolean; left out, nothing is
// sent, so the stored value stays; get prints it.
func TestFormsSaveProgressOnDevice(t *testing.T) {
	srv, seen := fieldsServer(t, 200, formWithSaveProgress)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	cases := []struct {
		args []string
		want any // the value sent; nil means the key is left out
	}{
		{[]string{"update", "form1", "--save-progress-on-device"}, true},
		{[]string{"update", "form1", "--save-progress-on-device=false"}, false},
		{[]string{"update", "form1", "--save-progress-on-device=true"}, true},
		{[]string{"update", "--save-progress-on-device", "false", "form1"}, false},
		{[]string{"update", "--save-progress-on-device", "form1"}, true}, // bare, then the id
		{[]string{"update", "form1", "--title", "T"}, nil},
	}
	for i, tc := range cases {
		if exit, _, errOut := runForms(t, srv, tc.args...); exit != 0 {
			t.Fatalf("%v: exit=%d stderr=%s", tc.args, exit, errOut)
		}
		r := seen()[i]
		if r.Path != "/api/v1/forms/form1" {
			t.Errorf("%v: path %s", tc.args, r.Path)
		}
		got, sent := r.Body["form"]["save_progress_on_device"]
		if tc.want == nil && sent {
			t.Errorf("%v: sent save_progress_on_device=%v although not given", tc.args, got)
		}
		if tc.want != nil && got != tc.want {
			t.Errorf("%v: sent %v (present=%v), want %v", tc.args, got, sent, tc.want)
		}
	}

	// The flag alone is something to update; a bad value is refused first.
	n := len(seen())
	exit, out, _ := runForms(t, srv, "update", "form1", "--save-progress-on-device=maybe", "--json")
	if exit != 2 || !strings.Contains(out, `"validation_failed"`) || len(seen()) != n {
		t.Errorf("bad value: exit=%d requests=%d out=%s", exit, len(seen())-n, out)
	}

	exit, out, _ = runForms(t, srv, "get", "form1")
	if exit != 0 || !strings.Contains(out, "display_mode: all_on_page\nsave_progress_on_device: true\n") {
		t.Errorf("get output:\n%s", out)
	}
	exit, out, _ = runForms(t, srv, "get", "form1", "--json")
	if exit != 0 || !strings.Contains(out, `"save_progress_on_device":true`) {
		t.Errorf("get --json:\n%s", out)
	}
}

// TestFormsCreateSaveProgressOnDevice: create sends it when given and is
// keyed by it, so turning it on is a different create; without it the
// key is the one a create had before #70.
func TestFormsCreateSaveProgressOnDevice(t *testing.T) {
	srv, seen := fieldsServer(t, 201, formWithSaveProgress)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	for _, args := range [][]string{
		{"create", "--title", "T", "--save-progress-on-device"},
		{"create", "--title", "T", "--save-progress-on-device=false"},
		{"create", "--title", "T"},
	} {
		if exit, _, errOut := runForms(t, srv, args...); exit != 0 {
			t.Fatalf("%v: exit=%d stderr=%s", args, exit, errOut)
		}
	}
	r := seen()
	if r[0].Body["form"]["save_progress_on_device"] != true || r[1].Body["form"]["save_progress_on_device"] != false {
		t.Errorf("bodies = %v / %v", r[0].Body, r[1].Body)
	}
	if _, sent := r[2].Body["form"]["save_progress_on_device"]; sent {
		t.Errorf("create without the flag sent it: %v", r[2].Body)
	}
	if r[0].Key == r[1].Key || r[1].Key == r[2].Key || r[0].Key == r[2].Key {
		t.Errorf("keys do not follow the flag: %q %q %q", r[0].Key, r[1].Key, r[2].Key)
	}
	if want := client.IdempotencyKey("default", "forms.create", []string{"--title=T"}); r[2].Key != want {
		t.Errorf("plain create key = %q, want the key it had before #70 (%q)", r[2].Key, want)
	}
}
