package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

// TestMCPListCasesRefusesUnknownFilterValue: haij_list_cases with a
// status or waiting_on outside the tool's enum, or one that is no string
// at all (a list of statuses), must answer validation_failed and send
// nothing. The server checks no argument against a tool's schema, the
// handler dropped what it could not read, and haij ignores a value it
// does not know (openapi.yaml, listCases), so the call answered every
// case as if they matched the filter.
func TestMCPListCasesRefusesUnknownFilterValue(t *testing.T) {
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

	call := func(id int, arguments string) string {
		return `{"jsonrpc":"2.0","id":` + strconv.Itoa(id) + `,"method":"tools/call","params":{"name":"haij_list_cases","arguments":` + arguments + `}}` + "\n"
	}
	stdin := strings.NewReader(
		call(1, `{"status":"open"}`) +
			call(2, `{"waiting_on":"nobody"}`) +
			call(3, `{"status":["new","in_progress"]}`) +
			call(4, `{"status":"done","waiting_on":"customer"}`))
	var stdout, stderr bytes.Buffer
	factory := cmdutil.ClientFactory(func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	})
	if exit := mcpcmd.RunServeWith(nil, "", false, stdin, &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("mcp serve exit=%d stderr=%s", exit, stderr.String())
	}

	type answer struct {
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
	answers := map[int]answer{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		var a answer
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatalf("not a JSON-RPC answer: %v\n%s", err, line)
		}
		answers[a.ID] = a
	}
	if len(answers) != 4 {
		t.Fatalf("got %d answers, want 4:\n%s", len(answers), stdout.String())
	}
	for i, args := range []string{`status "open"`, `waiting_on "nobody"`, `status ["new","in_progress"]`} {
		if a := answers[i+1]; !a.Result.IsError || a.Result.Meta.Haij.Code != "validation_failed" {
			t.Errorf("haij_list_cases with %s: isError=%v code=%q, want validation_failed: haij ignores the value, so the answer is every case",
				args, a.Result.IsError, a.Result.Meta.Haij.Code)
		}
	}
	if a := answers[4]; a.Result.IsError {
		t.Errorf("haij_list_cases with status done and waiting_on customer was refused (code %q)", a.Result.Meta.Haij.Code)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 1 {
		t.Fatalf("the four calls sent %d request(s), want only the valid one: %q", len(queries), queries)
	}
	if q, _ := url.ParseQuery(queries[0]); q.Get("status") != "done" || q.Get("waiting_on") != "customer" {
		t.Errorf("the valid call sent query %q", queries[0])
	}
}
