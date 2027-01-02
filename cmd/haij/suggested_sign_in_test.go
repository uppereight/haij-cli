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
	"github.com/uppereight/haij-cli/internal/contactscmd"
	"github.com/uppereight/haij-cli/internal/doctorcmd"
	"github.com/uppereight/haij-cli/internal/envcmd"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/linkcmd"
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
	text  string   // the error's message, or what haij doctor says about the token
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
	}[args[0]]
	var stdout, stderr bytes.Buffer
	got := signInAnswer{exit: family(args[1:], named, true, &stdout, &stderr)}
	var env struct {
		Data struct {
			Token struct{ Detail string } `json:"token"`
		} `json:"data"`
		Breadcrumbs []envelope.Breadcrumb `json:"breadcrumbs"`
		Error       *envelope.Error       `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("haij %s: %v\n%s%s", line, err, stdout.String(), stderr.String())
	}
	got.text = env.Data.Token.Detail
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
