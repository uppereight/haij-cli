package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesCreateKeyFollowsEffectiveSubject: the request carries the
// last of two --subject flags, so `--subject A --subject B` and
// `--subject B --subject A` ask for two different cases. Their derived
// Idempotency-Keys must differ, or haij answers the second with the
// first case or a key conflict.
func TestCasesCreateKeyFollowsEffectiveSubject(t *testing.T) {
	const id = "019250f0-1c2e-7000-8000-00000000ca5e"
	type request struct{ RawBody, IdempotencyKey string }
	var mu sync.Mutex
	var seen []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, request{RawBody: string(raw), IdempotencyKey: r.Header.Get("Idempotency-Key")})
		mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/cases" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"id":"` + id + `","number":7,"subject":"Printer on fire","status":"in_progress","priority":"p1",` +
			`"waiting_on":"team","waiting_since":"2026-12-01T10:00:00Z","source":{"kind":"api","id":null,"path":null},` +
			`"contact_id":null,"requester_email":"e@example.com","requester_name":"Eve","locale":"sv",` +
			`"assignee":{"membership_id":"m1","email":"ada@example.com"},"first_response_at":null,"resolved_at":null,` +
			`"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"}}`))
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
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})

	for _, subjects := range [][2]string{{"A", "B"}, {"B", "A"}} {
		var stdout, stderr bytes.Buffer
		if exit := casescmd.RunWith([]string{"create", "--subject", subjects[0], "--subject", subjects[1]}, "", false, &stdout, &stderr, factory); exit != 0 {
			t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
		}
	}
	mu.Lock()
	reqs := append([]request(nil), seen...)
	mu.Unlock()
	if len(reqs) != 2 || reqs[0].RawBody == reqs[1].RawBody {
		t.Fatalf("expected two distinct request bodies, got %+v", reqs)
	}
	if reqs[0].IdempotencyKey == reqs[1].IdempotencyKey {
		t.Errorf("distinct payloads shared Idempotency-Key %q", reqs[0].IdempotencyKey)
	}
}
