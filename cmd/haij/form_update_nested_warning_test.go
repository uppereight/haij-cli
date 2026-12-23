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
	"github.com/uppereight/haij-cli/internal/profile"
)

func TestFormUpdateWarningDoesNotSuggestMovingNestedField(t *testing.T) {
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	if err := profile.Save(&profile.Config{DefaultProfile: "default", Profiles: map[string]*profile.Profile{
		"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"},
	}}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "PATCH /api/v1/forms/f1":
			io.WriteString(w, `{"data":{"id":"f1","title":"T","display_mode":"hybrid"},"warnings":[{"code":"fields_not_on_a_page","message":"A field inside a columns or repeater field is shown on that field's page and takes none of its own.","count":2,"field_ids":["child","container"]}]}`)
		case "GET /api/v1/forms/f1/fields":
			io.WriteString(w, `{"data":[{"id":"child","type":"short_text","parent_field_id":"container"},{"id":"container","type":"columns","parent_field_id":null}]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	factory := func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}
	var stdout, stderr bytes.Buffer
	args := []string{"update", "f1", "--display-mode", "hybrid", "--json"}
	if exit := formscmd.RunWith(args, "", false, &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", exit, &stdout, &stderr)
	}
	var answer struct {
		Breadcrumbs []struct{ Cmd string } `json:"breadcrumbs"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	for _, crumb := range answer.Breadcrumbs {
		fields := strings.Fields(crumb.Cmd)
		if len(fields) >= 5 && strings.Join(fields[:4], " ") == "haij forms fields update" && strings.Trim(fields[4], "'\"") == "child" && strings.Contains(crumb.Cmd, "--page-id") {
			t.Errorf("breadcrumb would put a child on a page of its own: %s", crumb.Cmd)
		}
	}
}
