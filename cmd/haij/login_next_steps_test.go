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

	"github.com/uppereight/haij-cli/internal/authcmd"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #137, #135 and #138: what `haij auth login` suggests to run
// next. No request leaves the test, whatever server a line names, so a line
// without --base-url is tested too.

// loginServer needs quotes in a shell, as an address may; loginAt is the
// flag that names it, as a suggested command spells it.
const (
	loginServer = "https://haij.example.com/~acme"
	loginAt     = " --base-url 'https://haij.example.com/~acme'"
)

// loginFake stands in for the network and answers as haij does. Its text
// says what becomes of the login.
type loginFake string

func (how loginFake) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := 200, `{"data":{"company_id":"c1","company_slug":"acme","plan":"advanced","scopes":["read"],"cli":true}}`
	switch call := r.URL.Path[strings.LastIndex(r.URL.Path, "/"):]; {
	case call == "/code" && how == "no browser sign-in":
		status, body = 404, `{}`
	case call == "/code":
		body = `{"device_code":"d","user_code":"u","verification_uri":"https://haij.example.com/device","interval":1,"expires_in":1}`
	case call == "/token" && r.Method == http.MethodPost:
		status, body = 400, `{"error":"`+map[loginFake]string{
			"denied": "access_denied", "expired": "expired_token", "unanswered": "authorization_pending"}[how]+`"}`
	case call == "/token": // haij revokes no pasted key from here
		status, body = 400, `{"error":"unsupported_token_type"}`
	case call == "/whoami" && how == "rejected key":
		status, body = 401, `{"error":{"code":"unauthorized","message":"Invalid or revoked API key."}}`
	}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.WriteHeader(status)
	_, _ = io.WriteString(rec, body)
	return rec.Result(), nil
}

// loginHome gives the test a config folder of its own, with cfg in it.
func loginHome(t *testing.T, cfg *profile.Config) {
	t.Helper()
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	if cfg == nil {
		return
	}
	if err := profile.Save(cfg); err != nil {
		t.Fatal(err)
	}
}

// loginResult is what one login came to.
type loginResult struct {
	exit    int
	code    string   // the error's
	message string   // the error's, or the summary of a login that succeeded
	steps   []string // the commands to run next
}

