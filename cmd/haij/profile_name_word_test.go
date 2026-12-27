package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProfileNameIsOneWord: a command that spells its own --profile prints
// the name as one shell word on a line without --profile too, wherever the
// name came from; a plain name is printed as it is (#106). It runs the real
// binary, and no line here gets as far as an answer from haij.
func TestProfileNameIsOneWord(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "haij")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	spelled := map[string]string{"acme": "--profile acme", "acme staging": "--profile 'acme staging'"}
	for _, source := range []string{".haij.yaml", "HAIJ_PROFILE", "default_profile"} {
		for name, want := range spelled {
			for _, tc := range []struct{ line, profile string }{
				{"auth whoami", "unknown"},
				{"auth whoami", "no token"},
				{"auth entitlements", "no token"},
				{"auth logout", "signed in"},
				{"forms list", "unknown"},
				{"forms list", "no token"},
				{"contacts list", "unknown"},
				{"contacts list", "no token"},
				{"env pull", "unknown"},
				{"env pull", "no token"},
				{"link --default-form-id f1", "unknown"},
				{"link --default-form-id f1", "no token"},
			} {
				out := runWithProfileFrom(t, bin, source, name, tc.profile, tc.line)
				if n := strings.Count(out, "--profile "); n == 0 || n != strings.Count(out, want) {
					t.Errorf("haij %s, a profile (%s) named by %s: want each --profile as %q in\n%s", tc.line, tc.profile, source, want, out)
				}
			}
		}
	}
}

// runWithProfileFrom runs line with --json, without --profile, and returns
// all that haij printed. source is what names the profile. state is how the
// config holds it: not at all ("unknown"), with "no token", or "signed in".
func runWithProfileFrom(t *testing.T, bin, source, name, state, line string) string {
	t.Helper()
	home := t.TempDir()
	// No PATH, so it opens and runs nothing. A proxy that is not there for
	// every host but this one, so it reaches no real haij.
	env := []string{"HOME=" + home, "HAIJ_CONFIG_HOME=" + home, "HAIJ_CWD=" + home,
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1"}
	stored := func(token string) map[string]string {
		return map[string]string{"base_url": "http://127.0.0.1:1", "token": token}
	}
	profiles := map[string]any{"main": stored("haij_main")}
	switch state {
	case "no token":
		profiles[name] = stored("")
	case "signed in":
		profiles[name] = stored("haij_old")
	}
	chosen := "main"
	switch source {
	case ".haij.yaml":
		if err := os.WriteFile(filepath.Join(home, ".haij.yaml"), []byte("profile: "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "HAIJ_PROFILE":
		env = append(env, "HAIJ_PROFILE="+name)
	case "default_profile":
		chosen = name
	}
	body, _ := json.Marshal(map[string]any{"default_profile": chosen, "profiles": profiles})
	if err := os.WriteFile(filepath.Join(home, "config.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, append(strings.Fields(line), "--json")...)
	cmd.Dir, cmd.Env = home, env
	out, _ := cmd.CombinedOutput() // most of these lines fail, as they should
	return string(out)
}
