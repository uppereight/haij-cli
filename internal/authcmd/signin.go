package authcmd

// Browser sign-in's other half (#97): revoking a profile's key on the
// server when it is logged out or replaced, the User-Agent the sign-in
// page names the program by, and opening the browser at the page.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/profile"
)

// Version is the binary's version, which cmd/haij sets before Run; the
// User-Agent of every request login and logout send carries it.
var Version = "0.0.0-dev"

// userAgent names the program to haij: the browser sign-in page shows
// it beside the code, so the person approving knows what asks.
func userAgent() string {
	return fmt.Sprintf("haij-cli/%s (%s/%s)", Version, runtime.GOOS, runtime.GOARCH)
}

// revokeOutcome is what the server said to revoking a profile's key.
type revokeOutcome string

const (
	// revokeDone: the key was revoked (204).
	revokeDone revokeOutcome = "revoked"
	// revokeNotLoginKey: haij revokes only the keys browser sign-in made;
	// one pasted from Settings stays active (400 unsupported_token_type).
	revokeNotLoginKey revokeOutcome = "not_a_login_key"
	// revokeUnknownKey: haij no longer accepts the key (401): revoked
	// already, or not a key of this server.
	revokeUnknownKey revokeOutcome = "unknown_key"
	// revokeNotOffered: the server has no browser sign-in (404), so it
	// revokes nothing; the key stays active.
	revokeNotOffered revokeOutcome = "not_offered"
	// revokeFailed: no answer, or another error; the key may be active.
	revokeFailed revokeOutcome = "failed"
)

// revokeToken asks baseURL to revoke token. It never fails the caller:
// a logout or a login goes on whatever the server says.
func revokeToken(baseURL, token string) revokeOutcome {
	if token == "" {
		return revokeUnknownKey
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := loginFactory(baseURL, token).RevokeLoginKey(ctx)
	if err == nil {
		return revokeDone
	}
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case 400:
			return revokeNotLoginKey
		case 401:
			return revokeUnknownKey
		case 404:
			return revokeNotOffered
		}
	}
	return revokeFailed
}

// stillActive reports whether the key may still work on the server.
func (o revokeOutcome) stillActive() bool {
	return o == revokeNotLoginKey || o == revokeNotOffered || o == revokeFailed
}

// describe says what happened to the key, for a sentence that begins
// with what (e.g. "the key", "the profile's previous key"). signedIn is
// the profile known to be signed in to the key's workspace now, which the
// two commands name. After a logout, or a login to a workspace that is
// another or may be, it is "": they are for another profile.
func (o revokeOutcome) describe(what, signedIn string) string {
	revoke, list := envelope.WithProfile("haij apikeys revoke <id>", signedIn), envelope.WithProfile("haij apikeys list", signedIn)
	// How a person revokes a key the CLI could not.
	howTo := "revoke it in haij under Settings → API keys, or with `" + revoke + "` from a profile that is still signed in (`" + list + "` shows its prefix)"
	switch o {
	case revokeDone:
		return what + " was revoked on the server"
	case revokeNotLoginKey:
		return what + " is still active on the server: it was not made by a browser sign-in (an API key pasted with --api-key), which haij does not revoke from here; " + howTo
	case revokeUnknownKey:
		return "haij no longer accepts " + what + " (revoked already, or not a key of this server); nothing to revoke"
	case revokeNotOffered:
		return what + " is still active on the server: this server does not offer browser sign-in, so it revokes nothing from here; " + howTo
	default:
		return "could not reach haij to revoke " + what + ", so it may still be active; " + howTo
	}
}

// AtServer is the --base-url of a suggested command that is for baseURL.
// It is "" for app.haij.eu, where a login goes by itself, and for a profile
// without an address.
func AtServer(baseURL string) string {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" || baseURL == profile.DefaultBaseURL {
		return ""
	}
	return " --base-url " + envelope.ShellQuote(baseURL)
}

// signIn completes login, a `haij auth login` that names the stored profile
// p, with what else it takes to sign that profile in again: its server
// (#145). Every sign-in suggested for a stored profile comes from here.
func signIn(login string, p *profile.Profile) string {
	if p == nil {
		return login // it is not stored, so its server is not known
	}
	return login + AtServer(p.BaseURL)
}

// signInNamed is the sign-in to suggest for the stored profile p, with its
// name after the command's own words.
func signInNamed(name string, p *profile.Profile) string {
	return signIn("haij auth login --profile "+envelope.ProfileWord(name), p)
}

// SignInCmd is the sign-in to suggest for the profile p, called name. A
// login without --profile writes the profile `default`, so the command
// names this one: as signInNamed does, or on a line with --profile as
// NextCmd does, right after haij. p is nil for a profile that is not
// stored, and name is "" when none is selected. For the key in HAIJ_API_KEY
// it is "": that key outranks every stored profile, so no sign-in helps.
func SignInCmd(name string, p *profile.Profile) string {
	if p != nil && p.FromEnv {
		return ""
	}
	if login := envelope.NextCmd("haij auth login"); login != "haij auth login" || name == "" {
		return signIn(login, p)
	}
	return signInNamed(name, p)
}

// SignInSteps is cmd, a sign-in, as the next step of a reader who pastes a
// key made in haij. When there is no sign-in to suggest it is no step.
func SignInSteps(action, cmd string) []envelope.Breadcrumb {
	if cmd == "" {
		return nil
	}
	return []envelope.Breadcrumb{{Action: action, Cmd: cmd + " --api-key <token>"}}
}

// noToken is the failure for the stored profile p, called name, that holds
// no key: signed out, or never signed in.
func noToken(name string, p *profile.Profile) envelope.Envelope {
	return envelope.Failure(
		"profile_not_authenticated",
		fmt.Sprintf("profile %q has no token; run `%s`", name, signInNamed(name, p)),
		map[string]string{"profile": name},
	)
}

// EmitNoToken answers for a stored profile without a key, in every command
// family, as EmitProfileError does for a profile that is not stored.
func EmitNoToken(name string, p *profile.Profile, stdout, stderr io.Writer, jsonMode bool) int {
	env := noToken(name, p)
	env.Breadcrumbs = SignInSteps("login", signInNamed(name, p))
	return emit(env, stdout, stderr, jsonMode, 1)
}

// defaultOpenBrowser opens uri in the person's browser, best-effort:
// `open` on macOS, `rundll32` on Windows, `xdg-open` elsewhere. Only an
// http(s) URL is opened, since the server supplies it. It does not wait
// for the browser; an error means nothing was opened, and the caller
// says to visit the URL by hand.
func defaultOpenBrowser(uri string) error {
	u, err := url.Parse(uri)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("not an http(s) URL")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", uri)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", uri)
	default:
		cmd = exec.Command("xdg-open", uri)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
