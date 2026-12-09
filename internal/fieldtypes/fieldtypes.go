// Package fieldtypes holds the form builder's field types: a snapshot of
// the enum haij's OpenAPI spec gives FormField.type (haij #2570), kept in
// field_types.txt and embedded in the binary. The MCP tools' `type` enum
// and `haij forms fields --help` are built from it, so nothing here copies
// the list by hand (#2).
//
// TestSnapshotMatchesSpec compares the snapshot with the spec, live from
// $HAIJ_OPENAPI_URL (CI sets it) or from a haij checkout beside this repo,
// and rewrites it with HAIJ_UPDATE_SNAPSHOT=1.
package fieldtypes

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed field_types.txt
var snapshot string

// All returns the field types in the spec's order.
func All() []string {
	return parseSnapshot(snapshot)
}

func parseSnapshot(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// Layout are the types that lay a form out and collect no answer. The
// spec does not say which these are; a type haij adds that is missing
// here is listed with the answer types, which is still true of the
// list as a whole.
var Layout = map[string]bool{
	"heading": true, "paragraph": true, "image": true, "divider": true,
	"spacer": true, "columns": true, "button": true,
}

// FromOpenAPI reads the field-type enum from haij's openapi.yaml: the
// enum of FormField.type and of field_type on FormFieldCreateRequest and
// FormFieldUpdateRequest. It fails when one is missing or they differ,
// so a spec that moved is an error, never a silent empty list. The spec
// is read line by line (this module has no YAML dependency); it relies
// on the two-space indentation haij's spec is written in.
func FromOpenAPI(spec []byte) ([]string, error) {
	lines := strings.Split(string(spec), "\n")
	places := []struct{ schema, key string }{
		{"FormField", "type"},
		{"FormFieldCreateRequest", "field_type"},
		{"FormFieldUpdateRequest", "field_type"},
	}
	var first []string
	for _, p := range places {
		got, err := enumOf(lines, p.schema, p.key)
		if err != nil {
			return nil, err
		}
		if first == nil {
			first = got
			continue
		}
		if strings.Join(got, " ") != strings.Join(first, " ") {
			return nil, fmt.Errorf("openapi: %s.%s enum %v differs from FormField.type %v", p.schema, p.key, got, first)
		}
	}
	return first, nil
}

// enumOf finds components.schemas.<schema> (indent 4), the first
// property <key> inside it, and that property's enum items.
func enumOf(lines []string, schema, key string) ([]string, error) {
	start := -1
	for i, l := range lines {
		if l == "    "+schema+":" {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("openapi: schema %s not found", schema)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if l := lines[i]; l != "" && indent(l) <= 4 {
			end = i
			break
		}
	}
	for i := start + 1; i < end; i++ {
		if strings.TrimSpace(lines[i]) != key+":" {
			continue
		}
		keyIndent := indent(lines[i])
		for j := i + 1; j < end && (lines[j] == "" || indent(lines[j]) > keyIndent); j++ {
			if strings.TrimSpace(lines[j]) != "enum:" {
				continue
			}
			var items []string
			for k := j + 1; k < end; k++ {
				t := strings.TrimSpace(lines[k])
				if !strings.HasPrefix(t, "- ") {
					break
				}
				items = append(items, strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "- ")), `"'`))
			}
			if len(items) == 0 {
				return nil, fmt.Errorf("openapi: %s.%s has an empty enum", schema, key)
			}
			return items, nil
		}
		return nil, fmt.Errorf("openapi: %s.%s has no enum", schema, key)
	}
	return nil, fmt.Errorf("openapi: %s has no property %s", schema, key)
}

func indent(l string) int {
	return len(l) - len(strings.TrimLeft(l, " "))
}

// Snapshot renders types as field_types.txt, keeping header's comment
// lines (the file's own, when rewriting it).
func Snapshot(header string, types []string) string {
	var b strings.Builder
	for _, line := range strings.Split(header, "\n") {
		if strings.HasPrefix(line, "#") {
			b.WriteString(line + "\n")
		}
	}
	for _, t := range types {
		b.WriteString(t + "\n")
	}
	return b.String()
}

// Header is the embedded snapshot's comment block.
func Header() string { return snapshot }
