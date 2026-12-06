package catalog

import "testing"

// TestCatalogIdempotentClaims pins #47's catalogue side: a command whose
// every run writes again does not claim idempotent: true, and a state
// change that lost its derived Idempotency-Key still is idempotent by
// itself (publishing a published form leaves it published).
func TestCatalogIdempotentClaims(t *testing.T) {
	want := map[string]bool{
		"haij apikeys create":            false,
		"haij contacts consent grant":    false,
		"haij webhooks create":           false,
		"haij forms publish":             true,
		"haij forms archive":             true,
		"haij forms restore":             true,
		"haij workflows update":          true,
		"haij contacts consent withdraw": true,
	}
	for name, idem := range want {
		c, ok := Find(name)
		if !ok {
			t.Errorf("%s: not in the catalogue", name)
			continue
		}
		if c.Idempotent != idem {
			t.Errorf("%s: idempotent=%v, want %v", name, c.Idempotent, idem)
		}
	}
}
