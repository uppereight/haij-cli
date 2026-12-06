package formscmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/idemfake"
)

// formStateServer is one form's state machine behind haij's
// Idempotency-Key cache (idemfake): publication POST publishes, archival
// POST archives, archival DELETE restores to draft, and forms POST
// creates a draft with 201.
type formStateServer struct {
	mu      sync.Mutex
	status  map[string]string
	writes  int
	created int
}

func (f *formStateServer) form(id string) string {
	return fmt.Sprintf(`{"data":{"id":%q,"title":"T","status":%q,"embed_token":"tok","updated_at":"2026-12-06T00:00:%02dZ"}}`,
		id, f.status[id], f.writes)
}

func (f *formStateServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/forms"), "/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/v1/forms":
		f.created++
		id := fmt.Sprintf("new%d", f.created)
		f.status[id] = "draft"
		f.writes++
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(f.form(id)))
	case len(parts) == 2 && r.Method == "GET":
		if _, ok := f.status[parts[1]]; !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(f.form(parts[1])))
	case len(parts) == 3 && parts[2] == "publication" && r.Method == "POST":
		f.status[parts[1]] = "published"
		f.writes++
		_, _ = w.Write([]byte(f.form(parts[1])))
	case len(parts) == 3 && parts[2] == "archival" && r.Method == "POST":
		f.status[parts[1]] = "archived"
		f.writes++
		_, _ = w.Write([]byte(f.form(parts[1])))
	case len(parts) == 3 && parts[2] == "archival" && r.Method == "DELETE":
		f.status[parts[1]] = "draft"
		f.writes++
		_, _ = w.Write([]byte(f.form(parts[1])))
	default:
		http.NotFound(w, r)
	}
}

func (f *formStateServer) state(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status[id]
}

