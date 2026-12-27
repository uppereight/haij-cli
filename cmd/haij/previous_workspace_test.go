package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Tests for #106: with --profile on the line, every `haij …` command the
// CLI prints for the reader to run next names that profile, so that one
// pasted later reaches the same workspace. They run the real binary, since
// it is main that reads --profile.

// workspaceProfile needs quotes in a shell, as a profile's name may.
const workspaceProfile = "acme staging"

// workspaceHaij is the binary under test, the fake haij it talks to and a folder
// for its configs.
type workspaceHaij struct{ bin, url, dir string }

func newWorkspaceHaij(t *testing.T) workspaceHaij {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "haij")
	build := exec.Command("go", "build", "-o", bin, "github.com/uppereight/haij-cli/cmd/haij")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return workspaceHaij{bin, "", dir}
}

// run runs one line with a config of its own, whose default profile is
// workspaceProfile. how names nextAnswer's answer, or how the config differs. It
// returns the exit code and all that haij printed, in which "@" stands for
// the profile spelled for a shell.
func (h workspaceHaij) run(t *testing.T, how string, line ...string) (int, string) {
	t.Helper()
	home, err := os.MkdirTemp(h.dir, "home")
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{"company_id": "old", "base_url": h.url + "/" + how, "token": "haij_old"}
	profiles := map[string]any{workspaceProfile: stored}
	switch how {
	case "no token":
		stored["token"] = ""
	case "no address":
		stored["base_url"] = ""
	case "moved":
		stored["company_slug"] = "acme"
	case "no profile":
		profiles = nil
	}
	if how != "no config" {
		body, _ := json.Marshal(map[string]any{"default_profile": workspaceProfile, "profiles": profiles})
		if err := os.WriteFile(filepath.Join(home, "config.json"), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := make([]string, len(line))
	for i, word := range line {
		args[i] = strings.ReplaceAll(word, "URL", h.url+"/"+how)
	}
	cmd := exec.Command(h.bin, args...)
	cmd.Dir = home
	// No PATH, so it opens and runs nothing. A proxy that is not there for
	// every host but this one, so it reaches no real haij.
	cmd.Env = []string{"HOME=" + home, "HAIJ_CONFIG_HOME=" + home, "HAIJ_CWD=" + home, "HAIJ_SKIP_ENTITLEMENT_CHECK=1",
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1"}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Fatalf("haij %q: %v", args, err)
	}
	return cmd.ProcessState.ExitCode(), strings.NewReplacer(home, "HOME", " --profile '"+workspaceProfile+"'", "@").Replace(out.String())
}

func TestPreviousWorkspaceWithoutSlug(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"expired_token"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"company_id":"new","company_slug":"new-team","cli":true}}`))
	}))
	defer srv.Close()
	h := newWorkspaceHaij(t)
	h.url = srv.URL
	exit, out := h.run(t, "ok", "--profile", workspaceProfile, "auth", "login", "--api-key", "haij_new", "--base-url", "URL", "--json")
	if exit != 0 || !strings.Contains(out, "still active") || strings.Contains(out, "haij@ apikeys revoke") {
		t.Fatal(out)
	}
}

// The same company ID is the same workspace, whatever its slug is now: the
// commands that revoke the previous key name the profile.
func TestPreviousWorkspaceSameCompanyID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"expired_token"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"company_id":"old","company_slug":"new-name","cli":true}}`))
	}))
	defer srv.Close()
	h := newWorkspaceHaij(t)
	h.url = srv.URL
	for _, how := range []string{"ok", "moved"} { // without a slug, and with another one
		exit, out := h.run(t, how, "--profile", workspaceProfile, "auth", "login", "--api-key", "haij_new", "--base-url", "URL", "--json")
		if exit != 0 || !strings.Contains(out, "haij@ apikeys revoke") || !strings.Contains(out, "haij@ apikeys list") {
			t.Errorf("%s: exit=%d\n%s", how, exit, out)
		}
	}
}
