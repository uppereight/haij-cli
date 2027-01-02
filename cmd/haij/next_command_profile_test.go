package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/uppereight/haij-cli/internal/catalog"
)

// Tests for #106: with --profile on the line, every `haij …` command the
// CLI prints for the reader to run next names that profile, so that one
// pasted later reaches the same workspace. They run the real binary, since
// it is main that reads --profile.

// nextProfile needs quotes in a shell, as a profile's name may.
const nextProfile = "acme staging"

// nextLines has a line for every row of the catalogue: arguments haij
// answers with success. A new command needs its line here, and what it
// prints is then checked like the rest.
var nextLines = map[string]string{
	"haij auth login":                "--api-key haij_new --base-url URL",
	"haij auth whoami":               "",
	"haij auth entitlements":         "",
	"haij auth logout":               "",
	"haij link":                      "--default-form-id f1",
	"haij env pull":                  "",
	"haij env domains add":           "shop.example.com --idempotency-key k",
	"haij env domains remove":        "shop.example.com",
	"haij env consent enable":        "--idempotency-key k",
	"haij env tags add":              "--measurement-id G-1 --idempotency-key k",
	"haij forms list":                "--limit 1",
	"haij forms get":                 "f1",
	"haij forms create":              "--title T",
	"haij forms update":              "f1 --title T",
	"haij forms publish":             "f1 --idempotency-key k",
	"haij forms unpublish":           "f1",
	"haij forms archive":             "f1 --idempotency-key k",
	"haij forms restore":             "f1 --idempotency-key k",
	"haij forms delete":              "f1 --yes --idempotency-key k",
	"haij forms fields list":         "--form-id f1",
	"haij forms fields add":          "--form-id f1 --type short_text --idempotency-key k",
	"haij forms fields update":       "x1 --form-id f1 --label L",
	"haij forms fields remove":       "x1 --form-id f1",
	"haij forms pages list":          "--form-id f1",
	"haij forms pages add":           "--form-id f1 --title T --idempotency-key k",
	"haij forms pages update":        "p1 --form-id f1 --title T",
	"haij forms pages remove":        "p1 --form-id f1",
	"haij entries list":              "--form-id f1",
	"haij entries get":               "e1 --form-id f1",
	"haij entries create":            `--form-id f1 --data {"a":"b"}`,
	"haij workflows list":            "",
	"haij workflows get":             "w1",
	"haij workflows create":          "--name N --trigger-type manual",
	"haij workflows update":          "w1 --name N --idempotency-key k",
	"haij workflows publish":         "w1",
	"haij workflows unpublish":       "w1",
	"haij workflows destroy":         "w1",
	"haij workflows run":             "w1 --idempotency-key k",
	"haij webhooks list":             "",
	"haij webhooks get":              "h1",
	"haij webhooks create":           "--url https://example.com/h --events form.created --secret made-up-secret-1",
	"haij webhooks update":           "h1 --label L",
	"haij webhooks deliveries":       "h1",
	"haij webhooks retry":            "d1 --webhook-id h1",
	"haij webhooks destroy":          "h1",
	"haij webhooks test":             "h1",
	"haij templates list":            "",
	"haij templates get":             "t1",
	"haij templates preview":         "t1",
	"haij templates create":          "--name N --brief B",
	"haij templates update":          "t1 --name N",
	"haij templates blocks add":      "t1 --zone body --type text --idempotency-key k",
	"haij templates blocks update":   "t1 b1 --position 1",
	"haij templates blocks move":     "t1 b1 --position 1",
	"haij templates blocks remove":   "t1 b1",
	"haij templates locales add":     "t1 sv",
	"haij layout get":                "",
	"haij layout create":             "--idempotency-key k",
	"haij layout update":             `--design {"a":"b"}`,
	"haij layout blocks add":         "--zone footer --type text --idempotency-key k",
	"haij layout blocks update":      "b1 --position 1",
	"haij layout blocks move":        "b1 --position 1",
	"haij layout blocks remove":      "b1",
	"haij brand get":                 "",
	"haij contacts list":             "--tag VIP",
	"haij contacts count":            "",
	"haij contacts get":              "c1",
	"haij contacts upsert":           "--external-id x1",
	"haij contacts update":           "c1 --name N",
	"haij contacts tag add":          "c1 VIP",
	"haij contacts tag remove":       "c1 VIP",
	"haij contacts consent grant":    "c1 --basis b --statement s --obtained-at 2026-10-04T09:30:00Z --acknowledge",
	"haij contacts consent withdraw": "c1",
	"haij cases list":                "",
	"haij cases get":                 "c1",
	"haij cases create":              "--subject S",
	"haij cases update":              "c1 --subject S",
	"haij cases assign":              "c1 --nobody",
	"haij cases close":               "c1",
	"haij cases reopen":              "c1",
	"haij cases comment":             "c1 --body B",
	"haij cases comments":            "c1",
	"haij search":                    "lead",
	"haij apikeys list":              "",
	"haij apikeys create":            "--label L --scopes read",
	"haij apikeys revoke":            "k1",
	"haij listen":                    "--forward-to http://127.0.0.1:9 --once",
	"haij trigger":                   `form.created --inline {"a":"b"}`,
	"haij mcp serve":                 "",
	"haij mcp tools":                 "",
	"haij doctor":                    "",
	"haij commands":                  "",
}

