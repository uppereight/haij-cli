package client

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestFormFieldInputParent: parent_field_id is sent as the id, as null
// with TopLevel (move out of a container), or not at all; the other keys
// marshal as before (haij#2641, #79).
func TestFormFieldInputParent(t *testing.T) {
	id, label, zero := "rep1", "Name", 0
	cases := []struct {
		name string
		in   FormFieldInput
		want string
	}{
		{"neither", FormFieldInput{Label: &label}, `{"label":"Name"}`},
		{"into a container", FormFieldInput{Label: &label, ParentFieldID: &id, ColumnIndex: &zero},
			`{"column_index":0,"label":"Name","parent_field_id":"rep1"}`},
		{"to the top level", FormFieldInput{TopLevel: true}, `{"parent_field_id":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, err := json.Marshal(map[string]any{"field": c.in})
			if err != nil {
				t.Fatal(err)
			}
			if got := string(b); got != `{"field":`+c.want+`}` {
				t.Errorf("got %s, want {\"field\":%s}", got, c.want)
			}
		})
	}
}

// TestFormFieldReadsParent: a field's parent_field_id and column_index
// are kept, and --json gives null at the top level.
func TestFormFieldReadsParent(t *testing.T) {
	var f FormField
	if err := json.Unmarshal([]byte(`{"id":"c1","type":"email","parent_field_id":"rep1","column_index":0}`), &f); err != nil {
		t.Fatal(err)
	}
	if f.ParentFieldID == nil || *f.ParentFieldID != "rep1" || f.ColumnIndex == nil || *f.ColumnIndex != 0 {
		t.Errorf("parent not read: %+v", f)
	}
	b, _ := json.Marshal(FormField{ID: "f1"})
	if s := string(b); !strings.Contains(s, `"parent_field_id":null`) || !strings.Contains(s, `"column_index":null`) {
		t.Errorf("top-level field marshals as %s", s)
	}
}
