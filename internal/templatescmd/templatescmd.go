// Package templatescmd implements the `haij templates ...` subcommand
// family: email templates over /api/v1/email_templates (haij#1070).
//
// Commands wired (#38):
//
//	haij templates list    [--status S] [--category C] [--limit N] [--cursor X] [--json]
//	haij templates get <id>                                [--json]
//	haij templates preview <id> [--locale L] [--contact C] [--text] [--json]
//	haij templates create --name <n> --brief <b> [--category C] [--locale L] [--form-id F] [--rating]
//	                      [--use-company-layout true|false] [--idempotency-key K] [--wait]
//	                      [--timeout D] [--json]
//
// update, blocks and locales edit a draft (#66, haij#2582): see edit.go.
//
// The API never publishes, sends or deletes a template: create makes a
// draft and queues its AI generation (202), the edit commands change a
// draft, and a person publishes it in the app. Nothing here says "sent"
// or "published".
package templatescmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/templatecheck"
)

// pollInterval is how often `create --wait` re-reads the template.
// Tests shorten it.
var pollInterval = 3 * time.Second

// defaultWaitTimeout bounds `create --wait` when --timeout is not given.
const defaultWaitTimeout = 5 * time.Minute

// Run is the public entry. Real network factory.
func Run(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer) int {
	return RunWith(args, globalProfileFlag, jsonMode, stdout, stderr, cmdutil.DefaultFactory)
}

// RunWith is the testable entry — accepts an httptest-backed factory.
func RunWith(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory cmdutil.ClientFactory) int {
	args, globalProfileFlag, jsonMode = cmdutil.StripCommonFlags(args, globalProfileFlag, jsonMode)

	if len(args) == 0 || cmdutil.IsHelpFlag(args[0]) {
		fmt.Fprint(stdout, helpText)
		return 0
	}

	// Pick the subcommand and honour --help before resolving the
	// profile, so neither needs a login or a network round-trip.
	var run func(cmdutil.Resolved) int
	switch args[0] {
	case "list":
		run = func(res cmdutil.Resolved) int { return runList(res.Client, args[1:], stdout, stderr, jsonMode) }
	case "get":
		run = func(res cmdutil.Resolved) int { return runGet(res.Client, args[1:], stdout, stderr, jsonMode) }
	case "preview":
		run = func(res cmdutil.Resolved) int { return runPreview(res.Client, args[1:], stdout, stderr, jsonMode) }
	case "create":
		run = func(res cmdutil.Resolved) int {
			return runCreate(res.Client, res.ProfileName, args[1:], stdout, stderr, jsonMode)
		}
	case "update":
		run = func(res cmdutil.Resolved) int { return runUpdate(res.Client, args[1:], stdout, stderr, jsonMode) }
	case "blocks", "locales":
		// Two words: `blocks add`, `locales add`, …
		subs := map[string]map[string]func(*client.Client, []string, io.Writer, io.Writer, bool) int{
			"blocks":  {"add": runBlocksAdd, "update": runBlocksUpdate, "move": runBlocksMove, "remove": runBlocksRemove},
			"locales": {"add": runLocalesAdd},
		}[args[0]]
		if len(args) < 2 || cmdutil.IsHelpFlag(args[1]) {
			fmt.Fprint(stdout, helpText)
			return 0
		}
		fn, ok := subs[args[1]]
		if !ok {
			fmt.Fprintf(stderr, "haij templates %s: unknown subcommand %q\n", args[0], args[1])
			return 2
		}
		rest := args[2:]
		args = append([]string{args[0]}, rest...) // the help check below reads args[1:]
		run = func(res cmdutil.Resolved) int { return fn(res.Client, rest, stdout, stderr, jsonMode) }
	default:
		fmt.Fprintf(stderr, "haij templates: unknown subcommand %q\n", args[0])
		return 2
	}
	if cmdutil.WantsHelp(args[1:]) {
		fmt.Fprint(stdout, helpText)
		return 0
	}

	res := cmdutil.ResolveAndPreflight(cmdutil.ResolveOptions{
		GlobalProfileFlag: globalProfileFlag,
		JSONMode:          jsonMode,
		Stdout:            stdout,
		Stderr:            stderr,
		Factory:           factory,
	})
	if !res.ExitOK {
		return res.ExitCode
	}
	return run(res)
}

