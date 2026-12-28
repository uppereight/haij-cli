package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Test for #106: after `haij auth login --profile X` the sentence about the
// key the profile held names X in its two `haij apikeys` commands only when
// X is still signed in to the workspace that holds that key. A login that
// moved X to another server leaves the key on the first one, so the
// commands must not name X: the same slug on two servers is two workspaces.

// otherServerAnswer is a fake haij whose workspace has the slug "acme". It
// does not revoke a pasted key, as haij answers for one made in Settings.
func otherServerAnswer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodDelete && r.URL.Path == "/oauth/device/token":
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"unsupported_token_type"}`)
	case r.URL.Path == "/api/v1/whoami":
		_, _ = io.WriteString(w, `{"data":{"company_id":"c1","company_slug":"acme","plan":"pro","scopes":["read"]}}`)
	case r.URL.Path == "/api/v1/entitlements":
		_, _ = io.WriteString(w, `{"data":{"cli":true,"mcp":true}}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"no such route"}}`)
	}
}

// otherServerLogin signs the profile "acme", which holds a pasted key of
// the server at stored, in to the server at target, and returns what haij
// printed.
func otherServerLogin(t *testing.T, bin, stored, target string) string {
	t.Helper()
	home := t.TempDir()
	body, _ := json.Marshal(map[string]any{
		"default_profile": "main",
		"profiles": map[string]any{
			"main": map[string]string{"base_url": stored, "token": "haij_main", "company_slug": "main"},
			"acme": map[string]string{"base_url": stored, "token": "haij_old", "company_slug": "acme"},
		},
	})
	if err := os.WriteFile(filepath.Join(home, "config.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--profile", "acme", "auth", "login", "--api-key", "haij_new", "--base-url", target)
	cmd.Dir = home
	// No PATH, so it opens and runs nothing. A proxy that is not there for
	// every host but this one, so it reaches no real haij.
	cmd.Env = []string{"HOME=" + home, "HAIJ_CONFIG_HOME=" + home, "HAIJ_CWD=" + home,
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1"}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("haij auth login: %v\n%s", err, out.String())
	}
	return out.String()
}

// TestLoginToAnotherServerKeepsProfileOutOfRevokeHint: the key the profile
// held is on the first server. On the same server the two commands name the
// profile; after a login to another server they name none, as after a logout.
func TestLoginToAnotherServerKeepsProfileOutOfRevokeHint(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "haij")
	build := exec.Command("go", "build", "-o", bin, "github.com/uppereight/haij-cli/cmd/haij")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	first := httptest.NewServer(http.HandlerFunc(otherServerAnswer))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(otherServerAnswer))
	defer second.Close()

	const named = "with `haij --profile acme apikeys revoke <id>` from a profile that is still signed in (`haij --profile acme apikeys list` shows its prefix)"
	const bare = "with `haij apikeys revoke <id>` from a profile that is still signed in (`haij apikeys list` shows its prefix)"

	// The same server and the same workspace: the profile can list the key.
	if out := otherServerLogin(t, bin, first.URL, first.URL); !strings.Contains(out, named) {
		t.Errorf("login to the same server: want %q in\n%s", named, out)
	}
	// Another server: the profile is signed in there now, and the key it
	// held is still on the first one.
	out := otherServerLogin(t, bin, first.URL, second.URL)
	if !strings.Contains(out, "previous key is still active") {
		t.Fatalf("login to another server: want the sentence about the previous key in\n%s", out)
	}
	if strings.Contains(out, named) || !strings.Contains(out, bare) {
		t.Errorf("login to another server: the profile is signed in to %s now and the key it held is on %s, want %q in\n%s",
			second.URL, first.URL, bare, out)
	}
}
