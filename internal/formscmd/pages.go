package formscmd

// `haij forms pages list|add|update|remove` over
// /api/v1/forms/:form_id/pages (#80, haij#1370). A page is one of a
// form's sections: a form whose display mode is hybrid (the "Sections"
// layout) shows its pages one at a time, each with its own fields.

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
)

// pageArgs is what the page subcommands parse.
type pageArgs struct {
	formID, pageID, idempotencyKey string
	in                             client.FormPageInput
	locale                         *string // --locale as given; nil when absent
	err                            string
}

// parsePageArgs reads --form-id, the positional/--id page id and the
// page attributes. --show-heading is taken out first (takeOptionalBool).
func parsePageArgs(args []string) pageArgs {
	args, show, showErr := takeOptionalBool(args, "--show-heading=")
	f := pageArgs{err: showErr}
	f.in.ShowHeading = show
	str := func(v string) *string { return &v }
	position := func(v string) {
		n, err := strconv.Atoi(v)
		if err != nil {
			f.err = fmt.Sprintf("--position=%q is not an integer", v)
		}
		f.in.Position = &n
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
			f.pageID = args[i+1]
			i++
		case strings.HasPrefix(a, "--id="):
			f.pageID = strings.TrimPrefix(a, "--id=")
		case a == "--title" && i+1 < len(args):
			f.in.Title = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--title="):
			f.in.Title = str(strings.TrimPrefix(a, "--title="))
		case a == "--locale" && i+1 < len(args):
			f.locale = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--locale="):
			f.locale = str(strings.TrimPrefix(a, "--locale="))
		case a == "--position" && i+1 < len(args):
			position(args[i+1])
			i++
		case strings.HasPrefix(a, "--position="):
			position(strings.TrimPrefix(a, "--position="))
		case a == "--next-button-label" && i+1 < len(args):
			f.in.NextButtonLabel = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--next-button-label="):
			f.in.NextButtonLabel = str(strings.TrimPrefix(a, "--next-button-label="))
		case a == "--back-button-label" && i+1 < len(args):
			f.in.BackButtonLabel = str(args[i+1])
			i++
		case strings.HasPrefix(a, "--back-button-label="):
			f.in.BackButtonLabel = str(strings.TrimPrefix(a, "--back-button-label="))
		case a == "--idempotency-key" && i+1 < len(args):
			f.idempotencyKey = args[i+1]
			i++
		case strings.HasPrefix(a, "--idempotency-key="):
			f.idempotencyKey = strings.TrimPrefix(a, "--idempotency-key=")
		case !strings.HasPrefix(a, "--") && f.pageID == "":
			f.pageID = a
		}
	}
	if f.locale != nil {
		if strings.TrimSpace(*f.locale) == "" && f.err == "" {
			f.err = "--locale needs one of the form's languages (" + cmdutil.NextCmd("haij forms get <form_id>") + " lists them)"
		}
		f.in.Locale = *f.locale
	}
	return f
}

// pageSet reports whether an add or update sets anything: haij refuses
// an empty page object (400).
func pageSet(in client.FormPageInput) bool {
	return in.Title != nil || in.Position != nil || in.ShowHeading != nil || in.NextButtonLabel != nil || in.BackButtonLabel != nil
}

