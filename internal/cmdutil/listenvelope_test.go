package cmdutil

import (
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/envelope"
)

// TestListSuccess pins #41: a list command's data is the plain list
// (never null) with meta beside it.
func TestListSuccess(t *testing.T) {
	type row struct {
		ID string `json:"id"`
	}
	cases := []struct {
		name  string
		env   envelope.Envelope
		wants []string
	}{
		{"page with more", ListSuccess([]row{{"a"}}, true, "a", "s", nil),
			[]string{`"data":[{"id":"a"}]`, `"meta":{"has_more":true,"next_cursor":"a"}`}},
		{"last page", ListSuccess([]row{{"b"}}, false, "", "s", nil),
			[]string{`"data":[{"id":"b"}]`, `"meta":{"has_more":false,"next_cursor":null}`}},
		{"nil slice reads empty", ListSuccess([]row(nil), false, "", "s", nil),
			[]string{`"data":[]`, `"meta":{"has_more":false,"next_cursor":null}`}},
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
	}
	// A command that is not a list never prints meta.
	if b, _ := envelope.Render(envelope.Success(map[string]int{"count": 1}, "s", nil)); strings.Contains(string(b), "meta") {
		t.Errorf("non-list envelope has meta: %s", b)
	}
}
