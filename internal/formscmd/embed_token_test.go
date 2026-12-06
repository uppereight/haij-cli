package formscmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestFormsEmbedToken pins haij-cli#30: every form payload carries
// embed_token since haij#1399, drafts included. forms get and forms list
// show it (human and --json), and forms publish passes it through without
// a second read when the publication response already has the link.
func TestFormsEmbedToken(t *testing.T) {
	const (
		link     = "https://app.haij.eu/w/pubTok_22charsXXXXXXX"
		pubTok   = "pubTok_22charsXXXXXXX"
		draftTok = "draftTok-22charsXXXXX"
	)
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/forms":
			_, _ = w.Write([]byte(`{"data":[` +
				`{"id":"pub","title":"P","status":"published","widget_url":"` + link + `","embed_token":"` + pubTok + `"},` +
				`{"id":"draft","title":"D","status":"draft","widget_url":null,"embed_token":"` + draftTok + `"}` +
				`],"has_more":false}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/forms/draft":
			gets.Add(1)
			_, _ = w.Write([]byte(`{"data":{"id":"draft","title":"D","status":"draft","widget_url":null,"embed_token":"` + draftTok + `"}}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/forms/pub":
			gets.Add(1)
			_, _ = w.Write([]byte(`{"data":{"id":"pub","title":"P","status":"published","widget_url":"` + link + `","embed_token":"` + pubTok + `"}}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/forms/pub/publication":
			_, _ = w.Write([]byte(`{"data":{"id":"pub","title":"P","status":"published","widget_url":"` + link + `","embed_token":"` + pubTok + `"}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	configHome(t)
	writeProfile(t, srv.URL, "tok")
	run := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if exit := RunWith(args, "", false, &stdout, &stderr, stubFactory(srv)); exit != 0 {
			t.Fatalf("%v: exit=%d stderr=%s", args, exit, stderr.String())
		}
		return stdout.String()
	}

	if out := run("get", "draft"); !strings.Contains(out, "embed_token:  "+draftTok) {
		t.Errorf("get (human) on a draft has no embed_token line:\n%s", out)
	}
	var got struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal([]byte(run("get", "draft", "--json")), &got)
	if string(got.Data["embed_token"]) != `"`+draftTok+`"` {
		t.Errorf("get --json embed_token = %s, want %q", got.Data["embed_token"], draftTok)
	}

	out := run("list")
	if !strings.Contains(out, "EMBED TOKEN") || !strings.Contains(out, pubTok) || !strings.Contains(out, draftTok) {
		t.Errorf("list (human) lacks the embed token column:\n%s", out)
	}
	var list struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal([]byte(run("list", "--json")), &list)
	if len(list.Data) != 2 || string(list.Data[1]["embed_token"]) != `"`+draftTok+`"` {
		t.Errorf("list --json data[].embed_token missing: %+v", list.Data)
	}

	gets.Store(0)
	var pub struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal([]byte(run("publish", "pub", "--json", "--no-idempotency")), &pub)
	if string(pub.Data["embed_token"]) != `"`+pubTok+`"` || string(pub.Data["widget_url"]) != `"`+link+`"` {
		t.Errorf("publish --json: embed_token=%s widget_url=%s", pub.Data["embed_token"], pub.Data["widget_url"])
	}
	if n := gets.Load(); n != 0 {
		t.Errorf("publish read the form %d time(s) although the response had widget_url", n)
	}
}