func runPagesList(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parsePageArgs(args)
	switch {
	case f.formID == "":
		return emit(envelope.Failure("missing_form_id", "haij forms pages list requires --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	case f.err != "":
		return emit(envelope.Failure("validation_failed", f.err, nil), stdout, stderr, jsonMode, 2)
	}
	pages, err := c.ListFormPages(context.Background(), f.formID)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	if jsonMode {
		env := cmdutil.ListSuccess(pages, false, "",
			fmt.Sprintf("Form %s has %d section%s", f.formID, len(pages), pluralS(len(pages))),
			[]envelope.Breadcrumb{
				{Action: "add a section", Cmd: fmt.Sprintf("haij forms pages add --form-id %s --title <title>", f.formID)},
				{Action: "show sections one at a time", Cmd: fmt.Sprintf("haij forms update %s --display-mode hybrid", f.formID)},
			})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	if len(pages) == 0 {
		fmt.Fprintf(stdout, "Form %s has no sections.\n", f.formID)
		return 0
	}
	// The title in the form's reading language, or with --locale the one
	// stored in that language, "-" where it has none.
	title := func(p client.FormSection) string {
		if f.locale != nil {
			if v := p.Translations[*f.locale]["title"]; v != "" {
				return cmdutil.TerminalSafe(v)
			}
			return "-"
		}
		return orDash(p.Title)
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "POS\tID\tTITLE\tHEADING\tNEXT\tBACK")
	for _, p := range pages {
		heading := "-"
		if p.ShowHeading != nil {
			heading = map[bool]string{true: "shown", false: "hidden"}[*p.ShowHeading]
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", p.Position, p.ID, title(p), heading, orDash(p.NextButtonLabel), orDash(p.BackButtonLabel))
	}
	_ = tw.Flush()
	return 0
}

func runPagesAdd(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parsePageArgs(args)
	switch {
	case f.err != "":
		return emit(envelope.Failure("validation_failed", f.err, nil), stdout, stderr, jsonMode, 2)
	case f.formID == "":
		return emit(envelope.Failure("missing_form_id", "haij forms pages add requires --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	case !pageSet(f.in):
		return emit(envelope.Failure("missing_arguments", "haij forms pages add needs at least one of --title, --position, --show-heading, --next-button-label or --back-button-label", nil), stdout, stderr, jsonMode, 2)
	}
	// No derived Idempotency-Key: two untitled sections are a normal
	// form. --idempotency-key makes a retry safe; a replay is flagged.
	replay := &cmdutil.Replay{Check: fmt.Sprintf("haij forms pages list --form-id %s", f.formID)}
	page, err := c.CreateFormPage(client.WithResponseInfo(context.Background(), &replay.Info), f.formID, f.in, f.idempotencyKey)
	if err != nil {
		return emitFieldErrors(err, stdout, stderr, jsonMode)
	}
	return emitPage(page, f.formID, fmt.Sprintf("Added section %s at position %d", page.ID, page.Position), replay, stdout, stderr, jsonMode)
}

func runPagesUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parsePageArgs(args)
	switch {
	case f.err != "":
		return emit(envelope.Failure("validation_failed", f.err, nil), stdout, stderr, jsonMode, 2)
	case f.formID == "" || f.pageID == "":
		return emit(envelope.Failure("missing_arguments", "haij forms pages update requires <page_id> and --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	case !pageSet(f.in):
		return emit(envelope.Failure("nothing_to_update", "haij forms pages update needs at least one of --title, --position, --show-heading, --next-button-label or --back-button-label", nil), stdout, stderr, jsonMode, 2)
	}
	page, err := c.UpdateFormPage(context.Background(), f.formID, f.pageID, f.in)
	if err != nil {
		return emitFieldErrors(err, stdout, stderr, jsonMode)
	}
	return emitPage(page, f.formID, fmt.Sprintf("Updated section %s", page.ID), nil, stdout, stderr, jsonMode)
}

func runPagesRemove(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parsePageArgs(args)
	if f.formID == "" || f.pageID == "" {
		return emit(envelope.Failure("missing_arguments", "haij forms pages remove requires <page_id> and --form-id <form_id>", nil), stdout, stderr, jsonMode, 2)
	}
	if err := c.DeleteFormPage(context.Background(), f.formID, f.pageID); err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Removed section %s from form %s, with the show/hide rules that skipped to it", f.pageID, f.formID)
	if jsonMode {
		env := envelope.Success(map[string]string{"id": f.pageID, "form_id": f.formID}, summary, []envelope.Breadcrumb{
			{Action: "list sections", Cmd: fmt.Sprintf("haij forms pages list --form-id %s", f.formID)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, summary)
	return 0
}

func emitPage(page *client.FormSection, formID, summary string, replay *cmdutil.Replay, stdout, stderr io.Writer, jsonMode bool) int {
	if jsonMode {
		env := envelope.Success(page, summary, []envelope.Breadcrumb{
			{Action: "list sections", Cmd: fmt.Sprintf("haij forms pages list --form-id %s", formID)},
			{Action: "put a field on it", Cmd: fmt.Sprintf("haij forms fields update <field_id> --form-id %s --page-id %s", formID, page.ID)},
		})
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintln(stdout, summary)
	renderSection(stdout, *page)
	return 0
}

// renderSection prints one section for forms get and the pages
// commands: position, title and id, then what it sets of its own and
// its title in every language.
func renderSection(out io.Writer, s client.FormSection) {
	fmt.Fprintf(out, "  %d  %s  (id %s)\n", s.Position, orDash(s.Title), cmdutil.TerminalSafe(s.ID))
	var own []string
	if s.ShowHeading != nil && !*s.ShowHeading {
		own = append(own, "heading hidden")
	}
	if s.NextButtonLabel != nil && *s.NextButtonLabel != "" {
		own = append(own, "next: "+cmdutil.TerminalSafe(*s.NextButtonLabel))
	}
	if s.BackButtonLabel != nil && *s.BackButtonLabel != "" {
		own = append(own, "back: "+cmdutil.TerminalSafe(*s.BackButtonLabel))
	}
	if len(own) > 0 {
		fmt.Fprintf(out, "     %s\n", strings.Join(own, "; "))
	}
	renderTranslations(out, "     ", s.Translations, client.SectionTextKeys)
}

func orDash(p *string) string {
	if p == nil || *p == "" {
		return "-"
	}
	return cmdutil.TerminalSafe(*p)
}

var pagesHelpText = `haij forms pages — a form's sections

A form in the Sections layout (haij forms update <id> --display-mode hybrid)
shows its sections one at a time, each with its own fields, title and Back
and Next buttons. Without that layout the sections are kept but not shown
one by one.

Subcommands:
  list     List a form's sections in order (--form-id): position, id, title,
           whether the numbered heading shows, and the section's own Next and
           Back labels ("-": the form's). --locale L shows the titles stored
           in that language. Not paginated.
  add      Add a section (--form-id; at least one of --title, --position,
           --show-heading [true|false], --next-button-label,
           --back-button-label). Without --position it goes last; a position
           of 0 or less also appends, so move one to the front with update.
           The first section added to a form in the Sections layout takes in
           every field that is on none; a later one starts empty. Pass
           --idempotency-key to make a retry safe.
  update   Change a section (<page_id> --form-id; the same flags). --position
           moves it to that index, from 0.
  remove   Delete a section that has no fields, with the show/hide rules that
           skip to it (<page_id> --form-id). A section with fields is refused
           (invalid_state): move them first.

--title is written in --locale, one of the form's languages (default: the
language the form's title is read in); "" removes that language's title.
--next-button-label and --back-button-label are one text for every language;
"" uses the form's.

Put a field on a section with haij forms fields add|update --page-id <page_id>.

Common flags:
  --profile <name>   Override the active profile
  --json             Emit basecamp-style JSON envelope
`
