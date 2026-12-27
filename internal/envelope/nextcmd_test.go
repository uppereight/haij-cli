package envelope

import "testing"

// TestWithProfile: the profile goes right after haij, once, as one word of
// a shell, and only into a haij command (#106).
func TestWithProfile(t *testing.T) {
	for _, tc := range []struct{ name, cmd, want string }{
		{"acme", "haij forms get f1", "haij --profile acme forms get f1"},
		{"acme staging", "haij --help", "haij --profile 'acme staging' --help"},
		{"o'brien", "haij doctor", `haij --profile 'o'\''brien' doctor`},
		{"acme", "haij env pull --json | jq .data", "haij --profile acme env pull --json | jq .data"},
		{"", "haij forms list", "haij forms list"},
		{"acme", "jq .data", "jq .data"},
		// A command that names a profile keeps the one it names.
		{"acme", "haij auth login --profile other --api-key <token>", "haij auth login --profile other --api-key <token>"},
		{"acme", "haij --profile other forms list", "haij --profile other forms list"},
		// One in a value is text.
		{"acme", "haij forms update f1 --title 'a --profile b'", "haij --profile acme forms update f1 --title 'a --profile b'"},
	} {
		if got := WithProfile(tc.cmd, tc.name); got != tc.want {
			t.Errorf("WithProfile(%q, %q) = %q, want %q", tc.cmd, tc.name, got, tc.want)
		}
	}
}