func runList(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	opts := client.ListEmailTemplatesOptions{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--limit" && i+1 < len(args):
			if v, err := strconv.Atoi(args[i+1]); err == nil {
				opts.Limit = v
			}
			i++
		case strings.HasPrefix(a, "--limit="):
			if v, err := strconv.Atoi(strings.TrimPrefix(a, "--limit=")); err == nil {
				opts.Limit = v
			}
		case a == "--cursor" && i+1 < len(args):
			opts.Cursor = args[i+1]
			i++
		case strings.HasPrefix(a, "--cursor="):
			opts.Cursor = strings.TrimPrefix(a, "--cursor=")
		case a == "--status" && i+1 < len(args):
			opts.Status = args[i+1]
			i++
		case strings.HasPrefix(a, "--status="):
			opts.Status = strings.TrimPrefix(a, "--status=")
		case a == "--category" && i+1 < len(args):
			opts.Category = args[i+1]
			i++
		case strings.HasPrefix(a, "--category="):
			opts.Category = strings.TrimPrefix(a, "--category=")
		}
	}

	page, err := c.ListEmailTemplates(context.Background(), opts)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}

	if jsonMode {
		crumbs := []envelope.Breadcrumb{}
		if page.HasMore {
			crumbs = append(crumbs, envelope.Breadcrumb{
				Action: "next page",
				Cmd:    fmt.Sprintf("haij templates list --cursor %s", page.NextCursor),
			})
		}
		crumbs = append(crumbs,
			envelope.Breadcrumb{Action: "create template", Cmd: `haij templates create --name <n> --brief "<what the email says>"`},
		)
		env := cmdutil.ListSuccess(page.Data, page.HasMore, page.NextCursor,
			fmt.Sprintf("Listed %d template%s", len(page.Data), pluralS(len(page.Data))),
			crumbs)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tSTATUS\tCATEGORY\tSENDABLE\tCOMPANY_LAYOUT")
	for _, t := range page.Data {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%v\t%v\n", t.ID, safe(primary(t.Name, t.Locales)), t.Status, t.Category, t.SendableByAPI, t.UseCompanyLayout)
	}
	_ = tw.Flush()
	return 0
}

