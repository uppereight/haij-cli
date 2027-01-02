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
	"time"

	"github.com/uppereight/haij-cli/internal/authcmd"
	"github.com/uppereight/haij-cli/internal/contactscmd"
	"github.com/uppereight/haij-cli/internal/doctorcmd"
	"github.com/uppereight/haij-cli/internal/envcmd"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/linkcmd"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Tests for #145: a sign-in that haij suggests for a stored profile names
// that profile and, unless that is app.haij.eu, its server, so that it signs
// in the right one when it is pasted as it stands. No request leaves a test,
// whatever server a profile is on, so app.haij.eu is tested too.

// signInProfile and signInServer need quotes in a shell, as a name and an
// address may; signInAt is the flag that names the server. It is plain HTTP,
// because haij doctor opens a connection of its own to an HTTPS server.
const (
	signInProfile = "acme staging"
	signInServer  = "http://haij.example.com/~acme"
	signInAt      = " --base-url 'http://haij.example.com/~acme'"
)

// signInNetwork stands in for the network: haij refuses every key, but for
// one server that is down.
type signInNetwork struct{}

func (signInNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := http.StatusUnauthorized, `{"error":{"code":"unauthorized","message":"Invalid or revoked API key."}}`
	if r.URL.Host == "down.example.com" {
		status, body = http.StatusServiceUnavailable, `{"error":{"code":"unavailable","message":"Try again later."}}`
	}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.WriteHeader(status)
	_, _ = io.WriteString(rec, body)
	return rec.Result(), nil
}

// signInHome gives the test a config folder of its own, in which p is the
// selected profile, named signInProfile. Beside it stands `default`, the
// profile that a login without --profile writes.
func signInHome(t *testing.T, p profile.Profile) {
	t.Helper()
	for _, name := range []string{"HAIJ_API_KEY", "HAIJ_BASE_URL", "HAIJ_PROFILE", "HAIJ_SKIP_ENTITLEMENT_CHECK"} {
		t.Setenv(name, "")
	}
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_CWD", t.TempDir())
	if err := profile.Save(&profile.Config{DefaultProfile: signInProfile, Profiles: map[string]*profile.Profile{
		signInProfile: &p,
		"default":     {BaseURL: profile.DefaultBaseURL, Token: "haij_default"},
	}}); err != nil {
		t.Fatal(err)
	}
}

// signInAnswer is what one line came to.
type signInAnswer struct {
	exit  int
	code  string   // the error's
	text  string   // the error's message, what haij doctor says about the token, or a tool's answer
	steps []string // the commands to run next
}

