package cmdutil

import (
	"bytes"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/envelope"
)

// TestListSuccess pins #41: a list command's data is the plain list
// (never null) with meta beside it; the legacy shape is returned as given
// and carries no meta.
func TestListSuccess(t *testing.T) {
	type row struct {
		ID string `json:"id"`
	}
	cases := []struct {
		name  string
		env   envelope.Envelope
		wants []string
	}{
		{"page with more", ListSuccess([]row{{"a"}}, true, "a", "s", nil, false, nil),
			[]string{`"data":[{"id":"a"}]`, `"meta":{"has_more":true,"next_cursor":"a"}`}},
		{"last page", ListSuccess([]row{{"b"}}, false, "", "s", nil, false, nil),
			[]string{`"data":[{"id":"b"}]`, `"meta":{"has_more":false,"next_cursor":null}`}},
		{"nil slice reads empty", ListSuccess([]row(nil), false, "", "s", nil, false, nil),
			[]string{`"data":[]`, `"meta":{"has_more":false,"next_cursor":null}`}},
		{"legacy", ListSuccess([]row{{"c"}}, true, "c", "s", nil, true, map[string]any{"data": []row{{"c"}}, "has_more": true}),
			[]string{`"data":{"data":[{"id":"c"}],"has_more":true}`}},
	}
	for _, c := range cases {
		b, err := envelope.Render(c.env)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range c.wants {
			if !strings.Contains(string(b), w) {
				t.Errorf("%s: %s lacks %s", c.name, b, w)
			}
		}
		if c.name == "legacy" && strings.Contains(string(b), `"meta"`) {
			t.Errorf("legacy shape gained meta: %s", b)
		}
	}
	// A command that is not a list never prints meta.
	if b, _ := envelope.Render(envelope.Success(map[string]int{"count": 1}, "s", nil)); strings.Contains(string(b), "meta") {
		t.Errorf("non-list envelope has meta: %s", b)
	}
}

func TestTakeLegacyEnvelope(t *testing.T) {
	t.Setenv(LegacyEnvelopeEnv, "")
	var stderr bytes.Buffer
	args, legacy := TakeLegacyEnvelope([]string{"--limit", "5", "--legacy-envelope", "q"}, &stderr)
	if !legacy || strings.Join(args, " ") != "--limit 5 q" {
		t.Errorf("flag: legacy=%v args=%v", legacy, args)
	}
	if !strings.Contains(stderr.String(), "0.14") {
		t.Errorf("no deprecation warning: %q", stderr.String())
	}

	stderr.Reset()
	if _, legacy := TakeLegacyEnvelope([]string{"--limit", "5"}, &stderr); legacy || stderr.Len() != 0 {
		t.Errorf("no flag: legacy=%v stderr=%q", legacy, stderr.String())
	}

	t.Setenv(LegacyEnvelopeEnv, "1")
	stderr.Reset()
	if _, legacy := TakeLegacyEnvelope(nil, &stderr); !legacy || stderr.Len() == 0 {
		t.Errorf("env: legacy=%v stderr=%q", legacy, stderr.String())
	}
}