// nextTexts are the commands inside a text that no line above gets haij to
// print, and two that stay without the profile. "@" is where it stands.
var nextTexts = []struct{ how, line, want string }{
	{"ok", "forms update f1 --locale=", "(haij@ forms get <id> lists them)"},
	{"ok", "forms pages update p1 --form-id f1 --locale=", "(haij@ forms get <form_id> lists them)"},
	{"ok", "forms fields update x1 --form-id f1 --locale=", "(haij@ forms get <form_id> lists them)"},
	{"ok", "forms fields update x1 --form-id f1 --page-id=", "(haij@ forms pages list)"},
	{"ok", "forms fields add --form-id f1", "(haij@ forms fields --help lists them)"},
	{"ok", "search --limit 1", "requires a query: haij@ search <query>"},
	{"ok", "templates create --name N --brief B --wait", "Preview it with: haij@ templates preview r1"},
	{"running", "templates create --name N --brief B --wait --timeout 1ms", "check again with haij@ templates get r1"},
	{"ok", "auth login --base-url URL", "re-run `haij@ auth login --base-url http://127.0.0.1:"},
	{"no address", "forms list", "run `haij@ auth login`"},
	{"ok", "forms list --no-such-flag --json", `"cmd":"haij@ forms list --help"`},
	{"ok", "no-such-command", "see haij@ --help"},
	// A key that this profile cannot revoke, signed out or in another workspace now.
	{"ok", "auth logout", "with `haij apikeys revoke <id>` from a profile that is still signed in (`haij apikeys list` shows its prefix)"},
	{"moved", "auth login --api-key haij_new --base-url URL", "with `haij apikeys revoke <id>` from a profile that is still signed in (`haij apikeys list` shows its prefix)"},
}

// nextLists are the paths a GET answers with a page of records.
var nextLists = regexp.MustCompile(`/(forms|fields|pages|entries|workflows|webhooks|deliveries|webhook_deliveries|email_templates|contacts|cases|comments|api_keys|search)$`)

// nextRefusals are haij's error codes for the statuses it refuses with.
var nextRefusals = map[string]string{"401": "unauthorized", "402": "payment_required", "403": "forbidden",
	"404": "not_found", "409": "generation_in_progress", "422": "validation_failed", "500": "internal_error"}

