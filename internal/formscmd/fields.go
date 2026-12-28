package formscmd

// `haij forms fields list|add|update|remove` over
// /api/v1/forms/:form_id/fields (#34). The API has no single-field read
// and no status guard: fields change on published forms too, and a
// removed field is gone, with its child fields and the conditions that
// use it.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/fieldtypes"
)

// fieldArgs is what the field subcommands parse.
type fieldArgs struct {
	formID, fieldID, idempotencyKey string
	in                              client.FormFieldInput
	locale                          *string // --locale as given; nil when absent
	err                             string  // a value that does not parse
}

// parseFieldArgs reads --form-id, the positional/--id field id and the
// field attributes. --required is taken out first (takeRequired) and is
// gone from args here.
func parseFieldArgs(args []string) fieldArgs {
	var f fieldArgs
	str := func(v string) *string { return &v }
	position := func(v string) {
		n, err := strconv.Atoi(v)
		if err != nil {
			f.err = fmt.Sprintf("--position=%q is not an integer", v)
		}
		f.in.Position = &n
	}
	column := func(v string) {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			f.err = fmt.Sprintf("--column-index=%q is not a column number (0, 1 or 2)", v)
		}
		f.in.ColumnIndex = &n
	}
	config := func(v string) {
		if err := json.Unmarshal([]byte(v), &f.in.Config); err != nil || f.in.Config == nil {
			f.err = `--config must be a JSON object, e.g. '{"options":["Yes","No"]}'`
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--form-id" && i+1 < len(args):
			f.formID = args[i+1]
			i++
		case strings.HasPrefix(a, "--form-id="):
			f.formID = strings.TrimPrefix(a, "--form-id=")
		case a == "--id" && i+1 < len(args):
			f.fieldID = args[i+1]
			i++
		case strings.HasPrefix(a, "--id="):
			f.fieldID = strings.TrimPrefix(a, "--id=")
		case a == "--type" && i+1 < len(args):
			f.in.FieldType = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--type="):
			f.in.FieldType = str(strings.TrimPrefix(a, "--type="))
		case a == "--label" && i+1 < len(args):
			f.in.Label = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--label="):
			f.in.Label = str(strings.TrimPrefix(a, "--label="))
		case a == "--placeholder" && i+1 < len(args):
			f.in.Placeholder = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--placeholder="):
			f.in.Placeholder = str(strings.TrimPrefix(a, "--placeholder="))
		case a == "--hint" && i+1 < len(args):
			f.in.Hint = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--hint="):
			f.in.Hint = str(strings.TrimPrefix(a, "--hint="))
		case a == "--locale" && i+1 < len(args):
			f.locale = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--locale="):
			f.locale = str(strings.TrimPrefix(a, "--locale="))
		case a == "--prompt" && i+1 < len(args):
			f.in.Prompt = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--prompt="):
			f.in.Prompt = str(strings.TrimPrefix(a, "--prompt="))
		case a == "--alt-text" && i+1 < len(args):
			f.in.AltText = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--alt-text="):
			f.in.AltText = str(strings.TrimPrefix(a, "--alt-text="))
		case a == "--privacy-policy-label" && i+1 < len(args):
			f.in.PrivacyPolicyLabel = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--privacy-policy-label="):
			f.in.PrivacyPolicyLabel = str(strings.TrimPrefix(a, "--privacy-policy-label="))
		case a == "--body-html" && i+1 < len(args):
			f.in.BodyHTML = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--body-html="):
			f.in.BodyHTML = str(strings.TrimPrefix(a, "--body-html="))
		case a == "--add-row-label" && i+1 < len(args):
			f.in.AddRowLabel = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--add-row-label="):
			f.in.AddRowLabel = str(strings.TrimPrefix(a, "--add-row-label="))
		case a == "--consent-statement" && i+1 < len(args):
			f.in.ConsentStatement = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--consent-statement="):
			f.in.ConsentStatement = str(strings.TrimPrefix(a, "--consent-statement="))
		case a == "--parent-id" && i+1 < len(args):
			f.in.ParentFieldID = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--parent-id="):
			f.in.ParentFieldID = str(strings.TrimPrefix(a, "--parent-id="))
		case a == "--top-level":
			f.in.TopLevel = true
		case a == "--page-id" && i+1 < len(args):
			f.in.FormPageID = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--page-id="):
			f.in.FormPageID = str(strings.TrimPrefix(a, "--page-id="))
		case a == "--no-page":
			f.in.NoPage = true
		case a == "--column-index" && i+1 < len(args):
			column(args[i+1])
			i++
		case strings.HasPrefix(a, "--column-index="):
			column(strings.TrimPrefix(a, "--column-index="))
		case a == "--idempotency-key" && i+1 < len(args):
			f.idempotencyKey = args[i+1]
			i++
		case strings.HasPrefix(a, "--idempotency-key="):
			f.idempotencyKey = strings.TrimPrefix(a, "--idempotency-key=")
		case a == "--position" && i+1 < len(args):
			position(args[i+1])
			i++
		case strings.HasPrefix(a, "--position="):
			position(strings.TrimPrefix(a, "--position="))
		case a == "--config" && i+1 < len(args):
			config(args[i+1])
			i++
		case strings.HasPrefix(a, "--config="):
			config(strings.TrimPrefix(a, "--config="))
		case !strings.HasPrefix(a, "--") && f.fieldID == "":
			f.fieldID = a
		}
	}
	// --locale names one of the form's languages (haij#2568); a blank one
	// is refused rather than read as "the default language".
	if f.locale != nil {
		if strings.TrimSpace(*f.locale) == "" && f.err == "" {
			f.err = "--locale needs one of the form's languages (" + cmdutil.NextCmd("haij forms get <form_id>") + " lists them)"
		}
		f.in.Locale = *f.locale
	}
	// A blank --parent-id is refused rather than read as the top level,
	// which --top-level names (haij#2641).
	switch {
	case f.err != "":
	case f.in.ParentFieldID != nil && strings.TrimSpace(*f.in.ParentFieldID) == "":
		f.err = "--parent-id needs the id of a columns or repeater field of the form; --top-level moves a field out of one"
	case f.in.ParentFieldID != nil && f.in.TopLevel:
		f.err = "--parent-id and --top-level contradict each other: give one"
	case f.in.TopLevel && f.in.ColumnIndex != nil:
		f.err = "--column-index has no meaning with --top-level: a top-level field has no column"
	case f.in.FormPageID != nil && strings.TrimSpace(*f.in.FormPageID) == "":
		f.err = "--page-id needs the id of one of the form's sections (" + cmdutil.NextCmd("haij forms pages list") + "); --no-page takes a field off its section"
	case f.in.FormPageID != nil && f.in.NoPage:
		f.err = "--page-id and --no-page contradict each other: give one"
	}
	return f
}

