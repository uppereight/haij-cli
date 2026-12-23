package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Review of #110: `haij forms update` without --json prints haij's
// fields_not_on_a_page warning on stderr, but not the fields it is about.
// haij's message does not hold them either: it points at the answer's
// field_ids ("the fields in field_ids are on none of its pages"), so a
// person reads a warning about fields that nothing on the screen names,
// while the help text says the warning "names them, on stderr".

// formUpdateTextIDsMessage is the message haij sends for two fields, word
// for word, as read in haij's source on 2026-12-23.
const formUpdateTextIDsMessage = "This form shows its fields page by page (display_mode: hybrid) and the fields in field_ids are on " +
	"none of its pages, so visitors never see them (count: 2). Set each one's form_page_id " +
	"to one of the form's pages (GET /api/v1/forms/{form_id}/pages); a field inside a columns or " +
	"repeater field is shown on that field's page and takes none of its own."

// formUpdateTextIDsRun runs `haij forms update f1 --display-mode hybrid`
// against a fake haij whose answer warns about fieldIDs, wants exit 0
// and returns stdout and stderr. fieldIDs is written as inside a JSON
// list.
func formUpdateTextIDsRun(t *testing.T, fieldIDs string) (string, string) {
	t.Helper()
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method+" "+r.URL.Path != "PATCH /api/v1/forms/f1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"not found"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"id":"f1","title":"T","status":"draft","display_mode":"hybrid"},`+
			`"warnings":[{"code":"fields_not_on_a_page","message":"`+formUpdateTextIDsMessage+`","count":2,"field_ids":[`+fieldIDs+`]}]}`)
	}))
	t.Cleanup(srv.Close)
	factory := func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}
	var stdout, stderr bytes.Buffer
	if exit := formscmd.RunWith([]string{"update", "f1", "--display-mode", "hybrid"}, "", false, &stdout, &stderr, formscmd.ClientFactory(factory)); exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// TestFormUpdateTextIDsNamesTheFields: the fields visitors never see are
// named on stderr, beside the warning that is about them.
func TestFormUpdateTextIDsNamesTheFields(t *testing.T) {
	const first, second = "019250f0-1c2e-7000-8000-00000000000a", "019250f0-1c2e-7000-8000-00000000000b"
	stdout, stderr := formUpdateTextIDsRun(t, `"`+first+`","`+second+`"`)
	if !strings.Contains(stderr, formUpdateTextIDsMessage) {
		t.Fatalf("stderr lacks the warning: %q", stderr)
	}
	for _, id := range []string{first, second} {
		if !strings.Contains(stderr, id) {
			t.Errorf("stderr warns about \"the fields in field_ids\" but does not name %s:\n%s", id, stderr)
		}
		if strings.Contains(stdout, id) {
			t.Errorf("stdout names %s; the warning and its fields belong on stderr:\n%s", id, stdout)
		}
	}
	if !strings.Contains(stdout, "Updated form f1") {
		t.Errorf("stdout lacks the result:\n%s", stdout)
	}
}

// TestFormUpdateTextIDsTerminalSafe: an id is text from the server, so an
// escape sequence in one does not reach the terminal.
func TestFormUpdateTextIDsTerminalSafe(t *testing.T) {
	stdout, stderr := formUpdateTextIDsRun(t, `"x1\u001b[31mred","x2"`)
	if strings.Contains(stdout+stderr, "\x1b") {
		t.Errorf("the output holds an ESC byte: stdout=%q stderr=%q", stdout, stderr)
	}
	for _, want := range []string{"x1?[31mred", "x2"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks the field %q:\n%s", want, stderr)
		}
	}
}
