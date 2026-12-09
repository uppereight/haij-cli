package formscmd

import (
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/fieldtypes"
	"github.com/uppereight/haij-cli/internal/haijref"
)

// TestFieldsHelpListsSnapshot (#2): `haij forms fields --help` lists
// every type in the spec snapshot, each once. Offline, so it runs in CI.
func TestFieldsHelpListsSnapshot(t *testing.T) {
	block := fieldsHelpText[strings.Index(fieldsHelpText, "Field types:"):]
	block = block[:strings.Index(block, "\n\n")]
	count := map[string]int{}
	for _, w := range strings.Fields(block) {
		count[w]++
	}
	for _, typ := range fieldtypes.All() {
		if count[typ] != 1 {
			t.Errorf("haij forms fields --help lists %q %d times, want once:\n%s", typ, count[typ], block)
		}
	}
}

// TestFieldsHelpListsHaijTypes (#9, #51): `haij forms fields --help`
// lists the field types by hand; every FormField::FIELD_TYPES entry must
// be in it. Skips without a haij checkout beside this repo.
func TestFieldsHelpListsHaijTypes(t *testing.T) {
	src, from, ok := haijref.Read("app/app/models/form_field.rb")
	if !ok {
		t.Skip("no haij checkout beside this repo (set HAIJ_REPO_DIR)")
	}
	types := haijref.WordList(src, "FIELD_TYPES")
	if len(types) == 0 {
		t.Fatalf("FIELD_TYPES not found in form_field.rb (%s)", from)
	}
	listed := map[string]bool{}
	for _, w := range strings.Fields(fieldsHelpText) {
		listed[w] = true
	}
	for _, typ := range types {
		if !listed[typ] {
			t.Errorf("haij forms fields --help does not list %q (FormField::FIELD_TYPES, %s)", typ, from)
		}
	}
}
