package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/idemfake"
	"github.com/uppereight/haij-cli/internal/profile"
	"github.com/uppereight/haij-cli/internal/templatescmd"
	"github.com/uppereight/haij-cli/internal/workflowscmd"
)

// Tests for #105: a create derives its Idempotency-Key from the values it
// sends. Two different creates never share a key, which haij refuses for
// 24 hours, and the same create always has the same one.

// createKeyRun runs `haij <family> <args> --json`.
func createKeyRun(family string, args []string, stdout, stderr io.Writer, factory func(*profile.Profile, string) *client.Client) int {
	switch family {
	case "forms":
		return formscmd.RunWith(args, "", true, stdout, stderr, factory)
	case "workflows":
		return workflowscmd.RunWith(args, "", true, stdout, stderr, factory)
	case "templates":
		return templatescmd.RunWith(args, "", true, stdout, stderr, factory)
	default:
		return casescmd.RunWith(args, "", true, stdout, stderr, factory)
	}
}

// createKeySecond runs two creates against one fake haij with an
// Idempotency-Key cache and says what became of the second: "created",
// "replayed" (haij answered with the first one's record) or the code it
// was refused with.
func createKeySecond(t *testing.T, family string, first, second []string) string {
	t.Helper()
	srv := httptest.NewServer(idemfake.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"data":{"id":"r1","status":"draft"}}`)
	})))
	defer srv.Close()

	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	if err := profile.Save(&profile.Config{
		DefaultProfile: "default",
		Profiles:       map[string]*profile.Profile{"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"}},
	}); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	factory := func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}

	run := func(args []string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		exit := createKeyRun(family, append([]string{"create"}, args...), &stdout, &stderr, factory)
		var env struct {
			OK       bool `json:"ok"`
			Replayed bool `json:"replayed"`
			Error    struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("%s create %q: exit=%d, not an envelope: %v\n%s%s", family, args, exit, err, stdout.String(), stderr.String())
		}
		switch {
		case env.Replayed:
			return "replayed"
		case env.OK:
			return "created"
		}
		return env.Error.Code
	}
	if got := run(first); got != "created" {
		t.Fatalf("the first, %s create %q: %s", family, first, got)
	}
	return run(second)
}

// createKeyFlags are the flags of each create whose value is sent, with
// two values apiece, and the flags the command needs besides.
var createKeyFlags = []struct {
	family string
	needs  []string
	flags  [][3]string
}{
	{"forms", []string{"--title", "T"}, [][3]string{
		{"--title", "A", "B"},
		{"--description", "A", "B"},
		{"--display-mode", "hybrid", "all_on_page"},
		{"--save-progress-on-device", "true", "false"},
	}},
	{"workflows", []string{"--name", "N", "--trigger-type", "form_submission"}, [][3]string{
		{"--name", "A", "B"},
		{"--trigger-type", "A", "B"},
		{"--form-id", "f1", "f2"},
	}},
	{"templates", []string{"--name", "N", "--brief", "X"}, [][3]string{
		{"--name", "A", "B"},
		{"--brief", "A", "B"},
		{"--category", "marketing", "transactional"},
		{"--locale", "en", "sv"},
		{"--form-id", "f1", "f2"},
		{"--use-company-layout", "true", "false"},
	}},
}

// TestCreateKeyFollowsSentValues: of a flag given twice the last value is
// sent, so that value alone is in the key, whatever stood before it.
func TestCreateKeyFollowsSentValues(t *testing.T) {
	for _, c := range createKeyFlags {
		for _, f := range c.flags {
			flag, a, b := f[0], f[1], f[2]
			with := func(values ...string) []string {
				args := append([]string(nil), c.needs...)
				for _, v := range values {
					args = append(args, flag, v)
				}
				return args
			}
			for _, tc := range []struct {
				name          string
				first, second []string
				want          string
			}{
				{"given twice, then swapped", with(a, b), with(b, a), "created"},
				{"given twice, then once", with(a, b), with(b), "replayed"},
				{"the same command twice", with(a), with(a), "replayed"},
				{"another value", with(a), with(b), "created"},
				{"left out, then given", with(), with(a), "created"},
			} {
				t.Run(c.family+" "+flag+" "+tc.name, func(t *testing.T) {
					if got := createKeySecond(t, c.family, tc.first, tc.second); got != tc.want {
						t.Errorf("%q after %q: %s, want %s", tc.second, tc.first, got, tc.want)
					}
				})
			}
		}
	}
}

// TestCreateKeyPairs: the pairs the flag table does not reach.
func TestCreateKeyPairs(t *testing.T) {
	for _, tc := range []struct {
		name, family  string
		first, second []string
		want          string
	}{
		{"values swapped between flags", "forms", []string{"--title", "A", "--description", "B"}, []string{"--title", "B", "--description", "A"}, "created"},
		{"values swapped between flags", "workflows", []string{"--name", "A", "--trigger-type", "B"}, []string{"--name", "B", "--trigger-type", "A"}, "created"},
		{"values swapped between flags", "templates", []string{"--name", "A", "--brief", "B"}, []string{"--name", "B", "--brief", "A"}, "created"},
		{"an empty value is not sent", "forms", []string{"--title", "T"}, []string{"--title", "T", "--description", ""}, "replayed"},
		{"a switch given twice", "templates", []string{"--name", "N", "--brief", "X", "--rating"}, []string{"--name", "N", "--brief", "X", "--rating", "--rating"}, "replayed"},
		{"a switch left out, then given", "templates", []string{"--name", "N", "--brief", "X"}, []string{"--name", "N", "--brief", "X", "--rating"}, "created"},
		{"a line that reads like another flag", "forms", []string{"--title", "T", "--description", "x", "--display-mode", "hybrid"}, []string{"--title", "T", "--description", "x\narg:--display-mode=hybrid"}, "created"},
		{"a line that reads like another flag", "templates", []string{"--name", "N", "--brief", "x", "--category", "marketing"}, []string{"--name", "N", "--brief", "x\narg:--category=marketing"}, "created"},
		{"a line that reads like another flag", "cases", []string{"--subject", "S", "--body", "x", "--priority", "p1"}, []string{"--subject", "S", "--body", "x\narg:--priority=p1"}, "created"},
		{"the same lines twice", "cases", []string{"--subject", "S", "--body", "x\ny"}, []string{"--subject", "S", "--body", "x\ny"}, "replayed"},
		{"an empty value is not sent", "workflows", []string{"--name", "N", "--trigger-type", "manual"}, []string{"--name", "N", "--trigger-type", "manual", "--form-id", ""}, "replayed"},
		{"an empty value is not sent", "templates", []string{"--name", "N", "--brief", "X"}, []string{"--name", "N", "--brief", "X", "--category", "", "--locale", "", "--form-id", "", "--use-company-layout", ""}, "replayed"},
		{"the key it had in 0.14.7", "workflows", []string{"--name", "N", "--trigger-type", "manual"}, []string{"--name", "N", "--trigger-type", "manual", "--idempotency-key", "haij-cli-9e5a3fceba0454e342105bfb5907c217"}, "replayed"},
	} {
		t.Run(tc.family+" "+tc.name, func(t *testing.T) {
			if got := createKeySecond(t, tc.family, tc.first, tc.second); got != tc.want {
				t.Errorf("%q after %q: %s, want %s", tc.second, tc.first, got, tc.want)
			}
		})
	}
}

// TestCreateKeyStaysAcrossUpdate: a create gives the key it gave in
// 0.14.7, also with a value of several lines, so a rerun across the update
// finds the first record. With another key here it makes a second one.
func TestCreateKeyStaysAcrossUpdate(t *testing.T) {
	const want = "haij-cli-e42af554bbd5357ffaaf98504d17ec17"
	if got := client.IdempotencyKey("default", "forms.create", []string{"--title=T", "--description=one\ntwo"}); got != want {
		t.Errorf("key = %s, want %s", got, want)
	}
}
