// Package mcptools holds the MCP tool catalogue that `haij mcp serve`
// lists over tools/list and `haij mcp tools` prints.
//
// The Go catalogue now leads. Tool titles and safety annotations exist
// only here, and haij_create_form advertises exactly what POST
// /api/v1/forms accepts. The Rails `Haij::McpToolBuilder` (GET
// /mcp/tools.json) is due for deletion
// (docs/plans/2026-09-25_RAILS_OAUTH_FOR_MCP_PLAN.md); until then the
// two are not kept in parity. TOOL_NAMES keeps the curated order.
package mcptools

import (
	"encoding/json"
	"strings"

	"github.com/uppereight/haij-cli/internal/fieldtypes"
)

// Tool is a single MCP tool definition. InputSchema is rendered as
// json.RawMessage so we can write the JSON Schema fragments inline
// without re-marshalling.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	Annotations Annotations     `json:"annotations"`
}

// Annotations are the MCP tool annotations: a title plus explicit
// safety hints. Clients treat a tool without hints as a possibly
// destructive, open-world write, and connector directories require a
// title, so every tool sets all five.
type Annotations struct {
	Title           string `json:"title"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	OpenWorldHint   bool   `json:"openWorldHint"`
}

// Payload is the `data` block returned by `haij mcp tools --json`.
type Payload struct {
	Tools []Tool `json:"tools"`
}

// TOOL_NAMES is the curated surface: the 8 tools of spec 30 Phase 4
// with form fields (#34) after the form tools and the workflow list, get
// and create (#111) before the run, then email templates
// (haij#1070) with the draft-editing tools (haij#2582), contacts
// (haij#1071) with tagging (haij#2605), support cases (#100) and the workspace reads env,
// brand and email layout (#49). Its order
// is canonical, and the tools slice below, which tools/list and `haij
// mcp tools` print, follows it. An attested consent grant is
// deliberately not a tool: a person makes that statement, with
// `haij contacts consent grant --acknowledge`.
var TOOL_NAMES = []string{
	"haij_list_forms",
	"haij_get_form",
	"haij_create_form",
	"haij_update_form",
	"haij_publish_form",
	"haij_list_fields",
	"haij_add_field",
	"haij_update_field",
	"haij_remove_field",
	"haij_list_pages",
	"haij_add_page",
	"haij_update_page",
	"haij_remove_page",
	"haij_list_entries",
	"haij_get_entry",
	"haij_create_entry",
	"haij_list_workflows",
	"haij_get_workflow",
	"haij_create_workflow",
	"haij_run_workflow",
	"haij_search",
	"haij_list_templates",
	"haij_get_template",
	"haij_preview_template",
	"haij_create_template",
	"haij_update_template",
	"haij_add_template_block",
	"haij_update_template_block",
	"haij_remove_template_block",
	"haij_add_template_locale",
	"haij_list_contacts",
	"haij_count_contacts",
	"haij_get_contact",
	"haij_upsert_contact",
	"haij_update_contact",
	"haij_tag_contact",
	"haij_untag_contact",
	"haij_withdraw_consent",
	"haij_list_cases",
	"haij_get_case",
	"haij_create_case",
	"haij_update_case",
	"haij_assign_case",
	"haij_close_case",
	"haij_reopen_case",
	"haij_list_case_comments",
	"haij_comment_on_case",
	"haij_get_env",
	"haij_add_allowed_domain",
	"haij_remove_allowed_domain",
	"haij_enable_consent",
	"haij_add_ga4_tag",
	"haij_get_brand",
	"haij_get_email_layout",
	"haij_create_email_layout",
	"haij_update_email_layout",
	"haij_add_email_layout_block",
	"haij_update_email_layout_block",
	"haij_remove_email_layout_block",
}

// All returns the canonical catalogue. Order matches TOOL_NAMES.
func All() Payload {
	return Payload{Tools: tools}
}

var tools = []Tool{
	{
		Name:        "haij_list_forms",
		Title:       "List forms",
		Annotations: Annotations{Title: "List forms", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists forms scoped to the active tenant. Cursor pagination — pass cursor to fetch the next page. Each form carries embed_token, the value for <haij-form token>, and widget_url, its public link once published.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"cursor": {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":  {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_form",
		Title:       "Get form",
		Annotations: Annotations{Title: "Get form", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns a form and its fields by id. embed_token is the value for <haij-form token> (drafts have one too); widget_url is the published form's public link (null otherwise). locales lists the form's languages and translations every language's own texts, the form's ({locale: {title, description, submit_button_label, …}}) and each field's ({locale: {label, placeholder, hint, …}}), nothing filled in: check a translation here rather than on the form's page. title, description and each field's label, placeholder and hint are read in English when the form has English, else in its own language: write_locale, where a text write without a locale lands. sections lists the form's sections (pages) in order, as haij_list_pages does; change them with haij_add_page, haij_update_page and haij_remove_page. Tenant-scoped — RLS hides forms from other companies.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id"],
			"properties": {
				"form_id": {"type": "string", "description": "Form uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_create_form",
		Title:       "Create form",
		Annotations: Annotations{Title: "Create form", OpenWorldHint: true},
		Description: "Creates a draft form with a title, description, display mode and, optionally, \"Save and continue later\" (save_progress_on_device). It starts with no fields; POST /api/v1/forms does not take them.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["title"],
			"properties": {
				"title":        {"type": "string", "maxLength": 200},
				"description":  {"type": "string"},
				"display_mode": {"type": "string", "enum": ["all_on_page", "one_per_page", "hybrid"], "description": "How respondents page through the form; the server default applies when omitted."},
				"save_progress_on_device": {"type": "boolean", "description": "Show \"Save and continue later\", which keeps a respondent's answers in their own browser on that device for 30 days. Off when omitted."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_form",
		Title:       "Update form",
		Annotations: Annotations{Title: "Update form", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes a form's texts (title, description, submit_button_label, success_title, success_message, back_button_label, next_button_label, respondent_confirmation_message, save_progress_button_label) in locale, one of the form's languages (the others keep theirs; \"\" removes that language's own text; title is never blank), its display mode or \"Save and continue later\" (save_progress_on_device), in any status; only the arguments given change. Status changes go through haij_publish_form (and, for archive, restore and unpublish, haij forms in the CLI). Fields change through haij_add_field, haij_update_field and haij_remove_field. The answer carries warnings: a call that sends display_mode hybrid, also on a form that is hybrid already, can answer [{code: fields_not_on_a_page, message, count, field_ids}] when the form has sections and fields on none, which visitors never see; [] otherwise. Put each top-level field on a section with haij_update_field form_page_id. field_ids can also hold fields inside a columns or repeater field: those take no form_page_id of their own (422), so move their container (parent_field_id in haij_list_fields) instead.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id"],
			"properties": {
				"form_id":      {"type": "string", "description": "Form uuid (v7)."},
				"title":        {"type": "string", "minLength": 1, "maxLength": 200},
				"description":  {"type": "string", "description": "An empty string clears it."},
				"display_mode": {"type": "string", "enum": ["all_on_page", "one_per_page", "hybrid"], "description": "How respondents page through the form."},
				"save_progress_on_device": {"type": "boolean", "description": "Show \"Save and continue later\", which keeps a respondent's answers in their own browser on that device for 30 days. Omitted, the stored value stays."},
				"locale":                  {"type": "string", "minLength": 1, "description": "The language the texts are written in: one of the form's locales (haij_get_form). Omitted: the form's write_locale, the language the title is read in (English when the form has English)."},
				"submit_button_label":     {"type": "string"},
				"success_title":           {"type": "string"},
				"success_message":         {"type": "string"},
				"back_button_label":       {"type": "string"},
				"next_button_label":       {"type": "string"},
				"respondent_confirmation_message": {"type": "string"},
				"save_progress_button_label":      {"type": "string"}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_publish_form",
		Title:       "Publish form",
		Annotations: Annotations{Title: "Publish form", IdempotentHint: true, OpenWorldHint: true},
		Description: "Flips a draft form to published and returns it with widget_url, its public link, and embed_token. Equivalent to POST /api/v1/forms/:id/publication.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id"],
			"properties": {
				"form_id": {"type": "string", "description": "Form uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_fields",
		Title:       "List form fields",
		Annotations: Annotations{Title: "List form fields", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists a form's fields by position: id, type, label, placeholder, hint, consent_statement (a consent field only: the sentence beside its box as the form's page shows it, haij's own for its config.consent_kind where none was written; written with haij_update_field; one somebody wrote stays when the kind changes), required, position, parent_field_id, column_index, config and translations, every language's own texts ({locale: {label, placeholder, hint, prompt, alt_text, privacy_policy_label, body_html, add_row_label, consent_statement}}, nothing filled in). form_page_id is the section it is on (null for none; a field in a container answers its container's). parent_field_id names the columns or repeater field a field sits in (null at the top level) and position counts among its siblings there; column_index is its column in a columns field (always 0 in a repeater, null at the top level). A choice's labels per language are in config.option_labels.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id"],
			"properties": {
				"form_id": {"type": "string", "description": "Form uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_add_field",
		Title:       "Add form field",
		Annotations: Annotations{Title: "Add form field", OpenWorldHint: true},
		Description: "Adds a field to a form; without position it goes last. heading, paragraph, image, divider, spacer, columns and button are layout and collect no data. Choice fields (multiple_choice, dropdown, checkbox, radio) take config.options, a list of strings. A calculated field computes its value from config.formula over other answers: {{token}} names another field by its English label as a slug (\"Unit price\" is {{unit_price}}), with + - * / ( ), comparisons, AND, OR and SUM, MIN, MAX, ABS, ROUND(x, n), IF(cond, a, b); optional config.decimals (0-6, default 2), prefix, suffix, and visible (\"0\" hides it). A formula that does not parse or names no single numeric field is refused on config. A repeater lets the respondent repeat the fields inside it, a row at a time: add it, then add its fields with parent_field_id set to its id (short_text, long_text, number, email, phone, date, dropdown, radio or checkbox); config.min_rows (0-50, default 1), max_rows (1-50, default 10), fields_per_line (1-3, default 2); add_row_label is its Add button text. Its answer is a list of rows, each keyed by its fields' ids. A repeater is never required, and no show/hide rule reads it or a field inside it. A consent field's sentence beside its box is consent_statement, not a config key; left out, the field shows haij's own for its config.consent_kind. parent_field_id also puts a field in a columns field, in column column_index (from 0). form_page_id puts a top-level field on one of the form's sections (haij_list_pages); a field in a container is on its container's section. The answer carries warnings: field_not_on_a_page when the form is hybrid, has sections and the field is on none, so visitors never see it. Not deduplicated: pass idempotency_key to make a retry safe. Fields can be added to published forms too.",
		InputSchema: withFieldTypes(`{
			"type": "object",
			"required": ["form_id", "type"],
			"properties": {
				"form_id":         {"type": "string", "description": "Form uuid (v7)."},
				"type":            {"type": "string", "enum": ["__FIELD_TYPES__"]},
				"label":           {"type": "string"},
				"required":        {"type": "boolean", "description": "Defaults to false. For a consent field config.consent_kind decides, whatever is sent: data_processing (the default) is always required, email_marketing never."},
				"position":        {"type": "integer", "minimum": 1, "description": "1-based; omit to append."},
				"placeholder":     {"type": "string"},
				"hint":            {"type": "string"},
				"locale":               {"type": "string", "minLength": 1, "description": "The language the texts are written in: one of the form's locales (haij_get_form). Omitted: the language the form's title is read in."},
				"prompt":               {"type": "string", "description": "A dropdown's first line, shown until a choice is made."},
				"alt_text":             {"type": "string", "description": "An image field's text for screen readers."},
				"privacy_policy_label": {"type": "string", "description": "A consent field's privacy-policy link text."},
				"body_html":            {"type": "string", "description": "A paragraph field's content, as HTML."},
				"add_row_label":        {"type": "string", "description": "A repeater's Add button text."},
				"consent_statement":    {"type": "string", "description": "The sentence beside a consent field's box, written in locale. One somebody wrote stays when config.consent_kind changes: send the new one with the new kind."},
				"parent_field_id":      {"type": "string", "minLength": 1, "description": "The columns or repeater field to put this field in (haij_list_fields gives ids). Omitted: the top level."},
				"column_index":         {"type": "integer", "minimum": 0, "description": "A columns field's column, from 0; omitted, the first. Always 0 inside a repeater."},
				"form_page_id":         {"type": "string", "minLength": 1, "description": "The section (haij_list_pages) to put this top-level field on. On a hybrid form that has sections, a field on none is saved but never shown, and warnings says so (field_not_on_a_page)."},
				"config":          {"type": "object", "description": "Per-type settings, e.g. {\"options\": [\"S\", \"M\"]}, {\"min\": 0, \"max\": 10}, {\"max_stars\": 5}, {\"consent_kind\": \"email_marketing\"}."},
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key returns the first field."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_field",
		Title:       "Update form field",
		Annotations: Annotations{Title: "Update form field", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes a form field; only the arguments given change. form_page_id moves it to another section, null off its section; the answer's warnings says when visitors will not see it (field_not_on_a_page). parent_field_id moves it into a columns or repeater field, null out to the top level; without position it goes last there. A field with show/hide rules cannot move into a repeater, and a field a show/hide rule reads cannot become one. Its texts (label, placeholder, hint, prompt, alt_text, privacy_policy_label, body_html, add_row_label, consent_statement) are written in locale, one of the form's languages, and the other languages keep theirs; \"\" removes that language's own text. A consent_statement somebody wrote stays, in every language, when config.consent_kind changes: send the new one with the new kind. config is MERGED into the field's current config: the keys you send replace those keys, a key set to null is removed, every other key is kept. The exception is consent_statement: null is refused in config; to clear one language's sentence send the argument consent_statement as \"\" with locale. A choice's labels per language are config.option_labels.",
		InputSchema: withFieldTypes(`{
			"type": "object",
			"required": ["form_id", "field_id"],
			"properties": {
				"form_id":     {"type": "string", "description": "Form uuid (v7)."},
				"field_id":    {"type": "string", "description": "Field uuid (v7)."},
				"type":        {"type": "string", "enum": ["__FIELD_TYPES__"]},
				"label":       {"type": "string"},
				"required":    {"type": "boolean", "description": "For a consent field config.consent_kind decides, whatever is sent: data_processing (the default) is always required, email_marketing never."},
				"position":    {"type": "integer", "minimum": 1},
				"placeholder": {"type": "string"},
				"hint":        {"type": "string"},
				"locale":               {"type": "string", "minLength": 1, "description": "The language the texts are written in: one of the form's locales (haij_get_form). Omitted: the language the form's title is read in."},
				"prompt":               {"type": "string", "description": "A dropdown's first line, shown until a choice is made."},
				"alt_text":             {"type": "string", "description": "An image field's text for screen readers."},
				"privacy_policy_label": {"type": "string", "description": "A consent field's privacy-policy link text."},
				"body_html":            {"type": "string", "description": "A paragraph field's content, as HTML."},
				"add_row_label":        {"type": "string", "description": "A repeater's Add button text."},
				"consent_statement":    {"type": "string", "description": "The sentence beside a consent field's box, written in locale. One somebody wrote stays when config.consent_kind changes: send the new one with the new kind."},
				"parent_field_id":      {"type": ["string", "null"], "minLength": 1, "description": "The columns or repeater field to move this field into; null moves it to the top level."},
				"column_index":         {"type": "integer", "minimum": 0, "description": "A columns field's column, from 0."},
				"form_page_id":         {"type": ["string", "null"], "minLength": 1, "description": "The section to move this top-level field to; null takes it off its section."},
				"config":      {"type": "object", "description": "Keys to set; null removes a key. Without consent_kind a consent field keeps its kind; consent_kind null or \"data_processing\" makes it data_processing, and so required. consent_statement is not removed here (null is refused): send the argument consent_statement as \"\" with locale."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_remove_field",
		Title:       "Remove form field",
		Annotations: Annotations{Title: "Remove form field", DestructiveHint: true, OpenWorldHint: true},
		Description: "Deletes a form field for good, with its child fields and the conditions that use it. Entries keep the answers they stored. Not idempotent: a second call answers not_found.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id", "field_id"],
			"properties": {
				"form_id":  {"type": "string", "description": "Form uuid (v7)."},
				"field_id": {"type": "string", "description": "Field uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_pages",
		Title:       "List form sections",
		Annotations: Annotations{Title: "List form sections", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists a form's sections (pages) in order: id, position (from 0), title (in the language the form's title is read in; null when it shows none), translations (every language's own title), show_heading, and its own next_button_label and back_button_label (null: the form's). A form whose display_mode is hybrid (the Sections layout) shows them one at a time, each with its own fields; haij_get_form's sections is the same list.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id"],
			"properties": {
				"form_id": {"type": "string", "description": "Form uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_add_page",
		Title:       "Add form section",
		Annotations: Annotations{Title: "Add form section", OpenWorldHint: true},
		Description: "Adds a section (page) to a form; give at least one of title, position, show_heading, next_button_label, back_button_label. Without position it goes last, and so does a position of 0 or less: put one first with haij_update_page. The first section added to a hybrid form takes in every field on no section; a later one starts empty. It never changes display_mode: set hybrid with haij_update_form to show sections one at a time. Then put fields on it with haij_add_field or haij_update_field form_page_id. Not deduplicated: pass idempotency_key to make a retry safe.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id"],
			"properties": {
				"form_id":           {"type": "string", "description": "Form uuid (v7)."},
				"title":             {"type": "string", "description": "The section's heading, written in locale; \"\" for none."},
				"locale":            {"type": "string", "minLength": 1, "description": "The language title is written in: one of the form's locales (haij_get_form). Omitted: the language the form's title is read in."},
				"position":          {"type": "integer", "description": "The index among the form's sections, from 0; omitted, 0 or less appends."},
				"show_heading":      {"type": "boolean", "description": "Whether the section shows its numbered heading; default true."},
				"next_button_label": {"type": "string", "description": "The section's own Next button text, one for every language; \"\" uses the form's."},
				"back_button_label": {"type": "string", "description": "The section's own Back button text, one for every language; \"\" uses the form's."},
				"idempotency_key":   {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key returns the first section."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_page",
		Title:       "Update form section",
		Annotations: Annotations{Title: "Update form section", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes a form section; only the arguments given change. title is written in locale and the other languages keep theirs (\"\" removes that language's title); position moves it to that index from 0; \"\" for a button label uses the form's.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id", "page_id"],
			"properties": {
				"form_id":           {"type": "string", "description": "Form uuid (v7)."},
				"page_id":           {"type": "string", "description": "Section uuid (haij_list_pages)."},
				"title":             {"type": "string"},
				"locale":            {"type": "string", "minLength": 1, "description": "The language title is written in: one of the form's locales. Omitted: the language the form's title is read in."},
				"position":          {"type": "integer", "minimum": 0},
				"show_heading":      {"type": "boolean"},
				"next_button_label": {"type": "string"},
				"back_button_label": {"type": "string"}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_remove_page",
		Title:       "Remove form section",
		Annotations: Annotations{Title: "Remove form section", DestructiveHint: true, OpenWorldHint: true},
		Description: "Deletes a form section that has no fields, with the show/hide rules that skip to it. A section with fields answers invalid_state and nothing changes: move each field to another section (haij_update_field form_page_id) or remove it first. Not idempotent: a second call answers not_found.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id", "page_id"],
			"properties": {
				"form_id": {"type": "string", "description": "Form uuid (v7)."},
				"page_id": {"type": "string", "description": "Section uuid (haij_list_pages)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_entries",
		Title:       "List entries",
		Annotations: Annotations{Title: "List entries", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists entries oldest first: one form's with `form_id`, else every form's. Cursor pagination — pass `next_cursor` as `cursor` for the next page. `since` starts at entries created at or after that time.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"form_id": {"type": "string", "description": "Form uuid (v7). Omit to list every form's entries."},
				"cursor":  {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":   {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."},
				"since":   {"type": "string", "description": "Only entries created at or after this time: an RFC 3339 timestamp (2026-05-01T09:30:00Z) or a date (2026-05-01, midnight UTC)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_entry",
		Title:       "Get entry",
		Annotations: Annotations{Title: "Get entry", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns one entry: its answers (response_data keyed by field id, response_labels with choice labels) and its tracking block (UTM source and medium, referrer). Takes the form_id and entry_id of a haij_search entry hit or a haij_list_entries row.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id", "entry_id"],
			"properties": {
				"form_id":  {"type": "string", "description": "Form uuid (v7) the entry belongs to."},
				"entry_id": {"type": "string", "description": "Entry uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_create_entry",
		Title:       "Submit entry",
		Annotations: Annotations{Title: "Submit entry", DestructiveHint: true, OpenWorldHint: true},
		Description: "Submits an entry to a published form. `data` maps field_id → value (haij_get_form lists the fields). haij checks the answers against the fields first, as the public form does: every required field the form's conditions show needs an answer, every key must be an answerable field of the form, and each value must be one its control would offer (an option of a dropdown, radio, checkbox or multiple_choice; a list only for checkbox, multiple_choice and consent; rating 1 to max_stars; date as YYYY-MM-DD; number, email and phone well formed; no file_upload; calculated is ignored). A refusal is validation_failed (422) with details mapping each field id, unknown key or response_data to its messages, e.g. {\"<field_id>\": [\"is required\"]}; nothing is stored, so correct data and call again. Pass external_id to make a retry safe: the same form_id, external_id and data within 24 hours returns the first entry instead of creating another. haij does not store external_id, and without it every call creates an entry.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["form_id", "data"],
			"properties": {
				"form_id":     {"type": "string", "description": "Form uuid (v7)."},
				"data":        {"type": "object", "description": "Map of field_id → submitted value."},
				"external_id": {"type": "string", "maxLength": 255, "description": "Optional retry key: folded into the request's Idempotency-Key with form_id and data. Not stored by haij."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_workflows",
		Title:       "List workflows",
		Annotations: Annotations{Title: "List workflows", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists the active tenant's workflows: id, name, status (draft or published), trigger_type, form_id and edit_url. edit_url is the workflow's page in haij, for a person: its steps are added and it is published there, since the API does neither. Cursor pagination — pass next_cursor as cursor for the next page.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"cursor": {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":  {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_workflow",
		Title:       "Get workflow",
		Annotations: Annotations{Title: "Get workflow", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns one workflow: id, name, status (draft or published), trigger_type, form_id and edit_url. Its steps are not in the answer. edit_url is its page in haij, for a person: the steps are added and the workflow is published there, since the API does neither.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["workflow_id"],
			"properties": {
				"workflow_id": {"type": "string", "description": "Workflow uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_create_workflow",
		Title:       "Create workflow",
		Annotations: Annotations{Title: "Create workflow", OpenWorldHint: true},
		Description: "Creates a workflow as a draft with no steps, so it does nothing yet. Hand edit_url in the answer to a person: it is the workflow's page in haij, where its steps are added and where it is published, since the API does neither. The call sends an Idempotency-Key derived from its arguments, or idempotency_key when given: the same call within 24 hours returns the first workflow, marked as a replay, and creates no other.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["name", "trigger_type"],
			"properties": {
				"name":            {"type": "string", "minLength": 1},
				"trigger_type":    {"type": "string", "minLength": 1, "description": "What starts the workflow, e.g. form_submission, schedule or page_event; fixed at creation."},
				"form_id":         {"type": "string", "description": "Form uuid (v7) the workflow belongs to, for a form trigger."},
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Sent as the Idempotency-Key instead of the derived one."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_run_workflow",
		Title:       "Run workflow",
		Annotations: Annotations{Title: "Run workflow", DestructiveHint: true, OpenWorldHint: true},
		Description: "Executes a published workflow with an optional payload. Use idempotency_key to safely retry. A draft answers 422: a person publishes workflows in the haij app, not over the API.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["workflow_id"],
			"properties": {
				"workflow_id":     {"type": "string", "description": "Workflow uuid (v7)."},
				"payload":         {"type": "object", "description": "Workflow input — shape depends on the workflow's trigger_type."},
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional Idempotency-Key for safe retries."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_search",
		Title:       "Search forms, entries and workflows",
		Annotations: Annotations{Title: "Search forms, entries and workflows", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Searches the active tenant's forms (title, description), workflows (name) and entries (answers), newest first across the three types. Entries are searched within `form_ids`, else within the last 90 days. An entry hit is ids only (`id`, `form_id`, `submitted_at`): read its answers with haij_get_entry. Cursor pagination — pass `next_cursor` as `cursor` for the next page.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["query"],
			"properties": {
				"query": {"type": "string", "minLength": 1, "description": "Search text. The server cuts it at 500 characters."},
				"types": {
					"type": "array",
					"description": "Only these hit types. All three when omitted.",
					"items": {"type": "string", "enum": ["form", "entry", "workflow"]},
					"uniqueItems": true
				},
				"form_ids": {
					"type": "array",
					"description": "Search entries only within these forms (form uuids), with no date bound. Forms and workflows are not filtered by it.",
					"items": {"type": "string"},
					"maxItems": 100,
					"uniqueItems": true
				},
				"cursor": {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":  {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_templates",
		Title:       "List email templates",
		Annotations: Annotations{Title: "List email templates", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists the tenant's email templates, starters included. name and subject are per-locale maps. Only a template with sendable_by_api true can be used by a send. use_company_layout is the effective value and design the template's own style config (a blank value follows the workspace brand); the company layout wraps the template, and its design is the one sent, only once the workspace has a layout.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"status":   {"type": "string", "enum": ["draft", "published", "archived"]},
				"category": {"type": "string", "enum": ["marketing", "transactional", "notification"]},
				"cursor":   {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":    {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_template",
		Title:       "Get email template",
		Annotations: Annotations{Title: "Get email template", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns an email template with its blocks, sendable_by_api, use_company_layout, design and generation.status (none, pending, running, completed or failed), plus warnings: one {block_id, block_type, locale?, code, message} per block that would reach a recipient broken (code placeholder_url, rating_without_form or form_cta_without_form). Fix them in haij before the template is published.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["template_id"],
			"properties": {
				"template_id": {"type": "string", "description": "Email template uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_preview_template",
		Title:       "Preview email template",
		Annotations: Annotations{Title: "Preview email template", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Renders one locale of an email template as {locale, html, text}, merge tags left as written. With contact_id the contact.* and company.* tags render for that contact as a campaign send renders them (escaped; other tags render their fallback or nothing), which needs the contacts scope; a locale the template has no copy for then renders in the template's own language, and locale in the answer names it. Writes nothing.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["template_id"],
			"properties": {
				"template_id": {"type": "string", "description": "Email template uuid (v7)."},
				"locale":      {"type": "string", "description": "Locale to render; defaults to the template's own."},
				"contact_id":  {"type": "string", "description": "Contact uuid (v7) to render the contact.* and company.* tags for. Needs the contacts scope."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_create_template",
		Title:       "Create email template from a brief",
		Annotations: Annotations{Title: "Create email template from a brief", IdempotentHint: true, OpenWorldHint: true},
		Description: "Creates a draft email template from a brief and queues its AI generation, which uses the company's AI credits (at most 5 per minute). form_id links one of the company's forms; rating: true asks for a Rating block linked to it. Answers with the draft at generation.status pending and warnings: {code, message} when the Rating block will not be built (rating_without_form, rating_not_on_plan or form_without_rating_field; the draft is made without it). Poll haij_get_template until completed, then read its block warnings. A repeat with the same arguments returns the same draft. It never publishes or sends: a person publishes the template in haij.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["name", "brief"],
			"properties": {
				"name":     {"type": "string", "description": "Template name, in the authoring locale."},
				"brief":    {"type": "string", "description": "What the email should say."},
				"category": {"type": "string", "enum": ["marketing", "transactional", "notification"]},
				"locale":   {"type": "string", "description": "Authoring locale; defaults to the company's."},
				"form_id":  {"type": "string", "format": "uuid", "description": "One of the company's forms (haij_list_forms); links the template to it. An id that is not one is validation_failed."},
				"rating":   {"type": "boolean", "description": "Ask for a Rating block linked to form_id, built from the form's Rating field. When haij cannot build it, the draft is made without it and warnings says why."},
				"use_company_layout": {"type": "boolean", "description": "Whether the company layout's header, footer and design wrap the template. Leave it out for haij's default: true when the workspace has a layout (haij_get_env's email_layout_exists), otherwise unset. false keeps the layout off. A draft's layout can be changed later with haij templates update."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_template",
		Title:       "Update draft email template",
		Annotations: Annotations{Title: "Update draft email template", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes a draft email template; only the arguments given change. name and subject are written in locale (default: the template's main language; it must be one of its locales, so add a language first with haij_add_template_locale). design is MERGED into the template's design: a key sent replaces the stored one, null removes it (it then follows the workspace brand), and a design read with haij_get_template can be sent back whole. form_id links one of the company's forms; null or \"\" unlinks it. Only a draft is edited: a published, archived or starter template answers invalid_state, and one the AI is still writing answers generation_in_progress (retry after Retry-After seconds). Every refusal is validation_failed with details per field, and changes nothing.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["template_id"],
			"properties": {
				"template_id":        {"type": "string", "description": "Email template uuid."},
				"locale":             {"type": "string", "description": "The language name and subject are written in; default the template's main language."},
				"name":               {"type": "string", "minLength": 1, "maxLength": 100},
				"subject":            {"type": "string", "maxLength": 255},
				"design":             {"type": "object", "description": "Merged into the template's design; null removes a key. Colours are hex (#rgb or #rrggbb)."},
				"use_company_layout": {"type": "boolean", "description": "Whether the company layout's header, footer and design wrap the template when it is sent."},
				"form_id":            {"type": ["string", "null"], "description": "One of the company's forms (haij_list_forms); null or \"\" unlinks the form."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_add_template_block",
		Title:       "Add block to draft email template",
		Annotations: Annotations{Title: "Add block to draft email template", OpenWorldHint: true},
		Description: "Adds a block to a draft email template: at the top level of zone, or with parent_block_id inside one of its Columns blocks (column_index: the column, from 0, below its column_count) or Dynamic content blocks (column_index: the variant's place in variants, Otherwise last); default column 0, and it takes that block's zone, so zone may be left out. Only heading, text, image, button, divider, spacer and merge_field blocks go inside one. Last among its siblings, or at position (0 is first; past the end, last). content values are text (a number or true/false is stored as text; an object or a list is refused, except a Social links block's links). A Text block's copy is body_html, never content.html. A Columns block's column_count is 1, 2 or 3. A Button url, an Image src or link_url and each Social links url is an http(s), mailto: or tel: link, # or one merge tag; a Rating or Form CTA block's form_id is one of the company's forms. Rating and Dynamic content need a plan that includes them (forbidden). An uploaded image is added in haij. Two identical calls make two blocks unless they share idempotency_key. Only a draft is edited: a published, archived or starter template answers invalid_state, and one the AI is still writing answers generation_in_progress (retry after Retry-After seconds). Every refusal is validation_failed with details per field, and changes nothing.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["template_id", "block_type"],
			"properties": {
				"template_id":     {"type": "string", "description": "Email template uuid."},
				"zone":            {"type": "string", "enum": ["header", "body", "footer"], "description": "Required unless parent_block_id is given."},
				"parent_block_id": {"type": "string", "minLength": 1, "description": "A Columns or Dynamic content block of this template to put the block inside (haij_get_template's blocks)."},
				"column_index":    {"type": "integer", "minimum": 0, "description": "With parent_block_id: the column (from 0) or the Dynamic content variant's place (Otherwise last). Default 0."},
				"block_type":      {"type": "string", "description": "text, heading, button, image, divider, spacer, columns, merge_field, social_links, form_cta, rating or dynamic_content."},
				"position":        {"type": "integer", "minimum": 0, "description": "Place among the zone's blocks, from 0; omit to add it last."},
				"locale":          {"type": "string", "description": "The language content and body_html are written in; default the template's main language."},
				"content":         {"type": "object", "description": "The block's settings and copy, keyed as haij_get_template shows a block's content."},
				"body_html":       {"type": "string", "description": "A Text block's copy, sanitised as the email is. Text blocks only."},
				"style":           {"type": "object", "description": "The block's own style (a Button's colours, radius, padding)."},
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key returns the first block."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_template_block",
		Title:       "Update or move block of draft email template",
		Annotations: Annotations{Title: "Update or move block of draft email template", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes a block of a draft email template; only the arguments given change. content and style are MERGED into the block's copy in locale (null removes a key; a language with no copy of its own starts from its main language's, so translating one key keeps the block's link). body_html replaces a Text block's copy. position moves the block among its siblings (0 is first; past the end, last). parent_block_id and column_index move it into a Columns block's column or a Dynamic content block's variant, to another one, or out to its zone's top level (parent_block_id null); without position it goes last there. A block put inside another takes that block's zone; otherwise its zone and type never change: remove it and add another. The content rules of haij_add_template_block apply. Only a draft is edited: a published, archived or starter template answers invalid_state, and one the AI is still writing answers generation_in_progress (retry after Retry-After seconds). Every refusal is validation_failed with details per field, and changes nothing.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["template_id", "block_id"],
			"properties": {
				"template_id": {"type": "string", "description": "Email template uuid."},
				"block_id":    {"type": "string", "description": "Block uuid, from haij_get_template's blocks."},
				"position":    {"type": "integer", "minimum": 0},
				"parent_block_id": {"type": ["string", "null"], "minLength": 1, "description": "Move it inside this Columns or Dynamic content block; null moves it out to its zone's top level."},
				"column_index":    {"type": "integer", "minimum": 0, "description": "The column or variant place inside parent_block_id. Default: its own while it stays in the same block, else 0."},
				"locale":      {"type": "string"},
				"content":     {"type": "object", "description": "Merged into the block's copy in locale; null removes a key."},
				"body_html":   {"type": "string", "description": "A Text block's copy in locale."},
				"style":       {"type": "object", "description": "Merged into the block's style; null removes a key."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_remove_template_block",
		Title:       "Remove block from draft email template",
		Annotations: Annotations{Title: "Remove block from draft email template", DestructiveHint: true, OpenWorldHint: true},
		Description: "Deletes a block of a draft email template, with the blocks inside it when it is a Columns or Dynamic content block. A second call answers not_found. Only a draft is edited: a published, archived or starter template answers invalid_state, and one the AI is still writing answers generation_in_progress (retry after Retry-After seconds). Every refusal is validation_failed with details per field, and changes nothing.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["template_id", "block_id"],
			"properties": {
				"template_id": {"type": "string", "description": "Email template uuid."},
				"block_id":    {"type": "string", "description": "Block uuid."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_add_template_locale",
		Title:       "Add language to draft email template",
		Annotations: Annotations{Title: "Add language to draft email template", IdempotentHint: true, OpenWorldHint: true},
		Description: "Adds a language to a draft email template by copying its main language (name, subject and every block's copy) into it; then haij_update_template and haij_update_template_block with that locale translate it. structuredContent.added is false when the template had it already (nothing changed). A language haij does not write email in is validation_failed, and the details name the ones it does. Removing a language is done in haij. Only a draft is edited: a published, archived or starter template answers invalid_state, and one the AI is still writing answers generation_in_progress (retry after Retry-After seconds). Every refusal is validation_failed with details per field, and changes nothing.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["template_id", "locale"],
			"properties": {
				"template_id": {"type": "string", "description": "Email template uuid."},
				"locale":      {"type": "string", "description": "A content locale code, e.g. en, sv, de."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_contacts",
		Title:       "List contacts",
		Annotations: Annotations{Title: "List contacts", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists contacts (needs the API key's contacts scope). email and external_id match one identifier exactly, tag a tag's name in any letter case, consent the email_marketing state; filters combine with AND. consent.email_marketing is granted, withdrawn, denied or unknown. With consent a page reads at most 2,000 contacts, so it can hold fewer than limit (none, even) while has_more is true: call again with next_cursor and the same filters until has_more is false.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"email":       {"type": "string", "description": "Exact email match (case-insensitive)."},
				"external_id": {"type": "string", "description": "Exact external id match."},
				"tag":         {"type": "string", "description": "A tag's name, in any letter case. An unknown name matches no contact."},
				"consent":     {"type": "string", "enum": ["granted", "withdrawn", "denied"], "description": "The contact's email_marketing consent state."},
				"cursor":      {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":       {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_count_contacts",
		Title:       "Count contacts",
		Annotations: Annotations{Title: "Count contacts", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Counts the contacts the haij_list_contacts filters match, combined with AND; every contact without a filter (needs the contacts scope). With consent the count is exact but slower on a large company. Answers {count}.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"email":       {"type": "string", "description": "Exact email match (case-insensitive)."},
				"external_id": {"type": "string", "description": "Exact external id match."},
				"tag":         {"type": "string", "description": "A tag's name, in any letter case. An unknown name matches no contact."},
				"consent":     {"type": "string", "enum": ["granted", "withdrawn", "denied"], "description": "The contact's email_marketing consent state."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_contact",
		Title:       "Get contact",
		Annotations: Annotations{Title: "Get contact", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns a contact with its identifiers and email_marketing consent state (needs the contacts scope).",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["contact_id"],
			"properties": {
				"contact_id": {"type": "string", "description": "Contact uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_upsert_contact",
		Title:       "Find or create contact",
		Annotations: Annotations{Title: "Find or create contact", IdempotentHint: true, OpenWorldHint: true},
		Description: "Finds a contact by email, external_id or phone, or creates one (needs the contacts scope). structuredContent.created says which. A found contact keeps its name, locale and traits; use haij_update_contact to change them. A suppressed email creates nothing (contact_suppressed); identifiers of two different contacts answer identifier_conflict. Creating a contact grants no consent.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"email":            {"type": "string"},
				"external_id":      {"type": "string", "maxLength": 255},
				"phone":            {"type": "string", "maxLength": 64},
				"display_name":     {"type": "string", "maxLength": 255},
				"preferred_locale": {"type": "string"},
				"traits":           {"type": "object", "description": "Free-form attributes, set when the contact is created; change them later with haij_update_contact."}
			},
			"anyOf": [{"required": ["email"]}, {"required": ["external_id"]}, {"required": ["phone"]}],
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_contact",
		Title:       "Update contact",
		Annotations: Annotations{Title: "Update contact", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes a contact's display_name, phone or preferred_locale, or merges traits into its traits (needs the contacts scope). Only the fields given change; an empty string clears one. traits merges: a key sent is set, a key sent as null is removed, a nested object is replaced whole, every other key stays. traits cannot hold display_name or preferred_locale (send them as fields of their own) and are at most 1 MiB as JSON once merged.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["contact_id"],
			"properties": {
				"contact_id":       {"type": "string", "description": "Contact uuid (v7)."},
				"display_name":     {"type": "string", "maxLength": 255},
				"phone":            {"type": "string", "maxLength": 64},
				"preferred_locale": {"type": "string"},
				"traits":           {"type": "object", "description": "Merged into the contact's traits; a key whose value is null is removed."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_tag_contact",
		Title:       "Tag contact",
		Annotations: Annotations{Title: "Tag contact", IdempotentHint: true, OpenWorldHint: true},
		Description: "Puts a tag on a contact by name (needs the contacts and write scopes). Any letter case reuses the company's tag of that name; a new name creates the tag (1 to 50 characters once trimmed, else validation_failed). structuredContent.tagged is false when the contact already carried it (nothing changed); structuredContent.contact carries its tags. Starts no workflow and touches no consent.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["contact_id", "name"],
			"properties": {
				"contact_id": {"type": "string", "description": "Contact uuid (v7)."},
				"name":       {"type": "string", "minLength": 1, "maxLength": 50, "description": "The tag's name, in any letter case."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_untag_contact",
		Title:       "Remove tag from contact",
		Annotations: Annotations{Title: "Remove tag from contact", IdempotentHint: true, OpenWorldHint: true},
		Description: "Takes a tag off a contact by name, in any letter case (needs the contacts and write scopes). Succeeds whether or not the contact carried it; the tag itself and other contacts' tags stay (rename or delete tags in haij).",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["contact_id", "name"],
			"properties": {
				"contact_id": {"type": "string", "description": "Contact uuid (v7)."},
				"name":       {"type": "string", "minLength": 1, "description": "The tag's name, in any letter case."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_withdraw_consent",
		Title:       "Withdraw email marketing consent",
		Annotations: Annotations{Title: "Withdraw email marketing consent", DestructiveHint: true, IdempotentHint: true, OpenWorldHint: true},
		Description: "Withdraws a contact's email_marketing consent, e.g. to honour an unsubscribe (needs the contacts scope). Idempotent. A withdrawn contact cannot be re-granted over the API; the person opts in again themselves.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["contact_id"],
			"properties": {
				"contact_id": {"type": "string", "description": "Contact uuid (v7)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_cases",
		Title:       "List cases",
		Annotations: Annotations{Title: "List cases", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists the company's support cases, oldest first; filters combine with AND. Each case carries id, number, subject, status (new, in_progress, done, not_now), priority (p1, p2, p3), waiting_on (team or customer) and waiting_since, source {kind, id, path}, contact_id, requester_email, requester_name, locale, assignee {membership_id, email} or null, first_response_at, resolved_at, created_at and updated_at. contact_id needs the API key's contacts scope: filtering by it without the scope answers 403, and such a key reads contact_id as null. Cursor pagination: call again with next_cursor while has_more is true.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"status":                 {"type": "string", "enum": ["new", "in_progress", "done", "not_now"]},
				"waiting_on":             {"type": "string", "enum": ["team", "customer"]},
				"assigned_membership_id": {"type": "string", "description": "The membership id of the member who holds the case."},
				"contact_id":             {"type": "string", "description": "Contact uuid (v7); needs the contacts scope."},
				"source":                 {"type": "string", "description": "Where the cases came from, e.g. api, manual, chat."},
				"cursor":                 {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":                  {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_case",
		Title:       "Get case",
		Annotations: Annotations{Title: "Get case", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns one support case with the fields haij_list_cases lists. Its thread is read with haij_list_case_comments. contact_id is null for a key without the contacts scope.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["case_id"],
			"properties": {
				"case_id": {"type": "string", "description": "Case id."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_create_case",
		Title:       "Open case",
		Annotations: Annotations{Title: "Open case", OpenWorldHint: true},
		Description: "Opens a support case; subject is required, priority defaults to p2. requester_email links the company's contact with that address and creates none; contact_id needs the API key's contacts scope (403 without it). Without locale, a key with the contacts scope gives the case the language of its linked contact (contact_id, or the existing contact requester_email matches); without that scope or such a contact, locale is null and haij uses the company's default language. Give locale to set it either way. The call sends an Idempotency-Key derived from its arguments, or idempotency_key when given: a repeat within 24 hours returns the first case, flagged as a replay, and opens no other. Close a case with haij_close_case.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["subject"],
			"properties": {
				"subject":         {"type": "string", "minLength": 1, "maxLength": 200},
				"body":            {"type": "string", "maxLength": 10000, "description": "The case's first message."},
				"priority":        {"type": "string", "enum": ["p1", "p2", "p3"], "description": "Default p2."},
				"contact_id":      {"type": "string", "description": "Contact uuid (v7); needs the contacts scope."},
				"requester_email": {"type": "string", "description": "The requester's email; links the company's contact with that address, creates none."},
				"requester_name":  {"type": "string"},
				"locale":          {"type": "string", "enum": ["en", "es", "fr", "de", "it", "pt", "nl", "pl", "sv", "no", "da", "fi"]},
				"idempotency_key": {"type": "string", "minLength": 1, "maxLength": 255, "description": "Sent as the Idempotency-Key instead of the derived one."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_case",
		Title:       "Update case",
		Annotations: Annotations{Title: "Update case", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes a case's subject, priority or status; only the arguments given change. status takes new, in_progress or not_now: a case is closed with haij_close_case and reopened with haij_reopen_case, and status done is refused here before any request. Assign it with haij_assign_case.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["case_id"],
			"properties": {
				"case_id":  {"type": "string", "description": "Case id."},
				"subject":  {"type": "string", "minLength": 1, "maxLength": 200},
				"priority": {"type": "string", "enum": ["p1", "p2", "p3"]},
				"status":   {"type": "string", "enum": ["new", "in_progress", "not_now"]}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_assign_case",
		Title:       "Assign case",
		Annotations: Annotations{Title: "Assign case", IdempotentHint: true, OpenWorldHint: true},
		Description: "Hands a case to a member by sign-in email or membership_id, or leaves it to nobody with nobody: true. Give exactly one of the three; none or two are refused before any request. Answers the case with its assignee.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["case_id"],
			"properties": {
				"case_id":       {"type": "string", "description": "Case id."},
				"email":         {"type": "string", "description": "The member's sign-in email."},
				"membership_id": {"type": "string", "description": "The member's membership id."},
				"nobody":        {"type": "boolean", "description": "true unassigns the case."}
			},
			"anyOf": [{"required": ["email"]}, {"required": ["membership_id"]}, {"required": ["nobody"]}],
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_close_case",
		Title:       "Close case",
		Annotations: Annotations{Title: "Close case", IdempotentHint: true, OpenWorldHint: true},
		Description: "Closes a case: its status becomes done. Closing a closed case changes nothing. Reopen it with haij_reopen_case.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["case_id"],
			"properties": {
				"case_id": {"type": "string", "description": "Case id."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_reopen_case",
		Title:       "Reopen case",
		Annotations: Annotations{Title: "Reopen case", IdempotentHint: true, OpenWorldHint: true},
		Description: "Reopens a closed case into status new.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["case_id"],
			"properties": {
				"case_id": {"type": "string", "description": "Case id."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_list_case_comments",
		Title:       "List case comments",
		Annotations: Annotations{Title: "List case comments", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Lists a case's thread, oldest first. Each comment carries id, case_id, author (team or customer), internal (a note only the team sees), body, membership_id (the team member who wrote it, or null) and created_at. Cursor pagination: call again with next_cursor while has_more is true.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["case_id"],
			"properties": {
				"case_id": {"type": "string", "description": "Case id."},
				"cursor":  {"type": "string", "description": "Opaque cursor returned from the previous page."},
				"limit":   {"type": "integer", "minimum": 1, "maximum": 100, "description": "Page size (1..100)."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_comment_on_case",
		Title:       "Comment on case",
		Annotations: Annotations{Title: "Comment on case", OpenWorldHint: true},
		Description: "Adds a line to a case's thread, by the team (default) or recorded as the customer's (author customer). internal: true makes a note only the team sees; only the team writes one, so internal with author customer is refused before any request. A public team reply is recorded on the case, not sent: haij does not email it to the customer. The line also changes the case, which the answer (the line) does not show: a public team reply makes the case wait on the customer, moves a new case to in_progress and sets first_response_at if it is unset; a customer's line makes it wait on the team and brings a done or not_now case back to new; an internal note leaves status and waiting_on as they are.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["case_id", "body"],
			"properties": {
				"case_id":  {"type": "string", "description": "Case id."},
				"body":     {"type": "string", "minLength": 1},
				"author":   {"type": "string", "enum": ["team", "customer"], "description": "Default team."},
				"internal": {"type": "boolean", "description": "A note only the team sees."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_env",
		Title:       "Get workspace configuration",
		Annotations: Annotations{Title: "Get workspace configuration", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns the workspace's developer configuration, with no secret in it: plan, API keys (label and prefix only), webhooks (no signing secret), installed plugins (each with settings_url, setup_complete, setup_url, new_version_waiting and new_version_url: setup_complete null means haij does not judge that app's setup, not that it is missing; false means a person finishes it at setup_url; new_version_waiting true means an update of the app waits for an Owner or Admin, who installs or approves it at new_version_url (null when none waits): tell the user, and go on, because the app still works as before, without what the update adds; no command or tool does it), the sending domain and whether campaigns can be sent, Reviews, email_layout_exists, and what a site that embeds haij needs: company_key (the loader script's data-company-key, not a secret), allowed_domains (the sites forms may be framed on; empty, no outside site can frame them, and a form framed elsewhere shows blank), consent {installed, enabled} (the cookie banner; while it is not enabled a visitor cannot consent, so a tag that waits for consent never fires), loader {async, reason, scanned_at, pre_consent, managed_in_html} (which loader script the site needs: async true, the plain async loader.js is enough; false, the consent loader, first in <head>; null without the Consent app, where the plain async loader.js is the only snippet, and from a haij older than the key) and tags [{kind, measurement_id (GA4 only, else null), category, source, src (the script a custom_script tag loads, else null), edit_url (where the tag is changed), rules_count (its event rules, null for a tag that takes none) and rules_url (the page that adds one)}], the tracking tags the site loads. The pages are for Owners and Admins. warnings [{code, message, count, scanned_at, url}] is haij's advice about the setup, e.g. script_loaded_twice: show message as it is, it ends with the address in url; count is a number of hosts, not of trackers; an empty list is no all-clear. Change them with haij_add_allowed_domain, haij_remove_allowed_domain, haij_enable_consent and haij_add_ga4_tag; the rest is done in haij. Same data as haij env pull.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_add_allowed_domain",
		Title:       "Allow a site to embed the forms",
		Annotations: Annotations{Title: "Allow a site to embed the forms", IdempotentHint: true, OpenWorldHint: true},
		Description: "Adds a domain to the sites haij forms may be embedded on (haij_get_env's allowed_domains); it covers its subdomains, and a URL is stored as its bare host. structuredContent is {domain, allowed_domains, added}; added is false when the list held it already (nothing changed). A wildcard or a name without a dot is validation_failed. A list as long as the plan allows is domain_limit_reached, with details.limit and details.count: remove count - limit + 1 domains first, or change the plan. Published forms answer on the new site within a few seconds.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["domain"],
			"properties": {
				"domain":          {"type": "string", "minLength": 1, "maxLength": 2000, "description": "The site's domain, e.g. shop.example.com, or a URL on it."},
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key within 24 hours returns the first answer."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_remove_allowed_domain",
		Title:       "Stop a site from embedding the forms",
		Annotations: Annotations{Title: "Stop a site from embedding the forms", DestructiveHint: true, IdempotentHint: true, OpenWorldHint: true},
		Description: "Takes a domain off the sites haij forms may be embedded on; a domain not on the list answers the same. A form framed on that site shows blank within a few seconds (a form with its own embed settings keeps the sites those name).",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["domain"],
			"properties": {
				"domain": {"type": "string", "minLength": 1, "description": "The domain to remove, e.g. shop.example.com."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_enable_consent",
		Title:       "Turn the cookie consent banner on",
		Annotations: Annotations{Title: "Turn the cookie consent banner on", IdempotentHint: true, OpenWorldHint: true},
		Description: "Makes the site load the cookie consent banner: installs the Cookie Consent app with its default banner when the workspace lacks it, and switches it on. structuredContent is {installed, enabled, installed_now}. Until it is on, a visitor cannot consent, so a tag that waits for consent (GA4) never fires. It never starts a charge: a plan without the app answers forbidden, and one that would pay for it as an add-on payment_required (the owner installs it in haij, where its price shows). The banner's texts and design, and switching it off, are done in haij.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key within 24 hours returns the first answer."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_add_ga4_tag",
		Title:       "Add a Google Analytics 4 tag",
		Annotations: Annotations{Title: "Add a Google Analytics 4 tag", IdempotentHint: true, OpenWorldHint: true},
		Description: "Makes the site load Google Analytics 4 with the measurement ID, under the analytics consent category: with the consent banner on, it loads once a visitor allows analytics. structuredContent is the tag {kind, measurement_id, category, source, src, edit_url, rules_count, rules_url, added}; src is the script a custom_script tag loads, else null, so null here; edit_url is the page where the tag is changed and rules_url the one that adds an event rule, both for Owners and Admins; rules_count is how many rules it has; added is false when the workspace had a GA4 tag of its own with that ID (nothing changed, or it was switched on again). Another ID adds a second tag; it does not replace the first. A value that is not a GA4 measurement ID is validation_failed. Changing or removing a tag is done in haij.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["measurement_id"],
			"properties": {
				"measurement_id":  {"type": "string", "minLength": 1, "maxLength": 64, "description": "The GA4 measurement ID, e.g. G-1A2BCD345E."},
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key within 24 hours returns the first answer."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_brand",
		Title:       "Get brand",
		Annotations: Annotations{Title: "Get brand", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns the workspace brand as the SDK manifest serves it: the design tokens that are set, the resolved parts every surface draws (core.components), the same per enabled plugin, and logo_url (null without a logo). A workspace that never set a brand answers the blank brand. Same data as haij brand get.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_get_email_layout",
		Title:       "Get email layout",
		Annotations: Annotations{Title: "Get email layout", ReadOnlyHint: true, IdempotentHint: true},
		Description: "Returns the company email layout: its design and the header and footer blocks that wrap every template with use_company_layout. A workspace without one answers not_found (haij_create_email_layout makes it, as haij's email builder does on first open); haij_get_env's email_layout_exists says which. Same data as haij layout get.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_create_email_layout",
		Title:       "Make the company email layout",
		Annotations: Annotations{Title: "Make the company email layout", IdempotentHint: true, OpenWorldHint: true},
		Description: "Makes the company email layout as haij's email builder does when it first opens it: the workspace logo (or its name as a heading) in the header, its name in the footer, a design that follows the workspace brand. structuredContent is {made, layout}; made is false when the workspace had a layout already (returned unchanged; a workspace has at most one). From then on each template whose use_company_layout is true is sent in it; a template made before then needs haij_update_template use_company_layout true.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key within 24 hours returns the first answer."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_email_layout",
		Title:       "Update the company email layout's design",
		Annotations: Annotations{Title: "Update the company email layout's design", IdempotentHint: true, OpenWorldHint: true},
		Description: "Merges design into the company email layout's design: a key sent replaces the stored one, null removes it (that setting then follows the workspace brand), and a design read with haij_get_email_layout can be sent back whole. Its zones are header and footer only (each email keeps its own body style), template_style can only be styled, and tracking is each template's own: changing those is validation_failed, every reason at once, and nothing is saved. The change reaches every email sent in the layout from its next send or preview, campaigns already scheduled included. not_found while the workspace has no layout.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["design"],
			"properties": {
				"design": {"type": "object", "description": "Keys to merge into the layout's design, e.g. {\"accent_color\": \"#0f766e\", \"zones\": {\"footer\": {\"background_color\": \"#f3f4f6\"}}}; null removes a key."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_add_email_layout_block",
		Title:       "Add block to the company email layout",
		Annotations: Annotations{Title: "Add block to the company email layout", OpenWorldHint: true},
		Description: "Adds a block to the company email layout's header or footer, or with parent_block_id inside one of the layout's own Columns or Dynamic content blocks (column_index as in haij_add_template_block). The request, content rules, plan gates and refusals are haij_add_template_block's, without template_id; a body block is validation_failed (each email's content is the body). The block is in every email sent in the layout from its next send or preview. not_found while the workspace has no layout. Two identical calls make two blocks unless they share idempotency_key.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["block_type"],
			"properties": {
				"zone":            {"type": "string", "enum": ["header", "footer"], "description": "Required unless parent_block_id is given."},
				"block_type":      {"type": "string", "description": "text, heading, button, image, divider, spacer, columns, merge_field, social_links, form_cta, rating or dynamic_content."},
				"parent_block_id": {"type": "string", "minLength": 1, "description": "One of the layout's Columns or Dynamic content blocks to put the block inside."},
				"column_index":    {"type": "integer", "minimum": 0, "description": "With parent_block_id: the column (from 0) or the Dynamic content variant's place. Default 0."},
				"position":        {"type": "integer", "minimum": 0, "description": "Place among its siblings, from 0; omitted, last."},
				"locale":          {"type": "string", "description": "One of the layout's languages (en, sv and de for a layout haij made); default its main language."},
				"content":         {"type": "object", "description": "The block's settings and copy, keyed as haij_get_email_layout shows a block's content; on update merged, null removes a key."},
				"body_html":       {"type": "string", "description": "A Text block's copy, sanitised as the email is."},
				"style":           {"type": "object", "description": "The block's own style; on update merged, null removes a key."},
				"idempotency_key": {"type": "string", "maxLength": 255, "description": "Optional; a repeat with the same key returns the first block."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_update_email_layout_block",
		Title:       "Update or move block of the company email layout",
		Annotations: Annotations{Title: "Update or move block of the company email layout", IdempotentHint: true, OpenWorldHint: true},
		Description: "Changes or moves a block of the company email layout, as haij_update_template_block does a template's: content and style merge into its copy in locale (null removes a key), body_html replaces a Text block's copy, position moves it among its siblings, and parent_block_id / column_index move it into one of the layout's Columns or Dynamic content blocks or out to its zone (parent_block_id null). The change is in every email sent in the layout from its next send or preview.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["block_id"],
			"properties": {
				"block_id":        {"type": "string", "description": "Block uuid, from haij_get_email_layout's blocks."},
				"parent_block_id": {"type": ["string", "null"], "minLength": 1, "description": "Move it inside this Columns or Dynamic content block; null moves it out to its zone's top level."},
				"column_index":    {"type": "integer", "minimum": 0},
				"position":        {"type": "integer", "minimum": 0, "description": "Place among its siblings, from 0; omitted, last."},
				"locale":          {"type": "string", "description": "One of the layout's languages (en, sv and de for a layout haij made); default its main language."},
				"content":         {"type": "object", "description": "The block's settings and copy, keyed as haij_get_email_layout shows a block's content; on update merged, null removes a key."},
				"body_html":       {"type": "string", "description": "A Text block's copy, sanitised as the email is."},
				"style":           {"type": "object", "description": "The block's own style; on update merged, null removes a key."}
			},
			"additionalProperties": false
		}`),
	},
	{
		Name:        "haij_remove_email_layout_block",
		Title:       "Remove block from the company email layout",
		Annotations: Annotations{Title: "Remove block from the company email layout", DestructiveHint: true, OpenWorldHint: true},
		Description: "Deletes a block of the company email layout, with the blocks inside it when it is a Columns or Dynamic content block. It leaves every email sent in the layout from its next send or preview. A second call answers not_found.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"required": ["block_id"],
			"properties": {
				"block_id": {"type": "string", "description": "Block uuid, from haij_get_email_layout's blocks."}
			},
			"additionalProperties": false
		}`),
	},
}

// withFieldTypes fills a schema's ["__FIELD_TYPES__"] enum with the form
// builder's field types from the spec snapshot (internal/fieldtypes, #2),
// so the haij_add_field and haij_update_field enums copy nothing by hand.
func withFieldTypes(schema string) json.RawMessage {
	types, err := json.Marshal(fieldtypes.All())
	if err != nil {
		panic(err)
	}
	return json.RawMessage(strings.Replace(schema, `["__FIELD_TYPES__"]`, string(types), 1))
}
