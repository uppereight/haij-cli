package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #113: the next steps after a refused form write follow the
// error code. A 403 that a person settles in haij is not a missing scope,
// and a full plan is not a broken setup.

const (
	formNextStepURL     = "https://app.haij.eu/c/acme/forms/f1/edit"
	formNextStepMessage = "Nothing was saved: a member makes this change in haij, after Confirm it's you: " + formNextStepURL
)

// formNextStepCommand is one haij forms command and the only request it
// may send.
type formNextStepCommand struct {
	name    string
	args    []string
	request string
}

// formNextStepWrites are the commands haij can refuse with confirm_in_app.
func formNextStepWrites() []formNextStepCommand {
	return []formNextStepCommand{
		{"fields add", []string{"fields", "add", "--form-id", "f1", "--type", "hidden", "--label", "Ref"}, "POST /api/v1/forms/f1/fields"},
		{"fields update", []string{"fields", "update", "x1", "--form-id", "f1", "--label", "Ref"}, "PATCH /api/v1/forms/f1/fields/x1"},
		{"fields remove", []string{"fields", "remove", "x1", "--form-id", "f1"}, "DELETE /api/v1/forms/f1/fields/x1"},
		{"update", []string{"update", "f1", "--display-mode", "hybrid"}, "PATCH /api/v1/forms/f1"},
		{"pages remove", []string{"pages", "remove", "p1", "--form-id", "f1"}, "DELETE /api/v1/forms/f1/pages/p1"},
	}
}

// formNextStepLimited are the commands haij can refuse with
// payment_required.
func formNextStepLimited() []formNextStepCommand {
	return []formNextStepCommand{
		{"create", []string{"create", "--title", "Lead"}, "POST /api/v1/forms"},
		{"restore", []string{"restore", "f1"}, "DELETE /api/v1/forms/f1/archival"},
		{"publish", []string{"publish", "f1"}, "POST /api/v1/forms/f1/publication"},
	}
}

// formNextStepOthers are the forms commands that call haij and make no
// form.
func formNextStepOthers() []formNextStepCommand {
	return append(formNextStepWrites(), []formNextStepCommand{
		{"list", []string{"list"}, "GET /api/v1/forms"},
		{"get", []string{"get", "f1"}, "GET /api/v1/forms/f1"},
		{"publish", []string{"publish", "f1"}, "POST /api/v1/forms/f1/publication"},
		{"unpublish", []string{"unpublish", "f1"}, "DELETE /api/v1/forms/f1/publication"},
		{"archive", []string{"archive", "f1"}, "POST /api/v1/forms/f1/archival"},
		{"restore", []string{"restore", "f1"}, "DELETE /api/v1/forms/f1/archival"},
		{"delete", []string{"delete", "f1", "--yes"}, "POST /api/v1/forms/f1/deletion"},
		{"fields list", []string{"fields", "list", "--form-id", "f1"}, "GET /api/v1/forms/f1/fields"},
		{"pages list", []string{"pages", "list", "--form-id", "f1"}, "GET /api/v1/forms/f1/pages"},
		{"pages add", []string{"pages", "add", "--form-id", "f1", "--title", "Two"}, "POST /api/v1/forms/f1/pages"},
		{"pages update", []string{"pages", "update", "p1", "--form-id", "f1", "--title", "Two"}, "PATCH /api/v1/forms/f1/pages/p1"},
	}...)
}

// formNextStepBody is haij's error answer; details is left out when nil.
func formNextStepBody(t *testing.T, code, message string, details map[string]any) string {
	t.Helper()
	e := map[string]any{"code": code, "message": message}
	if details != nil {
		e["details"] = details
	}
	b, err := json.Marshal(map[string]any{"error": e})
	if err != nil {
		t.Fatalf("encode the answer: %v", err)
	}
	return string(b)
}

// formNextStepInApp is the refusal that names the page in haij.
func formNextStepInApp(t *testing.T, code string) string {
	t.Helper()
	return formNextStepBody(t, code, formNextStepMessage, map[string]any{"url": formNextStepURL})
}

