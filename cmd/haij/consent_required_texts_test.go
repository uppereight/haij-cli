package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/formscmd"
	"github.com/uppereight/haij-cli/internal/mcptools"
	"github.com/uppereight/haij-cli/internal/profile"
	"github.com/uppereight/haij-cli/internal/skill"
)

// Tests for #117: config.consent_kind decides whether a consent field is
// required, whatever is sent. The texts say so, and --required is still
// sent as given.

// consentRequiredFlat joins the words of s with one space, so that a line
// break never matters.
func consentRequiredFlat(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// consentRequiredHolds wants every one of parts in text.
func consentRequiredHolds(t *testing.T, name, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s does not say %q: %q", name, part, text)
		}
	}
}

// consentRequiredProperty returns the description of a tool's argument.
func consentRequiredProperty(t *testing.T, tool, property string) string {
	t.Helper()
	for _, candidate := range mcptools.All().Tools {
		if candidate.Name != tool {
			continue
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(candidate.InputSchema, &schema); err != nil {
			t.Fatalf("%s: input schema: %v", tool, err)
		}
		p, ok := schema.Properties[property]
		if !ok {
			t.Fatalf("%s has no argument %s", tool, property)
		}
		return consentRequiredFlat(p.Description)
	}
	t.Fatalf("no tool %s", tool)
	return ""
}

func TestConsentRequiredToolArgument(t *testing.T) {
	for _, tool := range []string{"haij_add_field", "haij_update_field"} {
		t.Run(tool, func(t *testing.T) {
			text := consentRequiredProperty(t, tool, "required")
			consentRequiredHolds(t, tool+" required", text,
				"data_processing", "email_marketing", "always required", "never")
			if strings.Contains(text, "always true for consent") {
				t.Errorf("%s required still gives the old rule: %q", tool, text)
			}
			if tool == "haij_add_field" {
				consentRequiredHolds(t, tool+" required", text, "Defaults to false")
			}
		})
	}
}

func TestConsentRequiredUpdateFieldConfigNull(t *testing.T) {
	consentRequiredHolds(t, "haij_update_field config",
		consentRequiredProperty(t, "haij_update_field", "config"), "consent_kind null", "required")
}

func TestConsentRequiredFieldsHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if exit := formscmd.RunWith([]string{"fields", "--help"}, "", false, &stdout, &stderr, nil); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	help := consentRequiredFlat(stdout.String())
	consentRequiredHolds(t, "forms fields --help", help,
		"data_processing always is, email_marketing never", "--required does not change it")

	_, after, ok := strings.Cut(help, "--config REPLACES the whole config")
	if !ok {
		t.Fatalf("help does not say that --config replaces the whole config: %s", help)
	}
	beside, _, ok := strings.Cut(after, "--parent-id moves it")
	if !ok {
		t.Fatalf("help does not say what --parent-id does after --config: %s", after)
	}
	consentRequiredHolds(t, "the help beside --config REPLACES", beside, "consent_kind", "required")
}

func TestConsentRequiredManual(t *testing.T) {
	const start = "**Consent fields.**"
	for _, paragraph := range strings.Split(skill.Markdown, "\n\n") {
		if strings.HasPrefix(paragraph, start) {
			consentRequiredHolds(t, "the manual's paragraph on consent fields", consentRequiredFlat(paragraph),
				"`data_processing` always is", "`email_marketing` never")
			return
		}
	}
	t.Fatalf("the manual has no paragraph that starts with %s", start)
}

func TestConsentRequiredFlagIsSentAsGiven(t *testing.T) {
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

	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/forms/form1/fields" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"not found"}}`)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("body is not JSON: %v", err)
		}
		bodies = append(bodies, body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"data":{"id":"f1","type":"consent","label":"Terms","required":true,"position":1,"config":{}}}`)
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	exit := formscmd.RunWith([]string{"fields", "add", "--form-id", "form1", "--type", "consent", "--required", "false"},
		"", false, &stdout, &stderr, func(p *profile.Profile, _ string) *client.Client {
			return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
		})
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	if len(bodies) != 1 {
		t.Fatalf("bodies = %v, want one create", bodies)
	}
	field, _ := bodies[0]["field"].(map[string]any)
	if required, sent := field["required"]; !sent || required != false {
		t.Errorf("field = %v, want required false as given", field)
	}
}
