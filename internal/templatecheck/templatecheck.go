// Package templatecheck finds the blocks of an email template that would
// reach a recipient broken (#33): a link left as a placeholder, or a form
// block with no form. `haij templates` and the MCP template tools share it.
package templatecheck

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
)

// Warning is one block of a template that would reach a recipient
// broken: a link left as a placeholder, or a form block with no form.
// A create's own warning (why a requested Rating block will not be
// built, haij#2578) names no block: BlockID and BlockType are empty and
// left out. It is a hint, not a failure: the command's exit code does
// not change.
type Warning struct {
	BlockID   string `json:"block_id,omitempty"`
	BlockType string `json:"block_type,omitempty"`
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

// View is a template as the API sends it plus the warnings found in its
// blocks: the data of `templates get`, of a finished `templates create`,
// and of the MCP template tools. Warnings is always an array.
type View struct {
	*client.EmailTemplate
	Warnings []Warning `json:"warnings"`
}

// ViewOf checks t and wraps it with its warnings.
func ViewOf(t *client.EmailTemplate) View {
	return View{EmailTemplate: t, Warnings: Warnings(t)}
}

// CreateView is the data of `templates create` and haij_create_template:
// the template, the create's own warnings first (haij answers them with
// the 202 only, so a --wait carries them over from the create), then,
// once the draft has finished generating, the warnings found in its
// blocks. Warnings is always an array.
func CreateView(t *client.EmailTemplate, created []client.EmailTemplateCreateWarning) View {
	warnings := make([]Warning, 0, len(created))
	for _, w := range created {
		warnings = append(warnings, Warning{Code: w.Code, Message: w.Message})
	}
	if Finished(t) {
		warnings = append(warnings, Warnings(t)...)
	}
	return View{EmailTemplate: t, Warnings: warnings}
}

// Finished reports whether t's AI generation has completed or there was
// none, so its blocks are the ones a person will publish. A draft still
// pending or running has no blocks yet worth judging.
func Finished(t *client.EmailTemplate) bool {
	return t != nil && (t.Generation == nil || t.Generation.Status == "completed" || t.Generation.Status == "none" || t.Generation.Status == "")
}

// Warnings checks each block the way haij's HTML compiler will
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
func Warnings(t *client.EmailTemplate) []Warning {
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

// Summary is the sentence a --json summary gains when there are
// warnings; empty when there are none.
func Summary(warnings []Warning) string {
	kind := "block warning"
	for _, w := range warnings {
		if w.BlockID == "" {
			kind = "warning"
		}
	}
	switch len(warnings) {
	case 0:
		return ""
	case 1:
		return " 1 " + kind + ": see data.warnings."
	}
	return fmt.Sprintf(" %d %ss: see data.warnings.", len(warnings), kind)
}

// Print writes one line per warning for a person (on stderr).
func Print(w io.Writer, warnings []Warning) {
	for _, wn := range warnings {
		if wn.BlockID == "" {
			// haij's own text: kept to one terminal-safe line.
			fmt.Fprintf(w, "warning: %s\n", cmdutil.TerminalSafe(wn.Message))
			continue
		}
		where := wn.BlockType
		if wn.Locale != "" {
			where += ", " + wn.Locale
		}
		fmt.Fprintf(w, "warning: block %s (%s): %s\n", wn.BlockID, where, wn.Message)
	}
}