// formNextStepRun runs haij forms with the command's args and extra
// against a fake haij that answers the command's request, and no other,
// with status and body. It returns the exit code, stdout and stderr.
func formNextStepRun(t *testing.T, c formNextStepCommand, status int, body string, extra ...string) (int, string, string) {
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
	seen := make(chan struct{}, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if got := r.Method + " " + r.URL.Path; got != c.request {
			t.Errorf("unexpected request %s, want %s", got, c.request)
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"not found"}}`)
			return
		}
		select {
		case seen <- struct{}{}:
		default:
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	factory := func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}
	args := append(append([]string{}, c.args...), extra...)
	var stdout, stderr bytes.Buffer
	exit := formscmd.RunWith(args, "", false, &stdout, &stderr, formscmd.ClientFactory(factory))
	if len(seen) == 0 {
		t.Errorf("haij forms %s never sent %s: stdout=%s stderr=%s", strings.Join(args, " "), c.request, stdout.String(), stderr.String())
	}
	return exit, stdout.String(), stderr.String()
}

// formNextStepCheckJSON runs the command with --json and wants the exit
// code, the error exactly as haij sent it, and exactly these breadcrumbs:
// a list, never null or a missing key.
func formNextStepCheckJSON(t *testing.T, c formNextStepCommand, status int, body string, wantExit int, wantCrumbs []any) {
	t.Helper()
	exit, stdout, stderr := formNextStepRun(t, c, status, body, "--json")
	if exit != wantExit {
		t.Errorf("exit = %d, want %d: stdout=%s stderr=%s", exit, wantExit, stdout, stderr)
	}
	var env, sent map[string]any
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("decode: %v\n%s", err, stdout)
	}
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatalf("decode the answer: %v\n%s", err, body)
	}
	if env["ok"] != false {
		t.Errorf("ok = %v, want false", env["ok"])
	}
	if !reflect.DeepEqual(env["error"], sent["error"]) {
		t.Errorf("error = %#v, want what haij sent: %#v", env["error"], sent["error"])
	}
	crumbs, ok := env["breadcrumbs"]
	if !ok || !reflect.DeepEqual(crumbs, any(wantCrumbs)) {
		t.Errorf("breadcrumbs = %#v (present: %t), want %#v", crumbs, ok, wantCrumbs)
	}
}

// formNextStepCrumb is a breadcrumb as decoded JSON.
func formNextStepCrumb(action, cmd string) any {
	return map[string]any{"action": action, "cmd": cmd}
}

// TestFormNextStepInAppJSON: no command settles it, so none is offered.
func TestFormNextStepInAppJSON(t *testing.T) {
	for _, c := range formNextStepWrites() {
		t.Run(c.name, func(t *testing.T) {
			formNextStepCheckJSON(t, c, http.StatusForbidden, formNextStepInApp(t, "confirm_in_app"), 3, []any{})
		})
	}
}

func TestFormNextStepOtherInAppCodesJSON(t *testing.T) {
	c := formNextStepWrites()[0] // fields add
	for _, code := range []string{"publish_in_app", "switch_on_in_app"} {
		t.Run(code+" "+c.name, func(t *testing.T) {
			formNextStepCheckJSON(t, c, http.StatusForbidden, formNextStepInApp(t, code), 3, []any{})
		})
	}
}

// TestFormNextStepInAppText: the message holds the page, once.
func TestFormNextStepInAppText(t *testing.T) {
	for _, c := range formNextStepWrites() {
		t.Run(c.name, func(t *testing.T) {
			exit, stdout, stderr := formNextStepRun(t, c, http.StatusForbidden, formNextStepInApp(t, "confirm_in_app"))
			if exit != 3 {
				t.Errorf("exit = %d, want 3", exit)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want it empty", stdout)
			}
			if want := "haij: " + formNextStepMessage + "\n"; stderr != want {
				t.Errorf("stderr = %q, want %q", stderr, want)
			}
		})
	}
}

// TestFormNextStepScopeJSON: a key without the write scope is a 403 too,
// and there the key is the thing to look at.
func TestFormNextStepScopeJSON(t *testing.T) {
	for _, c := range formNextStepWrites() {
		t.Run(c.name, func(t *testing.T) {
			body := formNextStepBody(t, "forbidden", "This API key does not have write scope.", nil)
			formNextStepCheckJSON(t, c, http.StatusForbidden, body, 3, []any{
				formNextStepCrumb("check entitlements", "haij doctor"),
				formNextStepCrumb("review API key scopes", "haij apikeys list --json"),
			})
		})
	}
}

func TestFormNextStepLimitJSON(t *testing.T) {
	for _, c := range formNextStepLimited() {
		t.Run(c.name, func(t *testing.T) {
			body := formNextStepBody(t, "payment_required", "Form limit reached for your plan.", nil)
			formNextStepCheckJSON(t, c, http.StatusPaymentRequired, body, 1, []any{
				formNextStepCrumb("list forms", "haij forms list"),
			})
		})
	}
}

// formNextStepInvalid are haij's two kinds of 422: a rejected value, with
// the fields in details, and a state that does not allow the change.
func formNextStepInvalid(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"validation_failed": formNextStepBody(t, "validation_failed", "Validation failed", map[string]any{"title": []any{"can't be blank"}}),
		"invalid_state":     formNextStepBody(t, "invalid_state", "The form's state does not allow this.", nil),
	}
}

// TestFormNextStepInvalidCreateJSON: running forms create again with
// another payload is the next step after its own 422.
func TestFormNextStepInvalidCreateJSON(t *testing.T) {
	c := formNextStepLimited()[0] // create
	for code, body := range formNextStepInvalid(t) {
		t.Run(code, func(t *testing.T) {
			formNextStepCheckJSON(t, c, http.StatusUnprocessableEntity, body, 1, []any{
				formNextStepCrumb("fix payload and retry", "haij forms create --title <non-empty>"),
			})
		})
	}
}

// TestFormNextStepInvalidOthersJSON (#129): a 422 on any other forms
// command suggests nothing, least of all making a form.
func TestFormNextStepInvalidOthersJSON(t *testing.T) {
	for _, c := range formNextStepOthers() {
		for code, body := range formNextStepInvalid(t) {
			t.Run(c.name+" "+code, func(t *testing.T) {
				formNextStepCheckJSON(t, c, http.StatusUnprocessableEntity, body, 1, []any{})
			})
		}
	}
}