// signInRun runs `haij <line> --json` with named as the --profile of the
// line, which main hands over the same way.
func signInRun(t *testing.T, named, line string) signInAnswer {
	t.Helper()
	network := http.DefaultTransport
	http.DefaultTransport = signInNetwork{}
	defer func() { http.DefaultTransport = network }()
	defer envelope.NameProfile(named)()

	args := strings.Fields(line)
	family := map[string]func([]string, string, bool, io.Writer, io.Writer) int{
		"auth": authcmd.Run, "contacts": contactscmd.Run, "doctor": doctorcmd.Run,
		"env": envcmd.Run, "forms": formscmd.Run, "link": linkcmd.Run,
		"mcp": func(args []string, named string, asJSON bool, stdout, stderr io.Writer) int {
			call := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"haij_list_forms","arguments":{}}}`)
			return mcpcmd.RunServe(args[1:], named, asJSON, call, stdout, stderr)
		},
	}[args[0]]
	var stdout, stderr bytes.Buffer
	got := signInAnswer{exit: family(args[1:], named, true, &stdout, &stderr)}
	var env struct {
		Data struct {
			Token struct{ Detail string } `json:"token"`
		} `json:"data"`
		Breadcrumbs []envelope.Breadcrumb `json:"breadcrumbs"`
		Error       *envelope.Error       `json:"error"`
		Result      struct {
			Content []struct{ Text string } `json:"content"`
		} `json:"result"` // a tool call of haij mcp serve
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("haij %s: %v\n%s%s", line, err, stdout.String(), stderr.String())
	}
	got.text = env.Data.Token.Detail
	for _, c := range env.Result.Content {
		got.text += c.Text
	}
	if env.Error != nil {
		got.code, got.text = env.Error.Code, env.Error.Message
	}
	for _, b := range env.Breadcrumbs {
		got.steps = append(got.steps, b.Cmd)
	}
	return got
}

// TestSignInNamesServer: the sign-in suggested for a profile without a key,
// and the one after a logout, go to the server of the profile. They always
// named the profile, and on app.haij.eu they stay as they were.
func TestSignInNamesServer(t *testing.T) {
	for server, at := range map[string]string{
		signInServer:                    signInAt,
		"https://haij.example.com:8443": " --base-url https://haij.example.com:8443",
		profile.DefaultBaseURL:          "",
		profile.DefaultBaseURL + "/":    "",
		"":                              "", // no address to name
	} {
		login := "haij auth login --profile 'acme staging'" + at
		for _, named := range []string{"", signInProfile} {
			doctor := envelope.WithProfile("haij doctor", named)
			for _, tc := range []struct {
				line, token string
				exit        int
				code        string
				step        string
			}{
				{"forms list", "", 1, "profile_not_authenticated", login + " --api-key <token>"},
				{"contacts list", "", 1, "profile_not_authenticated", login + " --api-key <token>"},
				{"env pull", "", 1, "profile_not_authenticated", login + " --api-key <token>"},
				{"link --default-form-id f1", "", 1, "profile_not_authenticated", login + " --api-key <token>"},
				{"auth whoami", "", 1, "profile_not_authenticated", doctor},
				{"auth entitlements", "", 1, "profile_not_authenticated", doctor},
				{"auth logout", "haij_old", 0, "", login},
			} {
				signInHome(t, profile.Profile{BaseURL: server, Token: tc.token})
				got := signInRun(t, named, tc.line)
				if got.exit != tc.exit || got.code != tc.code {
					t.Errorf("haij %s, --profile %q, on %q: exit=%d code=%q, want %d %q", tc.line, named, server, got.exit, got.code, tc.exit, tc.code)
				}
				if want := "has no token; run `" + login + "`"; tc.token == "" && !strings.HasSuffix(got.text, want) {
					t.Errorf("haij %s, --profile %q, on %q: want %q at the end of %q", tc.line, named, server, want, got.text)
				}
				if want := []string{tc.step}; !reflect.DeepEqual(got.steps, want) {
					t.Errorf("haij %s, --profile %q, on %q: next steps %q, want %q", tc.line, named, server, got.steps, want)
				}
			}
		}
	}
}

// TestSignInNamesProfile: after a refused key, for a profile without an
// address and in haij doctor, the suggested sign-in names the profile and
// its server. A line that names the profile puts it right after haij, and
// its sign-in for app.haij.eu stays as it was.
func TestSignInNamesProfile(t *testing.T) {
	checked := &profile.Entitlements{CLI: true, MCP: true, CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	for _, named := range []string{"", signInProfile} {
		login, doctor := "haij auth login --profile 'acme staging'", "haij doctor"
		if named != "" {
			login, doctor = "haij --profile 'acme staging' auth login", "haij --profile 'acme staging' doctor"
		}
		for _, tc := range []struct {
			line   string
			stored profile.Profile
			exit   int
			code   string
			text   string
			steps  []string
		}{
			// haij refuses the key, in the check before the command and in the command itself
			{"forms list", profile.Profile{BaseURL: signInServer, Token: "haij_old"}, 1, "entitlement_check_failed",
				"Invalid or revoked API key.", []string{doctor, login + signInAt + " --api-key <token>"}},
			{"contacts list", profile.Profile{BaseURL: signInServer, Token: "haij_old"}, 1, "entitlement_check_failed",
				"Invalid or revoked API key.", []string{doctor, login + signInAt + " --api-key <token>"}},
			{"forms list", profile.Profile{BaseURL: signInServer, Token: "haij_old", Entitlements: checked}, 4, "unauthorized",
				"Invalid or revoked API key.", []string{login + signInAt + " --api-key <token>", doctor}},
			{"forms list", profile.Profile{BaseURL: profile.DefaultBaseURL, Token: "haij_old"}, 1, "entitlement_check_failed",
				"Invalid or revoked API key.", []string{doctor, login + " --api-key <token>"}},
			{"contacts list", profile.Profile{BaseURL: profile.DefaultBaseURL, Token: "haij_old"}, 1, "entitlement_check_failed",
				"Invalid or revoked API key.", []string{doctor, login + " --api-key <token>"}},
			{"forms list", profile.Profile{BaseURL: profile.DefaultBaseURL, Token: "haij_old", Entitlements: checked}, 4, "unauthorized",
				"Invalid or revoked API key.", []string{login + " --api-key <token>", doctor}},
			// no address, so there is no server to name
			{"forms list", profile.Profile{Token: "haij_old", Entitlements: checked}, 1, "network_error",
				"client: base_url not configured (run `" + login + "`)", []string{doctor}},
			{"contacts list", profile.Profile{Token: "haij_old", Entitlements: checked}, 1, "network_error",
				"client: base_url not configured (run `" + login + "`)", []string{doctor}},
			{"env pull", profile.Profile{Token: "haij_old", Entitlements: checked}, 1, "network_error",
				"client: base_url not configured (run `" + login + "`)", []string{doctor}},
			{"auth entitlements", profile.Profile{Token: "haij_old"}, 1, "network_error",
				"client: base_url not configured (run `" + login + "`)", []string{doctor}},
			{"doctor", profile.Profile{BaseURL: signInServer}, 1, "",
				"token empty; run `" + login + signInAt + "`", []string{login + signInAt + " --api-key <token>"}},
			{"doctor", profile.Profile{}, 1, "",
				"token empty; run `" + login + "`", []string{login + " --api-key <token>"}},
		} {
			signInHome(t, tc.stored)
			got := signInRun(t, named, tc.line)
			if want := (signInAnswer{tc.exit, tc.code, tc.text, tc.steps}); !reflect.DeepEqual(got, want) {
				t.Errorf("haij %s, --profile %q, with %+v:\n got %+v\nwant %+v", tc.line, named, tc.stored, got, want)
			}
		}
	}
}

// TestSignInForNoStoredProfile: haij doctor names a selected profile that is
// not stored, whose server it does not know. When none is selected, or there
// is no config.json yet, a plain sign-in is right and stays.
func TestSignInForNoStoredProfile(t *testing.T) {
	signInHome(t, profile.Profile{BaseURL: signInServer, Token: "haij_old"})
	for _, tc := range []struct{ env, named, step string }{
		{"ghost ship", "", "haij auth login --profile 'ghost ship' --api-key <token>"},
		{"", "ghost ship", "haij --profile 'ghost ship' auth login --api-key <token>"},
	} {
		t.Setenv("HAIJ_PROFILE", tc.env)
		if got := signInRun(t, tc.named, "doctor"); !reflect.DeepEqual(got.steps, []string{tc.step}) {
			t.Errorf("haij doctor, HAIJ_PROFILE=%q, --profile %q: next steps %q, want %q", tc.env, tc.named, got.steps, tc.step)
		}
	}
	t.Setenv("HAIJ_PROFILE", "")
	plain := []string{"haij auth login --api-key <token>"}
	if err := profile.Save(&profile.Config{}); err != nil {
		t.Fatal(err)
	}
	if got := signInRun(t, "", "doctor"); !reflect.DeepEqual(got.steps, plain) {
		t.Errorf("haij doctor, no profile selected: next steps %q, want %q", got.steps, plain)
	}
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_PROFILE", signInProfile)
	if got := signInRun(t, "", "doctor"); !reflect.DeepEqual(got.steps, plain) {
		t.Errorf("haij doctor, no config.json: next steps %q, want %q", got.steps, plain)
	}
}

// TestNoSignInForEnvKey: the key in HAIJ_API_KEY outranks every stored
// profile, so no sign-in helps when haij refuses it or is down, and none is
// suggested. A stored profile with the name that haij gives to that
// key's profile is one like any other.
func TestNoSignInForEnvKey(t *testing.T) {
	signInHome(t, profile.Profile{})
	for _, tc := range []struct{ server, line, skip string }{ // skip leaves out the check before a command
		{signInServer, "forms list", ""},
		{signInServer, "contacts list", ""},
		{signInServer, "forms list", "1"},
		{signInServer, "contacts list", "1"},
		{"http://down.example.com", "forms list", ""},
		{"http://down.example.com", "contacts list", ""},
	} {
		t.Setenv("HAIJ_API_KEY", "haij_env")
		t.Setenv("HAIJ_BASE_URL", tc.server)
		t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", tc.skip)
		if got := signInRun(t, "", tc.line); got.exit == 0 || !reflect.DeepEqual(got.steps, []string{"haij doctor"}) {
			t.Errorf("haij %s on %s, HAIJ_SKIP_ENTITLEMENT_CHECK=%q: exit=%d, next steps %q, want only haij doctor", tc.line, tc.server, tc.skip, got.exit, got.steps)
		}
	}
	if err := profile.Save(&profile.Config{Profiles: map[string]*profile.Profile{
		profile.EnvProfileName: {BaseURL: signInServer, Token: "haij_old"},
	}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"haij --profile env doctor", "haij --profile env auth login" + signInAt + " --api-key <token>"}
	if got := signInRun(t, profile.EnvProfileName, "contacts list"); !reflect.DeepEqual(got.steps, want) {
		t.Errorf("haij contacts list --profile env, beside HAIJ_API_KEY: next steps %q, want %q", got.steps, want)
	}
}

// TestRefusedEnvKeyMessage: when haij refuses the key in HAIJ_API_KEY, the
// message says so, and that it has to be replaced there.
func TestRefusedEnvKeyMessage(t *testing.T) {
	signInHome(t, profile.Profile{BaseURL: signInServer, Token: "haij_old"})
	t.Setenv("HAIJ_API_KEY", "haij_env")
	t.Setenv("HAIJ_BASE_URL", signInServer)
	const want = "the key in HAIJ_API_KEY was refused: Invalid or revoked API key. " +
		"Replace it there with a new one, made in haij under Settings → API keys, or check HAIJ_BASE_URL"
	for _, tc := range []struct {
		line, skip string // skip leaves out the check before a command
		exit       int
		code       string
	}{
		{"forms list", "", 1, "entitlement_check_failed"},
		{"contacts list", "", 1, "entitlement_check_failed"},
		{"env pull", "", 1, "entitlement_check_failed"},
		{"forms list", "1", 4, "unauthorized"},
		{"contacts list", "1", 4, "unauthorized"},
		{"env pull", "1", 4, "unauthorized"},
		{"auth whoami", "", 4, "unauthorized"},
		{"auth entitlements", "", 4, "unauthorized"},
		{"mcp serve", "", 1, "entitlement_check_failed"},
		{"mcp serve", "1", 0, ""}, // it starts, and a tool gets the refusal
	} {
		t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", tc.skip)
		if got := signInRun(t, "", tc.line); got.exit != tc.exit || got.code != tc.code || got.text != want {
			t.Errorf("haij %s, HAIJ_SKIP_ENTITLEMENT_CHECK=%q: exit=%d code=%q %q, want %d %q %q", tc.line, tc.skip, got.exit, got.code, got.text, tc.exit, tc.code, want)
		}
	}
	// For a stored profile, and when haij is down, the message stays haij's.
	if got := signInRun(t, signInProfile, "contacts list"); got.text != "Invalid or revoked API key." {
		t.Errorf("haij contacts list --profile %q, beside HAIJ_API_KEY: %q", signInProfile, got.text)
	}
	t.Setenv("HAIJ_BASE_URL", "http://down.example.com")
	if got := signInRun(t, "", "contacts list"); got.text != "Try again later." {
		t.Errorf("haij contacts list, while haij is down: %q", got.text)
	}
}
