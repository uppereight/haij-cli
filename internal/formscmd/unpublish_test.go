package formscmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestFormsUnpublish pins #52: forms unpublish is DELETE on the
// publication resource, sends no Idempotency-Key (#47), and reports the
// status haij answered, every time.
func TestFormsUnpublish(t *testing.T) {
	var mu sync.Mutex
	status, keys := "published", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Idempotency-Key") != "" {
			keys++
		}
		switch {
		case r.Method == "DELETE" && r.URL.Path == "/api/v1/forms/f1/publication":
			status = "draft"
		case r.Method == "POST" && r.URL.Path == "/api/v1/forms/f1/publication":
			status = "published"
		case r.Method == "GET" && r.URL.Path == "/api/v1/forms/f1":
			// PublishForm's read for widget_url
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"f1","title":"T","status":"` + status + `"}}`))
	}))
	defer srv.Close()
	configHome(t)
	writeProfile(t, srv.URL, "tok")
	run := func(args ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		exit := RunWith(args, "", false, &stdout, &stderr, stubFactory(srv))
		return exit, stdout.String() + stderr.String()
	}

	for i := 0; i < 2; i++ {
		exit, out := run("unpublish", "f1", "--json")
		var env struct {
			Summary string                  `json:"summary"`
			Data    struct{ Status string } `json:"data"`
		}
		_ = json.Unmarshal([]byte(out), &env)
		if exit != 0 || env.Data.Status != "draft" || !strings.Contains(env.Summary, "no longer answers") {
			t.Fatalf("unpublish %d: exit=%d %s", i+1, exit, out)
		}
		if exit, out := run("publish", "f1", "--no-idempotency"); exit != 0 {
			t.Fatalf("publish: %s", out)
		}
	}
	if keys != 0 {
		t.Errorf("%d request(s) carried an Idempotency-Key", keys)
	}
	if exit, out := run("unpublish"); exit != 2 || !strings.Contains(out, "missing_form_id") && !strings.Contains(out, "requires <form_id>") {
		t.Errorf("no id: exit=%d %s", exit, out)
	}
	if _, out := run("unpublish", "f1"); !strings.Contains(out, "Unpublished form f1 (status=draft)") {
		t.Errorf("human output: %s", out)
	}
}
