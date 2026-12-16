package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/casescmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestCasesListRefusesUnknownFilterValue: haij ignores a status or
// waiting_on it does not know and answers every case (openapi.yaml,
// listCases: "An unknown `status` or `waiting_on` is ignored"). So
// `haij cases list --status open` must be refused before the request,
// as --priority and update --status are, and not print the whole list
// as if it were the filtered one. The same holds for a filter the
// parser does not read at all, such as -status new with one dash.
func TestCasesListRefusesUnknownFilterValue(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		// What haij answers to a filter value it ignores: every case.
		_, _ = w.Write([]byte(`{"data":[` +
			`{"id":"c1","number":1,"subject":"Open one","status":"new","priority":"p2","waiting_on":"team","source":{"kind":"api","id":null,"path":null}},` +
			`{"id":"c2","number":2,"subject":"Closed one","status":"done","priority":"p2","waiting_on":"customer","source":{"kind":"api","id":null,"path":null}}` +
			`],"has_more":false,"next_cursor":null}`))
	}))
	defer srv.Close()
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), queries...)
	}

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
	list := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
			return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
		})
		exit := casescmd.RunWith(append([]string{"list"}, args...), "", false, &stdout, &stderr, factory)
		return exit, stdout.String(), stderr.String()
	}

	for _, args := range [][]string{
		{"--status", "open"},
		{"--status=closed"},
		{"--waiting-on", "nobody"},
		{"--waiting-on=agent"},
		{"-status", "new"},
	} {
		exit, out, _ := list(append(args, "--json")...)
		var env struct {
			Error *struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &env); err != nil {
			t.Fatalf("list %v: not a JSON envelope: %v\n%s", args, err, out)
		}
		if exit != 2 || env.Error == nil || env.Error.Code != "validation_failed" {
			t.Errorf("list %v: exit=%d, want 2 with validation_failed: no filter reaches haij or haij ignores it, so the answer is every case", args, exit)
		}
	}
	if q := sent(); len(q) != 0 {
		t.Errorf("a list with a filter that cannot apply sent %d request(s): %q", len(q), q)
	}

	// Every value the API takes still reaches it.
	for _, kv := range [][2]string{
		{"status", "new"}, {"status", "in_progress"}, {"status", "done"}, {"status", "not_now"},
		{"waiting_on", "team"}, {"waiting_on", "customer"},
	} {
		before := len(sent())
		flag := "--status"
		if kv[0] == "waiting_on" {
			flag = "--waiting-on"
		}
		if exit, _, errOut := list(flag, kv[1]); exit != 0 {
			t.Errorf("list %s %s: exit=%d stderr=%s", flag, kv[1], exit, errOut)
			continue
		}
		q := sent()
		if len(q) != before+1 {
			t.Errorf("list %s %s sent %d request(s), want 1", flag, kv[1], len(q)-before)
			continue
		}
		if got, _ := url.ParseQuery(q[before]); got.Get(kv[0]) != kv[1] {
			t.Errorf("list %s %s sent query %q", flag, kv[1], q[before])
		}
	}
}
