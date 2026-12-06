package catalog

import "testing"

// TestCatalogExternalClaims pins #48: a command that can make haij send
// something outside it (email, a webhook delivery) says external: true.
// entries create runs a web submission's fan-out (entry.created webhooks,
// notification and confirmation emails, workflows); workflows run
// executes the workflow's steps.
func TestCatalogExternalClaims(t *testing.T) {
	for _, name := range []string{
		"haij entries create",
		"haij workflows run",
		"haij webhooks test",
		"haij trigger",
	} {
		c, ok := Find(name)
		if !ok {
			t.Errorf("%s: not in the catalogue", name)
			continue
		}
		if !c.External {
			t.Errorf("%s: external=false", name)
		}
	}
}