// takeRequired removes --required from args: `--required true|false` or
// `--required=true|false`, so update can also make a field optional
// again. With bare, a --required not followed by true or false means
// true (add's switch form). add used to read only that switch, so
// `--required false` made the field REQUIRED and dropped the "false".
func takeRequired(args []string, bare bool) ([]string, *bool, string) {
	var rest []string
	var required *bool
	errMsg := ""
	set := func(v string) {
		switch v {
		case "true", "false":
			b := v == "true"
			required = &b
		default:
			errMsg = fmt.Sprintf("--required=%q must be true or false", v)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := ""
		if i+1 < len(args) {
			next = args[i+1]
		}
		switch {
		case a == "--required" && (next == "true" || next == "false"):
			set(next)
			i++
		case a == "--required" && bare:
			set("true")
		case a == "--required" && i+1 < len(args):
			set(next)
			i++
		case strings.HasPrefix(a, "--required="):
			set(strings.TrimPrefix(a, "--required="))
		default:
			rest = append(rest, a)
		}
	}
	return rest, required, errMsg
}

func runFieldsList(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parseFieldArgs(args)
	if f.formID == "" {
		return emit(envelope.Failure("missing_form_id", "haij forms fields list requires --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	}
	if f.err != "" {
		return emit(envelope.Failure("validation_failed", f.err, nil), stdout, stderr, jsonMode, 2)
	}
	fields, err := c.ListFormFields(context.Background(), f.formID)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	if jsonMode {
		// Every field in one answer: meta.has_more is always false.
		env := cmdutil.ListSuccess(fields, false, "",
			fmt.Sprintf("Form %s has %d field%s", f.formID, len(fields), pluralS(len(fields))),
			[]envelope.Breadcrumb{
				{Action: "add a field", Cmd: fmt.Sprintf("haij forms fields add --form-id %s --type short_text --label <label>", f.formID)},
			})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	// The texts in the form's reading language, or with --locale the ones
	// stored in that language, "-" where it has none of its own: a
	// translation can be checked without opening the form (haij#2568).
	text := func(fl client.FormField, key string, read *string) string {
		if f.locale != nil {
			v, ok := fl.Translations[*f.locale][key]
			if !ok || v == "" {
				return "-"
			}
			return cmdutil.TerminalSafe(v)
		}
		if read == nil || *read == "" {
			return "-"
		}
		return cmdutil.TerminalSafe(*read)
	}
	section := sectionColumn(c, f.formID, fields)
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	head := "POS\tID\tTYPE\tLABEL\tPLACEHOLDER\tHINT\tREQUIRED"
	if section != nil {
		head += "\tSECTION"
	}
	fmt.Fprintln(tw, head)
	for _, row := range fieldTree(fields) {
		fl := row.field
		label := fl.Label
		pos := strconv.Itoa(fl.Position)
		if row.child {
			pos = "  " + pos
			if row.column {
				pos += fmt.Sprintf(" c%d", *fl.ColumnIndex)
			}
		}
		line := fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%v", pos, fl.ID, fl.Type,
			text(fl, "label", &label), text(fl, "placeholder", fl.Placeholder), text(fl, "hint", fl.Hint), fl.Required)
		if section != nil {
			// A field in a container is on its container's section.
			s := ""
			if !row.child {
				s = section(fl.FormPageID)
			}
			line += "\t" + s
		}
		fmt.Fprintln(tw, line)
	}
	_ = tw.Flush()
	return 0
}

// sectionColumn returns how fields list names a field's section, or nil
// when no field is on one (no column then). A section is named by its
// position, as forms pages list shows it; "-" is none. The positions
// cost one more request; should it fail, the section's id is shown.
func sectionColumn(c *client.Client, formID string, fields []client.FormField) func(*string) string {
	on := false
	for _, fl := range fields {
		on = on || fl.FormPageID != nil
	}
	if !on {
		return nil
	}
	pos := map[string]string{}
	if pages, err := c.ListFormPages(context.Background(), formID); err == nil {
		for _, p := range pages {
			pos[p.ID] = strconv.Itoa(p.Position)
		}
	}
	return func(id *string) string {
		switch {
		case id == nil:
			return "-"
		case pos[*id] != "":
			return pos[*id]
		}
		return cmdutil.TerminalSafe(*id)
	}
}

// treeRow is one line of the fields table: a field, and whether it sits
// inside a columns or repeater field (child) and in one of a columns
// field's columns (column).
type treeRow struct {
	field         client.FormField
	child, column bool
}

// fieldTree orders fields as the form shows them: each top-level field
// in position order, followed by the fields inside it, by column and
// then position (haij#2641). haij nests one level only; a field whose
// parent is not a top-level field of the list is shown at the top level,
// so none is lost.
func fieldTree(fields []client.FormField) []treeRow {
	byID := make(map[string]client.FormField, len(fields))
	for _, fl := range fields {
		byID[fl.ID] = fl
	}
	isTop := func(fl client.FormField) bool {
		p := fl.ParentFieldID
		if p == nil || *p == fl.ID {
			return true
		}
		_, known := byID[*p]
		return !known
	}
	children := map[string][]client.FormField{}
	var top []client.FormField
	for _, fl := range fields {
		if !isTop(fl) && isTop(byID[*fl.ParentFieldID]) {
			children[*fl.ParentFieldID] = append(children[*fl.ParentFieldID], fl)
			continue
		}
		top = append(top, fl)
	}
	col := func(fl client.FormField) int {
		if fl.ColumnIndex == nil {
			return 0
		}
		return *fl.ColumnIndex
	}
	sort.SliceStable(top, func(i, j int) bool { return top[i].Position < top[j].Position })
	var rows []treeRow
	for _, fl := range top {
		rows = append(rows, treeRow{field: fl})
		kids := children[fl.ID]
		sort.SliceStable(kids, func(i, j int) bool {
			if col(kids[i]) != col(kids[j]) {
				return col(kids[i]) < col(kids[j])
			}
			return kids[i].Position < kids[j].Position
		})
		for _, k := range kids {
			rows = append(rows, treeRow{field: k, child: true, column: fl.Type == "columns" && k.ColumnIndex != nil})
		}
	}
	return rows
}

func runFieldsAdd(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	args, required, requiredErr := takeRequired(args, true)
	f := parseFieldArgs(args)
	f.in.Required = required
	if requiredErr != "" {
		f.err = requiredErr
	}
	switch {
	case f.err != "":
		return emit(envelope.Failure("validation_failed", f.err, nil), stdout, stderr, jsonMode, 2)
	case f.formID == "":
		return emit(envelope.Failure("missing_form_id", "haij forms fields add requires --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	case f.in.FieldType == nil || *f.in.FieldType == "":
		return emit(envelope.Failure("missing_type", "haij forms fields add requires --type <field_type> ("+cmdutil.NextCmd("haij forms fields --help")+" lists them)", nil), stdout, stderr, jsonMode, 2)
	}
	// No derived Idempotency-Key: two identical fields (two dividers, two
	// spacers) are a normal form. Pass --idempotency-key to make a retry
	// safe.
	// A reused key replays the first add for 24 hours; that is flagged (#47).
	replay := &cmdutil.Replay{Check: fmt.Sprintf("haij forms fields list --form-id %s", f.formID)}
	field, err := c.CreateFormField(client.WithResponseInfo(context.Background(), &replay.Info), f.formID, f.in, f.idempotencyKey)
	if err != nil {
		return emitFieldErrors(err, stdout, stderr, jsonMode)
	}
	return emitField(field, f.formID, fmt.Sprintf("Added %s field %s at position %d", field.Type, field.ID, field.Position), replay, stdout, stderr, jsonMode)
}

func runFieldsUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	args, required, requiredErr := takeRequired(args, false)
	f := parseFieldArgs(args)
	f.in.Required = required
	if requiredErr != "" {
		f.err = requiredErr
	}
	switch {
	case f.err != "":
		return emit(envelope.Failure("validation_failed", f.err, nil), stdout, stderr, jsonMode, 2)
	case f.formID == "" || f.fieldID == "":
		return emit(envelope.Failure("missing_arguments", "haij forms fields update requires <field_id> and --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	case f.in.Config == nil && f.in.FieldType == nil && f.in.Required == nil && f.in.Position == nil && !fieldTextsSet(f.in) &&
		f.in.ParentFieldID == nil && !f.in.TopLevel && f.in.ColumnIndex == nil && f.in.FormPageID == nil && !f.in.NoPage:
		return emit(envelope.Failure("nothing_to_update", "haij forms fields update needs at least one of --type, --label, --placeholder, --hint (or another text), --required, --position, --parent-id, --top-level, --column-index, --page-id, --no-page or --config", nil), stdout, stderr, jsonMode, 2)
	}
	field, err := c.UpdateFormField(context.Background(), f.formID, f.fieldID, f.in)
	if err != nil {
		return emitFieldErrors(err, stdout, stderr, jsonMode)
	}
	return emitField(field, f.formID, fmt.Sprintf("Updated field %s", field.ID), nil, stdout, stderr, jsonMode)
}

func runFieldsRemove(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parseFieldArgs(args)
	if f.formID == "" || f.fieldID == "" {
		return emit(envelope.Failure("missing_arguments", "haij forms fields remove requires <field_id> and --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	}
	if err := c.DeleteFormField(context.Background(), f.formID, f.fieldID); err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Removed field %s from form %s, with its child fields and the conditions that used it", f.fieldID, f.formID)
	if jsonMode {
		env := envelope.Success(map[string]string{"id": f.fieldID, "form_id": f.formID}, summary, []envelope.Breadcrumb{
			{Action: "list fields", Cmd: fmt.Sprintf("haij forms fields list --form-id %s", f.formID)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, summary)
	return 0
}

// emitField prints a saved field. haij's warnings (e.g.
// field_not_on_a_page) go into data.warnings and the summary with
// --json, and onto stderr for a person.
func emitField(saved *client.SavedField, formID, summary string, replay *cmdutil.Replay, stdout, stderr io.Writer, jsonMode bool) int {
	field := &saved.FormField
	if jsonMode {
		for _, w := range saved.Warnings {
			summary += "; warning: " + w.Message
		}
		crumbs := []envelope.Breadcrumb{
			{Action: "list fields", Cmd: fmt.Sprintf("haij forms fields list --form-id %s", formID)},
		}
		for _, w := range saved.Warnings {
			if w.Code == "field_not_on_a_page" {
				crumbs = append(crumbs, envelope.Breadcrumb{Action: "put it on a section",
					Cmd: fmt.Sprintf("haij forms fields update %s --form-id %s --page-id <page_id>", field.ID, formID)})
				break
			}
		}
		env := envelope.Success(saved, summary, crumbs)
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	for _, w := range saved.Warnings {
		fmt.Fprintf(stderr, "warning: %s (%s)\n", cmdutil.TerminalSafe(w.Message), cmdutil.TerminalSafe(w.Code))
	}
	fmt.Fprintln(stdout, summary)
	cfg, _ := json.Marshal(field.Config)
	opt := func(p *string) string {
		if p == nil || *p == "" {
			return "-"
		}
		return cmdutil.TerminalSafe(*p)
	}
	fmt.Fprintf(stdout, "id:          %s\ntype:        %s\nlabel:       %s\nplaceholder: %s\nhint:        %s\nrequired:    %v\nposition:    %d\nconfig:      %s\n",
		field.ID, field.Type, cmdutil.TerminalSafe(field.Label), opt(field.Placeholder), opt(field.Hint), field.Required, field.Position, cfg)
	if field.ConsentStatement != nil {
		fmt.Fprintf(stdout, "statement:   %s\n", cmdutil.TerminalSafe(*field.ConsentStatement))
	}
	if field.ParentFieldID != nil {
		fmt.Fprintf(stdout, "parent:      %s\n", cmdutil.TerminalSafe(*field.ParentFieldID))
	}
	if field.ColumnIndex != nil && field.ParentFieldID != nil {
		fmt.Fprintf(stdout, "column:      %d\n", *field.ColumnIndex)
	}
	if field.FormPageID != nil {
		fmt.Fprintf(stdout, "section:     %s\n", cmdutil.TerminalSafe(*field.FormPageID))
	}
	if len(field.Translations) > 0 {
		fmt.Fprintln(stdout, "texts:")
		renderTranslations(stdout, "  ", field.Translations, client.FieldTextKeys)
	}
	return 0
}

// fieldTextsSet reports whether an add or update sets any field text.
func fieldTextsSet(in client.FormFieldInput) bool {
	return in.Label != nil || in.Placeholder != nil || in.Hint != nil || in.Prompt != nil ||
		in.AltText != nil || in.PrivacyPolicyLabel != nil || in.BodyHTML != nil || in.AddRowLabel != nil ||
		in.ConsentStatement != nil
}

var fieldsHelpText = `haij forms fields — a form's fields

Subcommands:
  list     List a form's fields by position (--form-id), with label,
           placeholder and hint; --locale L shows the ones stored in that
           language ("-" where it has none of its own); --json carries
           every language's texts in translations. A field inside a
           columns or repeater field is listed under it, indented; a
           columns child's column follows its position (c0, c1, c2)
  add      Add a field (--form-id, --type; --label, --required [true|false],
           --position, --placeholder, --hint, --config '<json>'); a bare
           --required means true; without --position it goes last. Pass
           --idempotency-key to make a retry safe. --parent-id puts it
           inside a columns or repeater field (--column-index: its column
           in a columns field, from 0)
  update   Change a field (<field_id> --form-id; --required true|false).
           --config REPLACES the whole config: send every key you want kept.
           Without consent_kind a consent field is data_processing, so an
           Email marketing field becomes a required one.
           --parent-id moves it into a columns or repeater field,
           --top-level out of one; without --position it goes last there.

Sections: on add and update, --page-id puts a top-level field on one of the
form's sections (haij forms pages list); update --no-page takes it off. A
field in a columns or repeater field is on its container's section. On a
form in the Sections layout (display mode hybrid) that has sections, a field
on none is saved but visitors never see it: haij answers a warning
(field_not_on_a_page), printed on stderr and in data.warnings. list shows a
SECTION column (the section's position) once a field is on one.

Texts per language: on add and update, --label, --placeholder, --hint,
--prompt (a dropdown's first line), --alt-text (an image's),
--privacy-policy-label (a consent field's link text), --consent-statement (the
sentence beside a consent field's box), --body-html (a paragraph's content)
and --add-row-label (a repeater's Add button) are written in --locale, one of
the form's languages (haij forms get lists them; default: the language the
form's title is read in). "" removes that language's text.
A choice's labels per language are in config.option_labels.
  remove   Delete a field for good, with its child fields and the
           conditions that use it (<field_id> --form-id)

Field types:
` + fieldTypesHelp() + `

Common config keys: options ["A","B"] (multiple_choice, dropdown, checkbox,
radio), allow_other, min / max / step (number), min_date / max_date (date),
max_stars (rating), max_size_mb / accepted_types (file_upload),
column_count 2..3 (columns), privacy_policy_url / consent_kind
data_processing|email_marketing (consent), min_rows 0..50 (default 1) /
max_rows 1..50 (default 10) / fields_per_line 1..3 (default 2) (repeater).

consent: --consent-statement writes the sentence beside the box, in --locale.
Where none was written the field shows haij's own for its config.consent_kind,
data_processing (the default) or email_marketing. A sentence somebody wrote
stays, in every language, when the kind changes: send the new one with the new
kind. The kind also decides whether the field is required: data_processing
always is, email_marketing never; --required does not change it.

repeater: the respondent repeats the fields inside it, a row at a time
("Add another"); add them with --parent-id <repeater_id>. They can be
short_text, long_text, number, email, phone, date, dropdown, radio or
checkbox. Its answer is a list of rows, each keyed by those fields' ids:
{"<repeater_id>": [{"<field_id>": "Ada"}, …]}. A repeater is never required
(min_rows says how many rows must be filled in), no show/hide rule reads it or
a field inside it, and a field with show/hide rules cannot move into one.

calculated: config formula, e.g. '{{quantity}} * {{unit_price}}'. A {{token}}
is another field's English label as a slug ("Unit price" is unit_price);
operators + - * / ( ), comparisons, AND, OR, and SUM MIN MAX ABS ROUND(x, n)
IF(cond, a, b). Optional decimals (0-6, default 2), prefix, suffix, and
visible ("0" hides it). Never required. A formula that does not parse, or
names no single numeric field, is refused (422 on config).

Fields can change on published forms too; entries keep what they stored.
`

// fieldTypesHelp lists the field types from the spec snapshot
// (internal/fieldtypes, #2): those that collect an answer, wrapped, then
// the layout types.
func fieldTypesHelp() string {
	var answer, layout []string
	for _, t := range fieldtypes.All() {
		if fieldtypes.Layout[t] {
			layout = append(layout, t)
		} else {
			answer = append(answer, t)
		}
	}
	var lines []string
	line := " "
	for _, t := range answer {
		if len(line)+1+len(t) > 74 {
			lines = append(lines, line)
			line = " "
		}
		line += " " + t
	}
	lines = append(lines, line)
	lines = append(lines, "  Layout (collect no data): "+strings.Join(layout, " "))
	return strings.Join(lines, "\n")
}
