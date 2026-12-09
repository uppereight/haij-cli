package fieldtypes

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/uppereight/haij-cli/internal/haijref"
)

// spec returns haij's openapi.yaml and where it came from: the live URL
// in $HAIJ_OPENAPI_URL (CI sets it, so there this never skips), else a
// haij checkout beside this repo (haijref), else ok=false.
func spec(t *testing.T) (body []byte, from string, ok bool) {
	t.Helper()
	if url := os.Getenv("HAIJ_OPENAPI_URL"); url != "" {
		c := &http.Client{Timeout: 30 * time.Second}
		resp, err := c.Get(url)
		if err != nil {
			t.Fatalf("fetch %s: %v", url, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("fetch %s: %s", url, resp.Status)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", url, err)
		}
		return b, url, true
	}
	src, from, ok := haijref.Read("app/public/openapi.yaml")
	return []byte(src), "haij " + from, ok
}

// TestSnapshotMatchesSpec (#2) is the drift check: the snapshot must be
// the spec's FormField.type enum, in its order. With
// HAIJ_UPDATE_SNAPSHOT=1 it rewrites field_types.txt instead of failing.
func TestSnapshotMatchesSpec(t *testing.T) {
	body, from, ok := spec(t)
	if !ok {
		t.Skip("no spec: set HAIJ_OPENAPI_URL=https://app.haij.eu/openapi.yaml, or put a haij checkout beside this repo")
	}
	want, err := FromOpenAPI(body)
	if err != nil {
		t.Fatalf("%s: %v", from, err)
	}
	got := All()
	if strings.Join(got, " ") == strings.Join(want, " ") {
		return
	}
	if os.Getenv("HAIJ_UPDATE_SNAPSHOT") == "1" {
		if err := os.WriteFile("field_types.txt", []byte(Snapshot(Header(), want)), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("rewrote field_types.txt from %s: %v", from, want)
		return
	}
	t.Errorf("field_types.txt differs from the field-type enum in %s\n  new in haij:      %v\n  gone from haij:   %v\n"+
		"Refresh it: HAIJ_OPENAPI_URL=https://app.haij.eu/openapi.yaml HAIJ_UPDATE_SNAPSHOT=1 go test -count=1 -run TestSnapshotMatchesSpec ./internal/fieldtypes",
		from, minus(want, got), minus(got, want))
}

// TestSnapshotMatchesRuby: where a haij checkout sits beside this repo,
// the snapshot also equals FormField::FIELD_TYPES, the constant the
// spec's enum is pinned to on haij's side.
func TestSnapshotMatchesRuby(t *testing.T) {
	src, from, ok := haijref.Read("app/app/models/form_field.rb")
	if !ok {
		t.Skip("no haij checkout beside this repo (set HAIJ_REPO_DIR)")
	}
	want := haijref.WordList(src, "FIELD_TYPES")
	if len(want) == 0 {
		t.Fatalf("FIELD_TYPES not found in form_field.rb (%s)", from)
	}
	got := All()
	if missing, extra := minus(want, got), minus(got, want); len(missing)+len(extra) > 0 {
		t.Errorf("field_types.txt differs from FormField::FIELD_TYPES (%s)\n  missing here: %v\n  only here:    %v", from, missing, extra)
	}
}

func TestSnapshotIsWellFormed(t *testing.T) {
	types := All()
	if len(types) < 20 {
		t.Fatalf("only %d field types in field_types.txt", len(types))
	}
	seen := map[string]bool{}
	for _, typ := range types {
		if seen[typ] || strings.ContainsAny(typ, " \t\"") {
			t.Errorf("bad or repeated type %q", typ)
		}
		seen[typ] = true
	}
	for typ := range Layout {
		if !seen[typ] {
			t.Errorf("Layout names %q, which the snapshot does not have", typ)
		}
	}
	// Rewriting keeps the header and is stable.
	if got := Snapshot(Header(), types); got != Header() {
		t.Errorf("Snapshot(Header(), All()) does not reproduce field_types.txt:\n%s", got)
	}
}

const fixture = `components:
  schemas:
    FormField:
      type: object
      properties:
        id:
          type: string
        type:
          type: string
          description: One of the form builder's field types.
          enum:
          - short_text
          - "email"
        label:
          type: string
    FormDetail:
      type: object
    FormFieldCreateRequest:
      type: object
      properties:
        field:
          type: object
          properties:
            field_type:
              type: string
              enum:
              - short_text
              - email
            label:
              type: string
    FormFieldUpdateRequest:
      type: object
      properties:
        field:
          type: object
          properties:
            field_type:
              type: string
              enum:
              - short_text
              - email
`

func TestFromOpenAPI(t *testing.T) {
	got, err := FromOpenAPI([]byte(fixture))
	if err != nil || strings.Join(got, " ") != "short_text email" {
		t.Fatalf("got %v, %v", got, err)
	}

	// A spec that moved is an error, never an empty list.
	for name, spec := range map[string]string{
		"no schema":      strings.Replace(fixture, "    FormField:\n", "    Field:\n", 1),
		"no enum":        strings.Replace(fixture, "          enum:\n          - short_text\n          - \"email\"\n", "", 1),
		"requests drift": strings.Replace(fixture, "              - email\n            label:", "              - email\n              - rating\n            label:", 1),
		"no property":    strings.Replace(fixture, "            field_type:\n              type: string\n              enum:\n              - short_text\n              - email\n            label:", "            label:", 1),
	} {
		if got, err := FromOpenAPI([]byte(spec)); err == nil {
			t.Errorf("%s: no error (got %v)", name, got)
		}
	}
}

func minus(a, b []string) []string {
	seen := map[string]bool{}
	for _, x := range b {
		seen[x] = true
	}
	var out []string
	for _, x := range a {
		if !seen[x] {
			out = append(out, x)
		}
	}
	return out
}
