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

func TestCasesAssignRefusesMissingEmailAfterNobody(t *testing.T) {
	t.Setenv("HAIJ_CONFIG_HOME", t.TempDir())
	t.Setenv("HAIJ_API_KEY", "")
	t.Setenv("HAIJ_PROFILE", "")
	t.Setenv("HAIJ_CWD", t.TempDir())
	t.Setenv("HAIJ_SKIP_ENTITLEMENT_CHECK", "1")
	if err := profile.Save(&profile.Config{
		DefaultProfile: "default",
		Profiles: map[string]*profile.Profile{
			"default": {BaseURL: "http://unused.invalid", Token: "test-token", Plan: "advanced"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"id":"c1","number":1,"subject":"--priority","status":"new","priority":"p2"}}`)
	}))
	defer srv.Close()
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})
	var stdout, stderr bytes.Buffer
	exit := casescmd.RunWith([]string{"assign", "c1", "--nobody", "--email"}, "", false, &stdout, &stderr, factory)
	mu.Lock()
	defer mu.Unlock()
	if exit != 2 || len(requests) != 0 {
		t.Fatalf("missing --email value after --nobody: exit=%d, requests=%q; want exit 2 with no request; stdout=%s stderr=%s", exit, requests, stdout.String(), stderr.String())
	}
}
