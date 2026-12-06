package formscmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/catalog"
)

// TestDisplayModeEnum pins #50: forms create and forms update take the
// same --display-mode values, the catalogue says so for both, and a value
// outside them is refused before anything is sent.
func TestDisplayModeEnum(t *testing.T) {
	for _, name := range []string{"haij forms create", "haij forms update"} {
		c, ok := catalog.Find(name)
		if !ok {
			t.Fatalf("%s not catalogued", name)
		}
		found := false
		for _, f := range c.Flags {
			if f.Name == "--display-mode" {
				found = true
				if f.Type != "enum" || !reflect.DeepEqual(f.Values, displayModes) {
					t.Errorf("%s --display-mode: type=%s values=%v, want enum %v", name, f.Type, f.Values, displayModes)
				}
			}
		}
		if !found {
			t.Errorf("%s has no --display-mode", name)
		}
	}

	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"id":"f1","title":"T","status":"draft","display_mode":"hybrid"}}`))
	}))
	defer srv.Close()
	configHome(t)
	writeProfile(t, srv.URL, "tok")

	for _, args := range [][]string{
		{"create", "--title", "T", "--display-mode", "one-per-page", "--json"},
		{"update", "f1", "--display-mode=paged", "--json"},
	} {
		var stdout, stderr bytes.Buffer
		exit := RunWith(args, "", false, &stdout, &stderr, stubFactory(srv))
		var env struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(stdout.Bytes(), &env)
		if exit != 2 || env.Error.Code != "validation_failed" || !strings.Contains(env.Error.Message, "all_on_page, one_per_page, hybrid") {
			t.Errorf("%v: exit=%d %s", args, exit, stdout.String())
		}
	}
	if requests != 0 {
		t.Errorf("%d request(s) sent for an invalid --display-mode", requests)
	}

	var stdout, stderr bytes.Buffer
	if exit := RunWith([]string{"create", "--title", "T", "--display-mode", "hybrid", "--json"}, "", false, &stdout, &stderr, stubFactory(srv)); exit != 0 || requests != 1 {
		t.Errorf("a valid mode: exit=%d requests=%d %s", exit, requests, stderr.String())
	}
}
