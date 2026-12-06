package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestResponseInfoReplay pins how the client tells a replayed
// Idempotency-Key answer from a fresh one (#47).
func TestResponseInfoReplay(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		header   string
		key      string
		create   bool // CreateForm (fresh 201) instead of ArchiveForm (fresh 200)
		replayed bool
	}{
		{"create answered 201", 201, "", "k", true, false},
		{"create answered 200 is a replay", 200, "", "k", true, true},
		{"create answered 200 without a key is not", 200, "", "", true, false},
		{"archive 200 without the header is undetectable", 200, "", "k", false, false},
		{"archive with the header", 200, "true", "k", false, true},
		{"header value is case-insensitive", 200, " TRUE ", "k", false, true},
		{"header false", 200, "false", "k", false, false},
		{"header without a key is ignored", 200, "true", "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header != "" {
					w.Header().Set(ReplayHeader, tc.header)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"data":{"id":"f1","status":"archived"}}`))
			}))
			defer srv.Close()
			c := New(Config{BaseURL: srv.URL, Token: "t"})
			var info ResponseInfo
			ctx := WithResponseInfo(context.Background(), &info)
			var err error
			if tc.create {
				_, err = c.CreateForm(ctx, FormCreateInput{Title: "T"}, tc.key)
			} else {
				_, err = c.ArchiveForm(ctx, "f1", tc.key)
			}
			if err != nil {
				t.Fatal(err)
			}
			if info.Replayed != tc.replayed || info.Status != tc.status {
				t.Errorf("Replayed=%v Status=%d, want %v %d", info.Replayed, info.Status, tc.replayed, tc.status)
			}
		})
	}
}

// TestResponseInfoKeepsTheWrite: PublishForm's follow-up GET (an older
// server's publication answer has no link) does not overwrite what the
// publish's own answer said.
func TestResponseInfoKeepsTheWrite(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			w.Header().Set(ReplayHeader, "true")
			_, _ = w.Write([]byte(`{"data":{"id":"f1","status":"published"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"id":"f1","status":"published","widget_url":"https://x/w/t"}}`))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Token: "t"})
	var info ResponseInfo
	if _, err := c.PublishForm(WithResponseInfo(context.Background(), &info), "f1", "k"); err != nil {
		t.Fatal(err)
	}
	if !info.Replayed {
		t.Error("the follow-up GET cleared Replayed")
	}
}