func runGet(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := cmdutil.IDArg(args)
	if id == "" {
		env := envelope.Failure("missing_template_id", "haij templates get requires <template_id>", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	t, err := c.GetEmailTemplate(context.Background(), id)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	view := templatecheck.ViewOf(t)
	if jsonMode {
		env := envelope.Success(
			view,
			fmt.Sprintf("Template %s (%s, generation %s, sendable_by_api=%v)", t.ID, t.Status, generationStatus(t), t.SendableByAPI)+templatecheck.Summary(view.Warnings),
			[]envelope.Breadcrumb{
				{Action: "preview", Cmd: fmt.Sprintf("haij templates preview %s", t.ID)},
			},
		)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	renderTemplate(stdout, t)
	templatecheck.Print(stderr, view.Warnings)
	return 0
}

func runPreview(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := ""
	locale := ""
	contactID := ""
	text := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--locale" && i+1 < len(args):
			locale = args[i+1]
			i++
		case strings.HasPrefix(a, "--locale="):
			locale = strings.TrimPrefix(a, "--locale=")
		case a == "--contact" && i+1 < len(args):
			contactID = args[i+1]
			i++
		case strings.HasPrefix(a, "--contact="):
			contactID = strings.TrimPrefix(a, "--contact=")
		case a == "--text":
			text = true
		case a == "--id" && i+1 < len(args):
			id = args[i+1]
			i++
		case strings.HasPrefix(a, "--id="):
			id = strings.TrimPrefix(a, "--id=")
		case !strings.HasPrefix(a, "--") && id == "":
			id = a
		}
	}
	if id == "" {
		env := envelope.Failure("missing_template_id", "haij templates preview requires <template_id>", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	p, err := c.PreviewEmailTemplate(context.Background(), id, locale, contactID)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Preview of template %s (%s)", id, p.Locale)
	if contactID != "" {
		summary = fmt.Sprintf("Preview of template %s (%s) for contact %s", id, p.Locale, contactID)
	}
	// For a contact the server renders a locale the template has no copy
	// for in the template's own language, as a send does.
	fallback := ""
	if locale != "" && p.Locale != "" && p.Locale != locale {
		fallback = fmt.Sprintf("the template has no %s copy; rendered in %s instead", locale, p.Locale)
	}
	if jsonMode {
		if fallback != "" {
			summary += "; " + fallback
		}
		env := envelope.Success(
			p,
			summary,
			[]envelope.Breadcrumb{
				{Action: "fetch template", Cmd: fmt.Sprintf("haij templates get %s", id)},
			},
		)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	if fallback != "" {
		fmt.Fprintf(stderr, "note: %s\n", safe(fallback))
	}
	// With --contact the body carries the contact's name and email, which
	// anyone can type into a public form: HTML escaping leaves an ESC as it
	// is, so the terminal gets the text through TerminalSafeText.
	if text {
		fmt.Fprintln(stdout, cmdutil.TerminalSafeText(p.Text))
	} else {
		fmt.Fprintln(stdout, cmdutil.TerminalSafeText(p.HTML))
	}
	return 0
}

func runCreate(c *client.Client, profileName string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	in := client.EmailTemplateCreateInput{}
	idempotencyKey := ""
	wait := false
	timeoutRaw := ""
	layoutRaw := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--name" && i+1 < len(args):
			in.Name = args[i+1]
			i++
		case strings.HasPrefix(a, "--name="):
			in.Name = strings.TrimPrefix(a, "--name=")
		case a == "--brief" && i+1 < len(args):
			in.Brief = args[i+1]
			i++
		case strings.HasPrefix(a, "--brief="):
			in.Brief = strings.TrimPrefix(a, "--brief=")
		case a == "--category" && i+1 < len(args):
			in.Category = args[i+1]
			i++
		case strings.HasPrefix(a, "--category="):
			in.Category = strings.TrimPrefix(a, "--category=")
		case a == "--locale" && i+1 < len(args):
			in.Locale = args[i+1]
			i++
		case strings.HasPrefix(a, "--locale="):
			in.Locale = strings.TrimPrefix(a, "--locale=")
		case a == "--form-id" && i+1 < len(args):
			in.FormID = args[i+1]
			i++
		case strings.HasPrefix(a, "--form-id="):
			in.FormID = strings.TrimPrefix(a, "--form-id=")
		case a == "--rating":
			in.Rating = true
		case a == "--use-company-layout" && i+1 < len(args):
			layoutRaw = args[i+1]
			i++
		case strings.HasPrefix(a, "--use-company-layout="):
			layoutRaw = strings.TrimPrefix(a, "--use-company-layout=")
		case a == "--idempotency-key" && i+1 < len(args):
			idempotencyKey = args[i+1]
			i++
		case strings.HasPrefix(a, "--idempotency-key="):
			idempotencyKey = strings.TrimPrefix(a, "--idempotency-key=")
		case a == "--wait":
			wait = true
		case a == "--timeout" && i+1 < len(args):
			timeoutRaw = args[i+1]
			i++
		case strings.HasPrefix(a, "--timeout="):
			timeoutRaw = strings.TrimPrefix(a, "--timeout=")
		}
	}

	if in.Name == "" {
		env := envelope.Failure("missing_name", "haij templates create requires --name <string>", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	if strings.TrimSpace(in.Brief) == "" {
		env := envelope.Failure("missing_brief", "haij templates create requires --brief <what the email should say>", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	// Unset sends nothing and haij's default applies (haij#2581); set, it
	// is part of the derived key, so =false and =true are two creates.
	switch layoutRaw {
	case "":
	case "true", "false":
		v := layoutRaw == "true"
		in.UseCompanyLayout = &v
	default:
		env := envelope.Failure("validation_failed", fmt.Sprintf("--use-company-layout=%q must be true or false", layoutRaw), nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	timeout := defaultWaitTimeout
	if timeoutRaw != "" {
		d, err := time.ParseDuration(timeoutRaw)
		if err != nil || d <= 0 {
			env := envelope.Failure("validation_failed", fmt.Sprintf("--timeout=%q is not a positive duration (e.g. 90s, 5m)", timeoutRaw), nil)
			return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
		}
		timeout = d
	}

	// The key is built from the fields the request sends, so a flag given
	// twice counts once, as the value the request carries (#105).
	var keyArgs []string
	for _, kv := range [][2]string{
		{"--name", in.Name}, {"--brief", in.Brief}, {"--category", in.Category},
		{"--locale", in.Locale}, {"--form-id", in.FormID},
	} {
		if kv[1] != "" {
			keyArgs = append(keyArgs, kv[0]+"="+kv[1])
		}
	}
	if in.Rating {
		keyArgs = append(keyArgs, "--rating")
	}
	if in.UseCompanyLayout != nil {
		keyArgs = append(keyArgs, fmt.Sprintf("--use-company-layout=%t", *in.UseCompanyLayout))
	}

	// Always keyed: a repeat of the same create (same profile, name,
	// brief, category, locale, form and rating) returns the first draft
	// and charges no AI credits.
	if idempotencyKey == "" {
		idempotencyKey = client.IdempotencyKey(profileName, "templates.create", keyArgs)
	}

	// A replay is flagged (#47): the draft it names may since have been
	// deleted.
	replay := &cmdutil.Replay{}
	t, created, err := c.CreateEmailTemplate(client.WithResponseInfo(context.Background(), &replay.Info), in, idempotencyKey)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	replay.Check = fmt.Sprintf("haij templates get %s", t.ID)

	if wait {
		return waitForGeneration(c, t, created, replay, timeout, stdout, stderr, jsonMode)
	}

	// data.warnings carries haij's create warnings (why a --rating block
	// will not be built, haij#2578) and, when a repeat create returns a
	// draft that has finished generating, its blocks checked like `get`
	// checks them.
	view := templatecheck.CreateView(t, created)
	warnings := view.Warnings
	summary := fmt.Sprintf("Draft template %s created; generation queued. Publish it in haij once generation.status is completed.", t.ID)
	if templatecheck.Finished(t) {
		summary = fmt.Sprintf("Draft template %s is generated. Review and publish it in haij.", t.ID)
	}
	if jsonMode {
		env := envelope.Success(view, summary+templatecheck.Summary(warnings), []envelope.Breadcrumb{
			{Action: "check generation", Cmd: fmt.Sprintf("haij templates get %s", t.ID)},
			{Action: "preview", Cmd: fmt.Sprintf("haij templates preview %s", t.ID)},
		})
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintln(stdout, summary)
	fmt.Fprintf(stdout, "Check it with: %s\n", cmdutil.NextCmd("haij templates get "+t.ID))
	templatecheck.Print(stderr, warnings)
	return 0
}

// waitForGeneration polls the template until its AI generation leaves
// pending/running or the timeout passes. Completed exits 0; failed and
// timed out exit 1 with the template as it last read.
func waitForGeneration(c *client.Client, t *client.EmailTemplate, created []client.EmailTemplateCreateWarning, replay *cmdutil.Replay, timeout time.Duration, stdout, stderr io.Writer, jsonMode bool) int {
	deadline := time.Now().Add(timeout)
	for inProgress(generationStatus(t)) {
		if !time.Now().Before(deadline) {
			env := envelope.Failure("generation_pending",
				fmt.Sprintf("Template %s is still generating after %s; check again with %s", t.ID, timeout, cmdutil.NextCmd("haij templates get "+t.ID)),
				failureDetails(t, generationStatus(t), created))
			env.Breadcrumbs = []envelope.Breadcrumb{{Action: "check generation", Cmd: fmt.Sprintf("haij templates get %s", t.ID)}}
			return emitWithCreateWarnings(env, created, stdout, stderr, jsonMode)
		}
		time.Sleep(pollInterval)
		next, err := c.GetEmailTemplate(context.Background(), t.ID)
		if err != nil {
			return emitError(err, stdout, stderr, jsonMode)
		}
		t = next
	}

	if status := generationStatus(t); status != "completed" {
		env := envelope.Failure("generation_failed",
			fmt.Sprintf("AI generation for template %s ended %s; retry it from the template in haij", t.ID, status),
			failureDetails(t, status, created))
		env.Breadcrumbs = []envelope.Breadcrumb{{Action: "inspect template", Cmd: fmt.Sprintf("haij templates get %s", t.ID)}}
		return emitWithCreateWarnings(env, created, stdout, stderr, jsonMode)
	}

	// A finished draft can still hold placeholders; they are warnings, not
	// a failure, so the exit code stays 0.
	view := templatecheck.CreateView(t, created)
	summary := fmt.Sprintf("Draft template %s is generated. Review and publish it in haij.", t.ID)
	if jsonMode {
		env := envelope.Success(view, summary+templatecheck.Summary(view.Warnings), []envelope.Breadcrumb{
			{Action: "preview", Cmd: fmt.Sprintf("haij templates preview %s", t.ID)},
		})
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintln(stdout, summary)
	fmt.Fprintf(stdout, "Preview it with: %s\n", cmdutil.NextCmd("haij templates preview "+t.ID))
	templatecheck.Print(stderr, view.Warnings)
	return 0
}

// failureDetails is the error.details of a --wait that did not end
// completed. haij answers the create's warnings with the 202 only, and
// `templates get` never shows them, so they ride along here when there
// are any.
func failureDetails(t *client.EmailTemplate, status string, created []client.EmailTemplateCreateWarning) map[string]any {
	details := map[string]any{"id": t.ID, "generation": map[string]string{"status": status}}
	if len(created) > 0 {
		details["warnings"] = created
	}
	return details
}

// emitWithCreateWarnings emits a --wait failure (exit 1); a person also
// sees the create's warnings as warning: lines on stderr.
func emitWithCreateWarnings(env envelope.Envelope, created []client.EmailTemplateCreateWarning, stdout, stderr io.Writer, jsonMode bool) int {
	if !jsonMode {
		templatecheck.Print(stderr, templatecheck.CreateView(nil, created).Warnings)
	}
	return cmdutil.Emit(env, stdout, stderr, jsonMode, 1)
}

// emitError is cmdutil.EmitClientError with what to do next for the
// AI-generation and validation answers the template endpoints give.
func emitError(err error, stdout, stderr io.Writer, jsonMode bool) int {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	retry := ""
	if apiErr.RetryAfter != "" {
		retry = fmt.Sprintf(" Retry after %ss.", apiErr.RetryAfter)
	}
	hint := ""
	switch {
	case apiErr.Status == 403 && strings.Contains(apiErr.Message, "contacts scope"):
		// preview --contact reads the contact's name and email.
		hint = " Use a key with the contacts scope to preview for a contact: create one in haij under Settings → API keys."
	}
	switch apiErr.Code {
	case "payment_required":
		hint = " The company is out of AI credits; top them up in haij."
	case "ai_unavailable":
		hint = " AI generation is off for now; try later or create the template in the app."
	case "ai_busy":
		hint = " Another AI request for this company is running." + retry
	case "rate_limit_exceeded":
		hint = " At most 5 template creations per minute." + retry
	case "invalid_state":
		// #66: the API edits drafts only.
		hint = " The API edits drafts only; publishing, archiving and editing a published template stay in haij."
	case "generation_in_progress":
		hint = " Wait until " + cmdutil.NextCmd("haij templates get") + " shows generation.status completed or failed." + retry
	}
	// A human sees each rejected field on its own line; --json keeps the
	// details object as the server sent it.
	if !jsonMode && apiErr.Status == 422 {
		for _, line := range cmdutil.FieldErrorLines(cmdutil.PickDetails(apiErr.Details)) {
			hint += "\n  " + line
		}
	}
	if hint == "" {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	e := *apiErr
	e.Message = strings.TrimSpace(apiErr.Message) + hint
	return cmdutil.EmitClientError(&e, stdout, stderr, jsonMode, nil)
}

func renderTemplate(out io.Writer, t *client.EmailTemplate) {
	fmt.Fprintf(out, "id:              %s\n", t.ID)
	fmt.Fprintf(out, "name:            %s\n", perLocale(t.Name))
	fmt.Fprintf(out, "subject:         %s\n", perLocale(t.Subject))
	fmt.Fprintf(out, "status:          %s\n", t.Status)
	fmt.Fprintf(out, "category:        %s\n", t.Category)
	fmt.Fprintf(out, "locales:         %s\n", strings.Join(t.Locales, ", "))
	fmt.Fprintf(out, "sendable_by_api: %v\n", t.SendableByAPI)
	fmt.Fprintf(out, "company_layout:  %v\n", t.UseCompanyLayout)
	fmt.Fprintf(out, "design:          %s\n", designLine(t.Design))
	fmt.Fprintf(out, "generation:      %s\n", generationStatus(t))
	fmt.Fprintf(out, "blocks:          %d\n", len(t.Blocks))
	for _, row := range BlockRows(t.Blocks) {
		fmt.Fprintln(out, row)
	}
	if t.Starter {
		fmt.Fprintln(out, "starter:         true (duplicate it in haij to use it)")
	}
}

// designLine renders a template's own design on one line: "follows the
// brand" when nothing is set, else its keys and values as compact JSON.
// An admin types these values, so the line goes through TerminalSafe.
func designLine(d map[string]any) string {
	if len(d) == 0 {
		return "(none set; follows the workspace brand)"
	}
	b, err := json.Marshal(d)
	if err != nil {
		return "-"
	}
	return safe(string(b))
}

func safe(s string) string { return cmdutil.TerminalSafe(s) }

func generationStatus(t *client.EmailTemplate) string {
	if t.Generation == nil || t.Generation.Status == "" {
		return "none"
	}
	return t.Generation.Status
}

func inProgress(status string) bool {
	return status == "pending" || status == "running"
}

// primary picks the text for the template's first authored locale, or
// the first non-empty one by locale code.
func primary(m map[string]string, locales []string) string {
	for _, l := range locales {
		if v := m[l]; v != "" {
			return v
		}
	}
	keys := sortedKeys(m)
	for _, k := range keys {
		if m[k] != "" {
			return m[k]
		}
	}
	return ""
}

// perLocale renders {"en": "Hi", "sv": "Hej"} as "en: Hi | sv: Hej".
func perLocale(m map[string]string) string {
	parts := []string{}
	for _, k := range sortedKeys(m) {
		if m[k] != "" {
			parts = append(parts, k+": "+m[k])
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, " | ")
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

const helpText = `haij templates — email templates

Subcommands:
  list      List templates (--status draft|published|archived, --category marketing|transactional|notification)
  get       Fetch a template; shows sendable_by_api, use_company_layout, its own design and
            the AI generation status, and warns about placeholder "#" links and form blocks
            with no form
  preview   Render one locale (--locale, default the template's own); --text for plain text;
            --contact <id> renders the contact.* and company.* tags for that contact, as a
            campaign would (needs the contacts scope)
  update    Change a draft: --name and --subject (in --locale, default the main language),
            --design '<json>' (merged; null removes a key), --use-company-layout true|false,
            --form-id <id> ("" unlinks the form)
  blocks add       Add a block to a draft: <id> --zone header|body|footer --type <type>
                   [--position N] [--locale L] [--content '<json>'] [--body-html H]
                   [--style '<json>'] [--idempotency-key K]; --parent-block-id <block_id>
                   [--column-index N] puts it inside a Columns block's column or a Dynamic
                   content block's variant (its place in variants, Otherwise last; default 0)
                   and in that block's zone, so --zone may be left out
  blocks update    Change a block: <id> <block_id> [--content '<json>'] [--body-html H]
                   [--style '<json>'] [--position N] [--locale L]; content and style merge,
                   null removes a key; --parent-block-id/--column-index move it inside
                   a block, --top-level out to its zone (without --position it goes last)
  blocks move      Move a block: <id> <block_id> --position N (0 is first; past the end,
                   last) and/or --parent-block-id B [--column-index N] or --top-level
  blocks remove    Delete a block, with any blocks inside it (Columns, Dynamic content)
  locales add      Add a language to a draft: <id> <locale>, copied from the main language;
                   translate it with update/blocks update --locale (removing one is in haij)
  create    Create a draft from a brief and queue its AI generation (--wait to poll until done);
            --form-id <id> links one of your forms, --rating asks for a Rating block linked to
            it (a warning says when haij cannot build one); --use-company-layout false keeps the
            company layout off (default: on when the workspace has one; update changes it
            on a draft)

Only a draft is edited: a published, archived or starter template answers
invalid_state (exit 1), and one the AI is still writing answers
generation_in_progress (exit 1; retry after the Retry-After seconds). A block's
content values are text (a number or true/false is stored as text; an object
or a list is refused, except Social links' links); a Text block's copy is
--body-html; a Columns block's column_count is 1, 2 or 3; only heading, text,
image, button, divider, spacer and merge_field blocks go inside a Columns or
Dynamic content block; a link (Button url,
Image src and link_url, Social links url) is http(s), mailto:, tel:, # or one
merge tag; a Rating or Form CTA block's form_id is one of your forms.

The API never publishes, sends or deletes a template: a person publishes it in haij.
`
