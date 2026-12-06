package authcmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/profile"
)

// TestAuthEntitlements pins #52: haij auth entitlements asks the server
// live, prints cli, mcp and the reason, makes upgrade_url absolute on the
// profile's server, and writes nothing to config.json.
func TestAuthEntitlements(t *testing.T) {
	answer := `{"data":{"cli":true,"mcp":true,"reason":"plan_entitled","upgrade_url":"/settings/billing/plans"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/entitlements" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("unexpected %s %s (%s)", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		if answer == "" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"Invalid API key."}}`))
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	dir := freshConfig(t)
	installFactory(t, srv)
	cfg := &profile.Config{
		Profiles:       map[string]*profile.Profile{"default": {BaseURL: "https://app.example", Token: "tok", CompanySlug: "acme", Plan: "advanced"}},
		DefaultProfile: "default",
	}
	if err := profile.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "config.json"))

	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"entitlements", "--json"}, "", false, &stdout, &stderr); exit != 0 {
		t.Fatalf("exit=%d %s", exit, stderr.String())
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			CLI, MCP   bool
			Reason     string `json:"reason"`
			UpgradeURL string `json:"upgrade_url"`
		} `json:"data"`
	}
	_ = json.Unmarshal(stdout.Bytes(), &env)
	if !env.OK || !env.Data.CLI || !env.Data.MCP || env.Data.Reason != "plan_entitled" || env.Data.UpgradeURL != "https://app.example/settings/billing/plans" {
		t.Errorf("envelope: %s", stdout.String())
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "config.json")); !bytes.Equal(before, after) {
		t.Error("entitlements changed config.json")
	}

	answer = `{"data":{"cli":false,"mcp":false,"reason":"plan_not_entitled","upgrade_url":"/settings/billing/plans"}}`
	stdout.Reset()
	if exit := Run([]string{"entitlements"}, "", false, &stdout, &stderr); exit != 0 {
		t.Fatalf("not entitled: exit=%d", exit)
	}
	if out := stdout.String(); !strings.Contains(out, "cli:     not allowed") || !strings.Contains(out, "upgrade: https://app.example/settings/billing/plans") {
		t.Errorf("human output:\n%s", out)
	}

	answer = ""
	stdout.Reset()
	if exit := Run([]string{"entitlements", "--json"}, "", false, &stdout, &stderr); exit != 4 || !strings.Contains(stdout.String(), `"code":"unauthorized"`) {
		t.Errorf("401: exit=%d %s", exit, stdout.String())
	}
}
