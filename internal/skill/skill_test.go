package skill

import (
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/fieldtypes"
)

// TestSkillListsFieldTypes (#2): the manual's field-type paragraph names
// every type in the spec snapshot, so a type haij adds is not missing
// from what an agent reads.
func TestSkillListsFieldTypes(t *testing.T) {
	i := strings.Index(Markdown, "Field types: `")
	if i < 0 {
		t.Fatal(`SKILL.md has no "Field types: ` + "`" + `" paragraph`)
	}
	para := Markdown[i:]
	para = para[:strings.Index(para, "\n\n")]
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(para, func(r rune) bool { return r == ' ' || r == '\n' || r == '`' || r == ',' || r == '.' }) {
		words[w] = true
	}
	for _, typ := range fieldtypes.All() {
		if !words[typ] {
			t.Errorf("SKILL.md's field-type paragraph does not name %q:\n%s", typ, para)
		}
	}
}
