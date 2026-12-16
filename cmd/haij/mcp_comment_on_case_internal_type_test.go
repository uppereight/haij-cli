package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestMCPCommentOnCaseInternalThatIsNoBoolean: the server checks no
// argument against a tool's schema, and haij_comment_on_case read
// `internal` only when it was a JSON boolean. Sent as "true" or 1 it was
// dropped, and the note meant for the team alone was recorded as a
// public team reply, which haij neither edits nor deletes. Such a call
// must answer validation_failed and send nothing, or record an internal
// note.
func TestMCPCommentOnCaseInternalThatIsNoBoolean(t *testing.T) {
	var mu sync.Mutex
	var comments []map[string]any // the "comment" object of every request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Comment map[string]any `json:"comment"`
		}
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		comments = append(comments, body.Comment)
		mu.Unlock()
		internal, _ := body.Comment["internal"].(bool)
		answer, _ := json.Marshal(map[string]any{"data": map[string]any{
			"id": "cm1", "case_id": "k1", "author": "team", "internal": internal, "body": body.Comment["body"],
			"membership_id": nil, "created_at": "2026-12-16T09:05:00Z",
		}})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(answer)
	}))
	defer srv.Close()

	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	if err := profile.Save(&profile.Config{
		Profiles:       map[string]*profile.Profile{"default": {BaseURL: "http://unused.invalid", Token: "test-token", CompanySlug: "acme", Plan: "advanced"}},
		DefaultProfile: "default",
	}); err != nil {
		t.Fatalf("save profile: %v", err)
	}

	// Each call's body is its own, so a request is matched to its call.
	internals := []string{`"true"`, `1`, `true`}
	var stdin strings.Builder
	for i, v := range internals {
		stdin.WriteString(`{"jsonrpc":"2.0","id":` + strconv.Itoa(i+1) + `,"method":"tools/call","params":{"name":"haij_comment_on_case",` +
			`"arguments":{"case_id":"k1","body":"note ` + strconv.Itoa(i+1) + `","internal":` + v + `}}}` + "\n")
	}
	var stdout, stderr bytes.Buffer
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})
	if exit := mcpcmd.RunServeWith(nil, "", false, strings.NewReader(stdin.String()), &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
	}

	refused := map[int]bool{} // call id -> answered validation_failed
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		var a struct {
			ID     int `json:"id"`
			Result struct {
				IsError bool `json:"isError"`
				Meta    struct {
					Haij struct {
						Code string `json:"code"`
					} `json:"haij"`
				} `json:"_meta"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatalf("not a JSON-RPC answer: %v\n%s", err, line)
		}
		refused[a.ID] = a.Result.IsError && a.Result.Meta.Haij.Code == "validation_failed"
	}
	if len(refused) != len(internals) {
		t.Fatalf("got %d answers, want %d:\n%s", len(refused), len(internals), stdout.String())
	}

	mu.Lock()
	defer mu.Unlock()
	recorded := map[string]map[string]any{} // body -> the comment sent
	for _, c := range comments {
		body, _ := c["body"].(string)
		recorded[body] = c
	}
	for i, v := range internals {
		c, sent := recorded["note "+strconv.Itoa(i+1)]
		switch {
		case !sent && refused[i+1] && v != "true":
			// Refused before any request.
		case sent && c["internal"] == true:
			// Recorded as the internal note it was meant to be.
		default:
			t.Errorf("haij_comment_on_case with internal: %s: refused=%v, sent %v; want validation_failed and nothing sent, or an internal note, never a public team reply",
				v, refused[i+1], c)
		}
	}
}
