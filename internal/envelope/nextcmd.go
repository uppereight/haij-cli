package envelope

import (
	"regexp"
	"strings"
)

// lineProfile is the profile --profile named on this command line, "" when
// it named none. One process runs one command line, so cmd/haij sets it
// once, before any command runs, as it sets authcmd.Version.
var lineProfile string

// NameProfile says which profile --profile named on this command line; a
// blank name is none. Every `haij …` command this run suggests then names
// it too, so that one pasted later reaches the same workspace (#106).
// The func it returns puts the name from before back.
func NameProfile(name string) (restore func()) {
	before := lineProfile
	lineProfile = strings.TrimSpace(name)
	return func() { lineProfile = before }
}

// NextCmd is cmd, a `haij …` command for the reader to run next, with the
// profile this command line named. A breadcrumb needs no NextCmd: Render
// does the same to each. A command in a line of text or in a message does.
func NextCmd(cmd string) string { return WithProfile(cmd, lineProfile) }

// ProfileWord is name as the value of a --profile that a command spells
// itself. A name this line gave is one shell word; one that HAIJ_PROFILE,
// .haij.yaml or default_profile gave is printed as it always was.
func ProfileWord(name string) string {
	if lineProfile == "" {
		return name
	}
	return ShellQuote(name)
}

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
