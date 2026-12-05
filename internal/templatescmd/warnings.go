package templatescmd

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
)

// Warning is one block of a template that would reach a recipient
// broken: a link left as a placeholder, or a form block with no form.
// It is a hint, not a failure: the command's exit code does not change.
type Warning struct {
	BlockID   string `json:"block_id"`
	BlockType string `json:"block_type"`
	// Locale is the content slot the problem is in. Empty for a setting
	// that is one for every locale (a rating's form).
	Locale  string `json:"locale,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Warning codes.
const (
	codePlaceholderURL     = "placeholder_url"
	codeRatingWithoutForm  = "rating_without_form"
	codeFormCTAWithoutForm = "form_cta_without_form"
)

// templateView is the --json data of `templates get` and of a finished
// `templates create --wait`: the template as the API sends it, plus the
// warnings the CLI found in its blocks. Warnings is always an array.
type templateView struct {
	*client.EmailTemplate
	Warnings []Warning `json:"warnings"`
}

func viewOf(t *client.EmailTemplate) templateView {
	return templateView{EmailTemplate: t, Warnings: templateWarnings(t)}
}

// templateWarnings checks each block the way haij's HTML compiler will
// render it (app/services/email_templates/html_compiler.rb):
//
//   - a Button with no url, or url "#", renders href="#";
//   - an Image whose link_url is "#" links nowhere (no link_url is fine:
//     the image is not a link);
//   - a Rating with no form_id renders its options as dead links;
//   - a Form CTA with no form_id renders nothing at all.
//
// A block's content is per locale ({"en": {...}, "sv": {...}}). A
// button's url is copy, so each locale slot is checked; a form is a
// setting shared by every slot, so it is missing only when no slot has it.
func templateWarnings(t *client.EmailTemplate) []Warning {
	warnings := []Warning{}
	if t == nil {
		return warnings
	}
	for _, block := range t.Blocks {
		kind, _ := block["block_type"].(string)
		id := idString(block["id"])
		slots := contentSlots(block["content"])
		switch kind {
		case "button":
			if len(slots) == 0 {
				warnings = append(warnings, placeholderURL(id, kind, "", "url", ""))
			}
			for _, locale := range sortedSlotKeys(slots) {
				url := strings.TrimSpace(stringOf(slots[locale]["url"]))
				if url == "" || url == "#" {
					warnings = append(warnings, placeholderURL(id, kind, locale, "url", url))
				}
			}
		case "image":
			for _, locale := range sortedSlotKeys(slots) {
				if strings.TrimSpace(stringOf(slots[locale]["link_url"])) == "#" {
					warnings = append(warnings, placeholderURL(id, kind, locale, "link_url", "#"))
				}
			}
		case "rating":
			if !anySlotHas(slots, "form_id") {
				warnings = append(warnings, Warning{BlockID: id, BlockType: kind, Code: codeRatingWithoutForm,
					Message: "rating block has no form_id: its options link to \"#\"; pick the form in haij before sending"})
			}
		case "form_cta":
			if !anySlotHas(slots, "form_id") {
				warnings = append(warnings, Warning{BlockID: id, BlockType: kind, Code: codeFormCTAWithoutForm,
					Message: "form CTA block has no form_id: it renders nothing; pick the form in haij before sending"})
			}
		}
	}
	return warnings
}

func placeholderURL(id, kind, locale, key, value string) Warning {
	what := "is empty"
	if value != "" {
		what = fmt.Sprintf("is %q", value)
	}
	return Warning{BlockID: id, BlockType: kind, Locale: locale, Code: codePlaceholderURL,
		Message: fmt.Sprintf("%s block %s %s: it links nowhere; set a real link in haij before sending", kind, key, what)}
}

// contentSlots reads a block's content as locale → slot. A content
// that is not keyed by locale (a row from before per-locale content)
// is one slot with no locale.
func contentSlots(raw any) map[string]map[string]any {
	content, ok := raw.(map[string]any)
	if !ok || len(content) == 0 {
		return nil
	}
	slots := map[string]map[string]any{}
	for key, v := range content {
		if slot, ok := v.(map[string]any); ok {
			slots[key] = slot
		}
	}
	if len(slots) == 0 {
		return map[string]map[string]any{"": content}
	}
	return slots
}

func anySlotHas(slots map[string]map[string]any, key string) bool {
	for _, slot := range slots {
		if strings.TrimSpace(stringOf(slot[key])) != "" {
			return true
		}
	}
	return false
}

func sortedSlotKeys(slots map[string]map[string]any) []string {
	keys := make([]string, 0, len(slots))
	for k := range slots {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// stringOf renders a JSON scalar as text: ids and form ids may come as
// numbers or strings.
func stringOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func idString(v any) string {
	if s := stringOf(v); s != "" {
		return s
	}
	return "?"
}

// warningSummary is the sentence a --json summary gains when there are
// warnings; empty when there are none.
func warningSummary(warnings []Warning) string {
	if len(warnings) == 0 {
		return ""
	}
	return fmt.Sprintf(" %d block warning%s: see data.warnings.", len(warnings), pluralS(len(warnings)))
}

// printWarnings writes one line per warning for a person, on stderr.
func printWarnings(w io.Writer, warnings []Warning) {
	for _, wn := range warnings {
		where := wn.BlockType
		if wn.Locale != "" {
			where += ", " + wn.Locale
		}
		fmt.Fprintf(w, "warning: block %s (%s): %s\n", wn.BlockID, where, wn.Message)
	}
}