type replayEnvelope struct {
	OK          bool   `json:"ok"`
	Replayed    bool   `json:"replayed"`
	Summary     string `json:"summary"`
	Breadcrumbs []struct {
		Cmd string `json:"cmd"`
	} `json:"breadcrumbs"`
	Data struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"data"`
}

func newReplayFixture(t *testing.T, header bool) (*formStateServer, *idemfake.Server, *httptest.Server, func(args ...string) (replayEnvelope, string)) {
	t.Helper()
	state := &formStateServer{status: map[string]string{"f1": "draft"}}
	cache := idemfake.Wrap(state)
	cache.ReplayHeader = header
	srv := httptest.NewServer(cache)
	t.Cleanup(srv.Close)
	configHome(t)
	writeProfile(t, srv.URL, "tok")
	run := func(args ...string) (replayEnvelope, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if exit := RunWith(append(args, "--json"), "", false, &stdout, &stderr, stubFactory(srv)); exit != 0 {
			t.Fatalf("%v: exit=%d stderr=%s", args, exit, stderr.String())
		}
		var env replayEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, stdout.String())
		}
		return env, stdout.String()
	}
	return state, cache, srv, run
}

// TestFormTransitionsReportServerState pins #47: after any sequence of
// publish, archive and restore against a server that replays by
// Idempotency-Key the way haij does, the status each command reports is
// the form's real status, and forms get agrees. Before #47 the third
// command of a repeated pair replayed the first answer.
func TestFormTransitionsReportServerState(t *testing.T) {
	sequences := map[string][][]string{
		"archive, restore, archive (repro 1)": {
			{"archive", "f1"}, {"restore", "f1"}, {"archive", "f1"},
		},
		"publish after a restore (repro 2)": {
			{"publish", "f1"}, {"archive", "f1"}, {"restore", "f1"}, {"publish", "f1"},
		},
		"--no-idempotency publish, then archive (repro 3)": {
			{"archive", "f1"}, {"restore", "f1"}, {"publish", "f1", "--no-idempotency"}, {"archive", "f1"},
		},
		"long mixed run": {
			{"publish", "f1"}, {"archive", "f1"}, {"restore", "f1"}, {"publish", "f1"},
			{"archive", "f1"}, {"restore", "f1"}, {"archive", "f1"}, {"restore", "f1"},
			{"publish", "f1"}, {"publish", "f1"}, {"archive", "f1"}, {"archive", "f1"},
		},
	}
	for name, seq := range sequences {
		t.Run(name, func(t *testing.T) {
			state, cache, _, run := newReplayFixture(t, false)
			for i, cmd := range seq {
				env, raw := run(cmd...)
				if want := state.state("f1"); env.Data.Status != want {
					t.Fatalf("step %d %v reported status %q, the form is %q\n%s", i+1, cmd, env.Data.Status, want, raw)
				}
				if env.Replayed {
					t.Errorf("step %d %v: marked replayed\n%s", i+1, cmd, raw)
				}
				if got, _ := run("get", "f1"); got.Data.Status != state.state("f1") {
					t.Errorf("step %d: forms get says %q, the form is %q", i+1, got.Data.Status, state.state("f1"))
				}
			}
			if n := cache.Replays(); n != 0 {
				t.Errorf("the server replayed %d answer(s); transitions must reach it every time", n)
			}
		})
	}
}

// TestFormTransitionExplicitKeyReplayIsMarked: a reused explicit
// --idempotency-key still replays (that is what it is for), and once haij
// sends Idempotent-Replayed (haij#2571) the envelope says so, with the
// command to check the real state.
func TestFormTransitionExplicitKeyReplayIsMarked(t *testing.T) {
	state, _, srv, run := newReplayFixture(t, true)
	if env, _ := run("publish", "f1", "--idempotency-key", "k1"); env.Replayed || env.Data.Status != "published" {
		t.Fatalf("first publish: %+v", env)
	}
	run("archive", "f1")
	env, raw := run("publish", "f1", "--idempotency-key", "k1")
	if !env.Replayed || !strings.HasPrefix(env.Summary, "Replayed:") {
		t.Fatalf("replay not marked:\n%s", raw)
	}
	if state.state("f1") != "archived" {
		t.Fatalf("the replay changed the form: %s", state.state("f1"))
	}
	if len(env.Breadcrumbs) == 0 || env.Breadcrumbs[0].Cmd != "haij forms get f1" {
		t.Errorf("first breadcrumb should check the state: %+v", env.Breadcrumbs)
	}

	// Human output warns on stderr.
	run("restore", "f1")
	var stdout, stderr bytes.Buffer
	_ = RunWith([]string{"publish", "f1", "--idempotency-key", "k1"}, "", false, &stdout, &stderr, stubFactory(srv))
	if !strings.Contains(stderr.String(), "warning: Replayed") || !strings.Contains(stderr.String(), "haij forms get f1") {
		t.Errorf("human replay warning missing:\n%s", stderr.String())
	}
}

// TestFormsCreateReplayIsMarked: forms create keeps its derived key (a
// rerun must not make a second form), and the rerun's answer, a 200 where
// a create answers 201, is marked as a replay even without the header.
func TestFormsCreateReplayIsMarked(t *testing.T) {
	state, cache, _, run := newReplayFixture(t, false)
	first, raw := run("create", "--title", "Lead capture")
	if first.Replayed || strings.Contains(raw, `"replayed"`) {
		t.Fatalf("a fresh create is marked replayed:\n%s", raw)
	}
	second, raw := run("create", "--title", "Lead capture")
	if !second.Replayed || second.Data.ID != first.Data.ID || cache.Replays() != 1 {
		t.Fatalf("rerun: replayed=%v id=%s (first %s) replays=%d\n%s", second.Replayed, second.Data.ID, first.Data.ID, cache.Replays(), raw)
	}
	if !strings.Contains(raw, "--no-idempotency") {
		t.Errorf("no breadcrumb to create it again:\n%s", raw)
	}
	if state.created != 1 {
		t.Errorf("created %d forms, want 1", state.created)
	}
	third, _ := run("create", "--title", "Lead capture", "--no-idempotency")
	if third.Replayed || third.Data.ID == first.Data.ID {
		t.Errorf("--no-idempotency: %+v", third)
	}
}
