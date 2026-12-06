package workflowscmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/idemfake"
)

// TestWorkflowRenameABAReportsServerName pins #47: renaming A, B, then A
// again within 24 hours replayed the first rename behind haij's
// Idempotency-Key cache, so the CLI reported A while the workflow stayed
// B.
func TestWorkflowRenameABAReportsServerName(t *testing.T) {
	var mu sync.Mutex
	name := "start"
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "PATCH" || r.URL.Path != "/api/v1/workflows/wf1" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Workflow struct {
				Name string `json:"name"`
			} `json:"workflow"`
		}
		_ = json.Unmarshal(raw, &body)
		name = body.Workflow.Name
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":{"id":"wf1","name":%q,"status":"draft"}}`, name)
	})
	srv := httptest.NewServer(idemfake.Wrap(backend))
	t.Cleanup(srv.Close)
	configHome(t)
	writeProfile(t, srv.URL, "tok")

	for _, want := range []string{"A", "B", "A"} {
		var stdout, stderr bytes.Buffer
		if exit := RunWith([]string{"update", "wf1", "--name", want, "--json"}, "", false, &stdout, &stderr, stubFactory(srv)); exit != 0 {
			t.Fatalf("rename %s: exit=%d %s", want, exit, stderr.String())
		}
		var env struct {
			Data struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		_ = json.Unmarshal(stdout.Bytes(), &env)
		mu.Lock()
		got := name
		mu.Unlock()
		if env.Data.Name != want || got != want {
			t.Fatalf("rename to %s: reported %q, the workflow is %q", want, env.Data.Name, got)
		}
	}
}
