package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/mcpcmd"
	"github.com/uppereight/haij-cli/internal/profile"
)

func checkInvalidWorkflowToolArguments(t *testing.T, name, args string) {
	t.Helper()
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
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"data":{"id":"w1","name":"Lead follow-up","status":"draft","trigger_type":"schedule"}}`)
			return
		}
		io.WriteString(w, `{"data":[],"has_more":false}`)
	}))
	defer srv.Close()
	factory := func(p *profile.Profile, _ string) *client.Client {
		return client.New(client.Config{BaseURL: srv.URL, Token: p.Token})
	}
	stdin := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}` + "\n")
	var stdout, stderr bytes.Buffer
	if exit := mcpcmd.RunServeWith(nil, "", false, stdin, &stdout, &stderr, factory); exit != 0 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", exit, &stdout, &stderr)
	}
	var reply struct {
		Error  json.RawMessage `json:"error"`
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if !reply.Result.IsError && reply.Error == nil {
		t.Errorf("invalid arguments gave a successful result: %s", &stdout)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("invalid arguments sent %d request(s), want none", got)
	}
}

func TestMCPWorkflowListRejectsInvalidNumericLimit(t *testing.T) {
	for _, limit := range []string{"1.5", "0", "101"} {
		t.Run(limit, func(t *testing.T) {
			checkInvalidWorkflowToolArguments(t, "haij_list_workflows", `{"limit":`+limit+`}`)
		})
	}
}

func TestMCPWorkflowCreateRejectsUnsupportedDefinition(t *testing.T) {
	checkInvalidWorkflowToolArguments(t, "haij_create_workflow", `{"name":"Lead follow-up","trigger_type":"schedule","definition":{"steps":[{"type":"send_email"}]}}`)
}