// runLogin runs `haij auth login <args> --json` with named as the --profile
// of the line, which main hands over the same way.
func runLogin(t *testing.T, how loginFake, named string, args ...string) loginResult {
	t.Helper()
	network := http.DefaultTransport
	http.DefaultTransport = how
	opener := authcmd.SetDeviceFlowBrowserOpener(func(string) error { return nil })
	defer func() {
		http.DefaultTransport = network
		authcmd.SetDeviceFlowBrowserOpener(opener)
	}()
	defer envelope.NameProfile(named)()

	var stdout, stderr bytes.Buffer
	got := loginResult{exit: authcmd.Run(append([]string{"login"}, args...), named, true, &stdout, &stderr)}
	var env struct {
		Summary     string                `json:"summary"`
		Breadcrumbs []envelope.Breadcrumb `json:"breadcrumbs"`
		Error       *envelope.Error       `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("haij auth login %q: %v\n%s%s", args, err, stdout.String(), stderr.String())
	}
	got.message = env.Summary
	if env.Error != nil {
		got.code, got.message = env.Error.Code, env.Error.Message
	}
	for _, b := range env.Breadcrumbs {
		got.steps = append(got.steps, b.Cmd)
	}
	return got
}

// TestLoginStepsKeepBaseURL: a browser sign-in that --base-url sent to
// another server, and that came to nothing, suggests commands for that
// server (#137). Without --base-url they stay as they were.
func TestLoginStepsKeepBaseURL(t *testing.T) {
	loginHome(t, nil)
	there := []string{"--base-url", loginServer}
	for _, tc := range []struct {
		how   loginFake
		named string
		args  []string
		exit  int
		code  string
		step  string
		again string // the command inside the message
	}{
		{"no browser sign-in", "", nil, 2, "missing_api_key", "haij auth login --profile default --api-key haij_xxxx", ""},
		{"no browser sign-in", "", there, 2, "missing_api_key", "haij auth login --profile default" + loginAt + " --api-key haij_xxxx", ""},
		{"no browser sign-in", "acme staging", there, 2, "missing_api_key", "haij auth login --profile 'acme staging'" + loginAt + " --api-key haij_xxxx", ""},
		{"denied", "", nil, 1, "device_flow_failed", "haij auth login --api-key haij_xxxx", ""},
		{"denied", "", there, 1, "device_flow_failed", "haij auth login" + loginAt + " --api-key haij_xxxx", ""},
		{"denied", "", []string{"--base-url=https://haij.example.com"}, 1, "device_flow_failed", "haij auth login --base-url https://haij.example.com --api-key haij_xxxx", ""},
		{"denied", "acme staging", there, 1, "device_flow_failed", "haij --profile 'acme staging' auth login" + loginAt + " --api-key haij_xxxx", ""},
		{"expired", "", nil, 1, "device_flow_failed", "haij auth login --api-key haij_xxxx", "re-run `haij auth login`"},
		{"expired", "", there, 1, "device_flow_failed", "haij auth login" + loginAt + " --api-key haij_xxxx", "re-run `haij auth login" + loginAt + "`"},
		{"expired", "acme staging", there, 1, "device_flow_failed", "haij --profile 'acme staging' auth login" + loginAt + " --api-key haij_xxxx", "re-run `haij --profile 'acme staging' auth login" + loginAt + "`"},
		{"unanswered", "", there, 1, "device_flow_failed", "haij auth login" + loginAt + " --api-key haij_xxxx", "re-run `haij auth login" + loginAt + "`"},
	} {
		got := runLogin(t, tc.how, tc.named, tc.args...)
		if got.exit != tc.exit || got.code != tc.code {
			t.Errorf("%s, --profile %q, %q: exit=%d code=%q, want %d %q", tc.how, tc.named, tc.args, got.exit, got.code, tc.exit, tc.code)
		}
		if want := []string{tc.step}; !reflect.DeepEqual(got.steps, want) {
			t.Errorf("%s, --profile %q, %q: next steps %q, want %q", tc.how, tc.named, tc.args, got.steps, want)
		}
		if !strings.Contains(got.message, tc.again) {
			t.Errorf("%s, --profile %q, %q: want %q in %q", tc.how, tc.named, tc.args, tc.again, got.message)
		}
	}
}

// TestLoginRejectedKeySteps: a key that haij rejects is answered with where
// a new one is made, a sign-in that can be run as it stands, and haij doctor
// (#135). The sign-in goes to the server the line named (#137).
func TestLoginRejectedKeySteps(t *testing.T) {
	loginHome(t, nil)
	for _, tc := range []struct {
		named string
		args  []string
		steps []string
	}{
		{"", nil, []string{"haij auth login --profile default", "haij doctor"}},
		{"", []string{"--base-url", loginServer}, []string{"haij auth login --profile default" + loginAt, "haij doctor"}},
		{"acme staging", []string{"--base-url", loginServer}, []string{"haij auth login --profile 'acme staging'" + loginAt, "haij --profile 'acme staging' doctor"}},
	} {
		got := runLogin(t, "rejected key", tc.named, append([]string{"--api-key", "haij_bad"}, tc.args...)...)
		if got.exit != 4 || got.code != "unauthorized" {
			t.Errorf("--profile %q, %q: exit=%d code=%q, want 4 unauthorized", tc.named, tc.args, got.exit, got.code)
		}
		if want := "make a new key in haij under Settings → API keys"; !strings.Contains(got.message, want) {
			t.Errorf("--profile %q, %q: want %q in %q", tc.named, tc.args, want, got.message)
		}
		if !reflect.DeepEqual(got.steps, tc.steps) {
			t.Errorf("--profile %q, %q: next steps %q, want %q", tc.named, tc.args, got.steps, tc.steps)
		}
	}
}

// TestLoginNamesProfileItWrote: a login without --profile writes the profile
// default, whatever profile is selected, and every command it suggests names
// that one (#138). The two about the key it replaced do so only when that
// key is known to be of the same workspace (#106).
func TestLoginNamesProfileItWrote(t *testing.T) {
	for _, tc := range []struct {
		named   string // the --profile of the line
		written string // the profile that the login writes, as a shell word
		slug    string // the workspace of the key that it replaces
		keys    string // what the two commands about that key start with
	}{
		{"", "default", "acme", "haij --profile default"},
		{"", "default", "other", "haij"},
		{"", "default", "", "haij"}, // not known
		{"acme staging", "'acme staging'", "acme", "haij --profile 'acme staging'"},
	} {
		loginHome(t, &profile.Config{DefaultProfile: "main", Profiles: map[string]*profile.Profile{
			"main":                        {BaseURL: loginServer, Token: "haij_main", CompanySlug: "main"},
			strings.Trim(tc.written, "'"): {BaseURL: loginServer, Token: "haij_old", CompanySlug: tc.slug},
		}})
		t.Setenv("HAIJ_PROFILE", "main")
		got := runLogin(t, "accepted key", tc.named, "--api-key", "haij_new", "--base-url", loginServer)
		if got.exit != 0 {
			t.Errorf("--profile %q: exit=%d, want success: %s", tc.named, got.exit, got.message)
		}
		if want := []string{"haij auth whoami --profile " + tc.written + " --json", "haij --profile " + tc.written + " doctor",
			"haij --profile " + tc.written + " forms list"}; !reflect.DeepEqual(got.steps, want) {
			t.Errorf("--profile %q: next steps %q, want %q", tc.named, got.steps, want)
		}
		if want := "with `" + tc.keys + " apikeys revoke <id>` from a profile that is still signed in (`" + tc.keys + " apikeys list` shows its prefix)"; !strings.Contains(got.message, want) {
			t.Errorf("--profile %q, a key of workspace %q replaced: want %q in %q", tc.named, tc.slug, want, got.message)
		}
	}
}