// nextAnswer is the fake haij. The first part of the path, which comes from
// the profile's base_url, says how it answers: a status refuses, anything
// else gets a record or a page of them.
func nextAnswer(w http.ResponseWriter, r *http.Request) {
	how, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	status, body := 200, ""
	record := `{"id":"r1","form_id":"f1","webhook_id":"h1","type":"entry","status":"failed","number":7,"count":1,"company_slug":"acme","cli":true,"mcp":true}`
	switch code := nextRefusals[how]; {
	case code != "":
		status, _ = strconv.Atoi(how)
		body = `{"error":{"code":"` + code + `","message":"Refused: this needs the contacts scope.","details":{"name":["is wrong"]}}}`
	case path == "oauth/device/code":
		body = `{"device_code":"d","user_code":"u","verification_uri":"none"}`
	case path == "oauth/device/token": // the code ran out, and a key made elsewhere is not revoked
		status, body = 400, `{"error":"expired_token"}`
	case path == "api/v1/events":
		body = `{"data":[],"has_more":false}`
	case strings.HasPrefix(path, "api/v1/email_templates") && how == "running":
		record = `{"id":"r1","generation":{"status":"running"}}`
	case strings.HasPrefix(path, "api/v1/email_templates"):
		record = `{"id":"r1","generation":{"status":"completed"}}`
	case path == "api/v1/brand":
		record = `{"plugins":{"reviews":{}}}`
	}
	switch {
	case body != "":
	case r.Method == http.MethodGet && nextLists.MatchString(path):
		body = `{"data":[` + record + `],"has_more":true,"next_cursor":"c2"}`
	default:
		body = `{"data":` + record + `,"warnings":[{"code":"fields_not_on_a_page","message":"W"},{"code":"field_not_on_a_page","message":"W"}]}`
	}
	// A write that carried a key is answered as a replay, which adds the
	// commands to check the record and to do it again.
	if r.Method != http.MethodGet && r.Header.Get("Idempotency-Key") != "" {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// nextHaij is the binary under test, the fake haij it talks to and a folder
// for its configs.
type nextHaij struct{ bin, url, dir string }

func newNextHaij(t *testing.T) nextHaij {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "haij")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	srv := httptest.NewServer(http.HandlerFunc(nextAnswer))
	t.Cleanup(srv.Close)
	return nextHaij{bin, srv.URL, dir}
}

// run runs one line with a config of its own, whose default profile is
// nextProfile. how names nextAnswer's answer, or how the config differs. It
// returns the exit code and all that haij printed, in which "@" stands for
// the profile spelled for a shell.
func (h nextHaij) run(t *testing.T, how string, line ...string) (int, string) {
	t.Helper()
	home, err := os.MkdirTemp(h.dir, "home")
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{"company_slug": "acme", "base_url": h.url + "/" + how, "token": "haij_old"}
	profiles := map[string]any{nextProfile: stored}
	switch how {
	case "no token":
		stored["token"] = ""
	case "no address":
		stored["base_url"] = ""
	case "moved":
		stored["company_slug"] = "other"
	case "no profile":
		profiles = nil
	}
	if how != "no config" {
		body, _ := json.Marshal(map[string]any{"default_profile": nextProfile, "profiles": profiles})
		if err := os.WriteFile(filepath.Join(home, "config.json"), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := make([]string, len(line))
	for i, word := range line {
		args[i] = strings.ReplaceAll(word, "URL", h.url+"/"+how)
	}
	cmd := exec.Command(h.bin, args...)
	cmd.Dir = home
	// No PATH, so it opens and runs nothing. A proxy that is not there for
	// every host but this one, so it reaches no real haij.
	cmd.Env = []string{"HOME=" + home, "HAIJ_CONFIG_HOME=" + home, "HAIJ_CWD=" + home, "HAIJ_SKIP_ENTITLEMENT_CHECK=1",
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1"}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Fatalf("haij %q: %v", args, err)
	}
	return cmd.ProcessState.ExitCode(), strings.NewReplacer(home, "HOME", " --profile '"+nextProfile+"'", "@").Replace(out.String())
}

// nextCommand matches a haij command by the first word after haij in the
// catalogue, with the "@" of its profile: after haij, or after the words
// of a command that spells its own --profile.
var nextCommand = func() *regexp.Regexp {
	var first []string
	for _, c := range catalog.All().Commands {
		first = append(first, strings.Fields(c.Name)[1])
	}
	return regexp.MustCompile(`haij(@?) (?:` + strings.Join(first, "|") + `)\b[ a-z]*(@?)`)
}()

// check runs named, a line of row's with --profile, and returns how many
// commands it suggests: each names the profile, and once. bare is the same
// line without --profile, which prints the same but for the profile.
func (h nextHaij) check(t *testing.T, row, how string, named, bare []string) int {
	t.Helper()
	exit, out := h.run(t, how, named...)
	commands := nextCommand.FindAllStringSubmatch(nextOnly(row, out), -1)
	for _, m := range commands {
		if (m[1] == "") == (m[2] == "") {
			t.Errorf("haij %q (%s) prints %q, want the profile in it once (a command in a text goes through cmdutil.NextCmd)", named, how, m[0])
		}
	}
	if how == "ok" {
		if exit != 0 {
			t.Errorf("haij %q: exit=%d, want success\n%s", named, exit, out)
		}
		// auth and doctor also print where the profile's name came from.
		if _, without := h.run(t, how, bare...); strings.ReplaceAll(out, "@", "") != without &&
			!strings.HasPrefix(row, "haij auth ") && row != "haij doctor" {
			t.Errorf("haij %q changes more than the profile:\n%s\nwithout it:\n%s", named, out, without)
		}
	}
	return len(commands)
}

// nextOnly is what row printed without the commands that are not for the
// reader to run next with this profile.
func nextOnly(row, out string) string {
	switch row {
	case "haij commands", "haij mcp tools": // all there is, then what to run next
		if i := strings.LastIndex(out, `"breadcrumbs":`); i >= 0 {
			return out[i:]
		}
		return ""
	case "haij listen": // its own name
		return strings.NewReplacer("haij listen stopped", "", "haij listen:", "").Replace(out)
	case "haij auth logout": // for another profile: this one is signed out now
		return strings.NewReplacer("`haij apikeys revoke", "", "`haij apikeys list` shows its prefix", "").Replace(out)
	}
	return out
}

// TestNextCommandsNameProfile walks the catalogue, with --profile before the
// command and after it: whatever haij answers, each command it suggests
// names the profile. Then come the commands inside a text that the walk
// does not get to.
func TestNextCommandsNameProfile(t *testing.T) {
	h := newNextHaij(t)
	flag := []string{"--profile", nextProfile}
	for _, c := range catalog.All().Commands {
		row := c.Name
		if strings.HasPrefix(row, "haij --") {
			continue // --help and --version suggest nothing
		}
		t.Run(row, func(t *testing.T) {
			t.Parallel()
			args, ok := nextLines[row]
			if !ok {
				t.Fatal("no line in nextLines: add one that haij answers with success")
			}
			text := strings.Fields(strings.TrimPrefix(row, "haij ") + " " + args)
			envelope := append(append([]string{}, text...), "--json")
			n := 0
			for _, how := range []string{"ok", "401", "402", "403", "404", "409", "422", "500", "no token", "no profile", "no config"} {
				if row == "haij mcp serve" && nextRefusals[how] != "" {
					continue // it asks haij nothing before a client does
				}
				n += h.check(t, row, how, append(append([]string{}, envelope...), flag...), envelope)
				switch how {
				case "ok", "403", "404", "409": // where a text differs from the envelope's
					n += h.check(t, row, how, append(append([]string{}, flag...), text...), text)
				}
			}
			if n == 0 {
				t.Error("no answer suggests a command, so this checks nothing")
			}
		})
	}
	for _, tc := range nextTexts {
		line := strings.Fields(tc.line)
		if _, out := h.run(t, tc.how, append(append([]string{}, flag...), line...)...); !strings.Contains(out, tc.want) {
			t.Errorf("haij %s (%s) with --profile: want %q in\n%s", tc.line, tc.how, tc.want, out)
		}
		bare := strings.ReplaceAll(tc.want, "@", "")
		if bare == tc.want {
			continue // it stays without the profile
		}
		if tc.how == "no address" {
			bare = "run `haij auth login@`" // a sign-in names its profile on every line (#145)
		}
		if _, out := h.run(t, tc.how, line...); !strings.Contains(out, bare) {
			t.Errorf("haij %s (%s) without --profile: want %q in\n%s", tc.line, tc.how, bare, out)
		}
	}
}
