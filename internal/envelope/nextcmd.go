package envelope

import (
	"regexp"
	"strings"
)

// namesProfile matches a command that names a profile itself, after haij or
// after the command words: before any value, which may hold any text.
var namesProfile = regexp.MustCompile(`^haij ([a-z]+ )*--profile `)

// WithProfile puts --profile name right after haij. A command of another
// program, one that names a profile itself and a blank name change nothing.
func WithProfile(cmd, name string) string {
	if name == "" || !strings.HasPrefix(cmd, "haij ") || namesProfile.MatchString(cmd) {
		return cmd
	}
	return "haij --profile " + ShellQuote(name) + strings.TrimPrefix(cmd, "haij")
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9._@:/+=,-]+$`)

// ShellQuote returns s as one POSIX shell word, for a breadcrumb command
// a person or agent pastes back: unchanged when it is plain, otherwise
// single-quoted.
func ShellQuote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
