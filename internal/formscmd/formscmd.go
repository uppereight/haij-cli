// Package formscmd implements the `haij forms ...` subcommand family.
//
// Commands wired in this package:
//
//	haij forms list      [--cursor <id>] [--limit N] [--include-archived] [--json]
//	haij forms get       [<id>] [--json]
//	haij forms create    --title <t> [--description <d>] [--display-mode <m>]
//	                     [--save-progress-on-device[=true|false]] [--idempotency-key K | --no-idempotency] [--json]
//	haij forms publish   <id> [--idempotency-key K | --no-idempotency] [--json]
//	haij forms archive   <id> [--idempotency-key K | --no-idempotency] [--json]
//	haij forms restore   <id> [--idempotency-key K | --no-idempotency] [--json]
//	haij forms update    <id> [--locale L] [--title T] [--description D] [--display-mode M]
//	                     [--submit-button-label S] [--success-title S] [--success-message S]
//	                     [--back-button-label S] [--next-button-label S]
//	                     [--respondent-confirmation-message S] [--save-progress-button-label S]
//	                     [--save-progress-on-device[=true|false]] [--json]
//	haij forms fields    list|add|update|remove …  (fields.go)
//
// Network calls go through internal/client. JSON envelope rendering
// (spec 30 tests #6, #7, #8) plus breadcrumbs (#7) live here so the
// client stays content-type agnostic.
package formscmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/uppereight/haij-cli/internal/authcmd"
	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/entitle"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/profile"
)

// ClientFactory builds a *client.Client from a profile. The default
// builds a real network client; tests inject httptest-backed factories.
type ClientFactory func(p *profile.Profile, profileName string) *client.Client

// DefaultFactory creates a stock client.Client from the resolved profile.
func DefaultFactory(p *profile.Profile, profileName string) *client.Client {
	return client.New(client.Config{
		BaseURL:     p.BaseURL,
		Token:       p.Token,
		CompanyID:   p.CompanyID,
		ProfileName: profileName,
	})
}

// Run dispatches `haij forms <sub>` after profile resolution. globalProfileFlag
// carries the value of --profile parsed by the outer driver.
func Run(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer) int {
	return RunWith(args, globalProfileFlag, jsonMode, stdout, stderr, DefaultFactory)
}

// RunWith is the testable entry point. Tests pass a ClientFactory that
// returns an httptest-backed client.
func RunWith(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	// Pull --profile / --json out of args before subcommand dispatch.
	args, globalProfileFlag, jsonMode = stripCommonFlags(args, globalProfileFlag, jsonMode)

	if len(args) == 0 || cmdutil.IsHelpFlag(args[0]) {
		fmt.Fprint(stdout, helpText)
		return 0
	}

	// Pick the subcommand and honour --help before resolving the
	// profile, so neither needs a login or a network round-trip.
	var run func(c *client.Client, profileName string) int
	switch args[0] {
	case "list":
		run = func(c *client.Client, name string) int { return runList(c, name, args[1:], stdout, stderr, jsonMode) }
	case "get":
		run = func(c *client.Client, _ string) int { return runGet(c, args[1:], stdout, stderr, jsonMode) }
	case "create":
		run = func(c *client.Client, name string) int { return runCreate(c, name, args[1:], stdout, stderr, jsonMode) }
	case "publish":
		run = func(c *client.Client, name string) int {
			return runPublish(c, name, args[1:], stdout, stderr, jsonMode)
		}
	case "archive":
		run = func(c *client.Client, name string) int {
			return runArchive(c, name, args[1:], stdout, stderr, jsonMode)
		}
	case "restore":
		run = func(c *client.Client, name string) int {
			return runRestore(c, name, args[1:], stdout, stderr, jsonMode)
		}
	case "unpublish":
		run = func(c *client.Client, name string) int {
			return runUnpublish(c, args[1:], stdout, stderr, jsonMode)
		}
	case "delete":
		// Refused before the profile is even resolved: without --yes,
		// nothing reaches haij. --help is answered below.
		if !cmdutil.WantsHelp(args[1:]) {
			if exit, ok := checkDelete(args[1:], stdout, stderr, jsonMode); !ok {
				return exit
			}
		}
		run = func(c *client.Client, _ string) int { return runDelete(c, args[1:], stdout, stderr, jsonMode) }
	case "update":
		run = func(c *client.Client, _ string) int { return runUpdate(c, args[1:], stdout, stderr, jsonMode) }
	case "pages":
		if len(args) < 2 || cmdutil.IsHelpFlag(args[1]) {
			fmt.Fprint(stdout, pagesHelpText)
			return 0
		}
		sub, rest := args[1], args[2:]
		switch sub {
		case "list":
			run = func(c *client.Client, _ string) int { return runPagesList(c, rest, stdout, stderr, jsonMode) }
		case "add":
			run = func(c *client.Client, _ string) int { return runPagesAdd(c, rest, stdout, stderr, jsonMode) }
		case "update":
			run = func(c *client.Client, _ string) int { return runPagesUpdate(c, rest, stdout, stderr, jsonMode) }
		case "remove":
			run = func(c *client.Client, _ string) int { return runPagesRemove(c, rest, stdout, stderr, jsonMode) }
		default:
			fmt.Fprintf(stderr, "haij forms pages: unknown subcommand %q\n", sub)
			return 2
		}
		if cmdutil.WantsHelp(rest) {
			fmt.Fprint(stdout, pagesHelpText)
			return 0
		}
	case "fields":
		if len(args) < 2 || cmdutil.IsHelpFlag(args[1]) {
			fmt.Fprint(stdout, fieldsHelpText)
			return 0
		}
		sub, rest := args[1], args[2:]
		switch sub {
		case "list":
			run = func(c *client.Client, _ string) int { return runFieldsList(c, rest, stdout, stderr, jsonMode) }
		case "add":
			run = func(c *client.Client, _ string) int { return runFieldsAdd(c, rest, stdout, stderr, jsonMode) }
		case "update":
			run = func(c *client.Client, _ string) int { return runFieldsUpdate(c, rest, stdout, stderr, jsonMode) }
		case "remove":
			run = func(c *client.Client, _ string) int { return runFieldsRemove(c, rest, stdout, stderr, jsonMode) }
		default:
			fmt.Fprintf(stderr, "haij forms fields: unknown subcommand %q\n", sub)
			return 2
		}
		if cmdutil.WantsHelp(rest) {
			fmt.Fprint(stdout, fieldsHelpText)
			return 0
		}
	default:
		fmt.Fprintf(stderr, "haij forms: unknown subcommand %q\n", args[0])
		return 2
	}
	if cmdutil.WantsHelp(args[1:]) {
		fmt.Fprint(stdout, helpText)
		return 0
	}

	p, cfg, res, err := profile.LoadAndResolve(profile.ResolveOptions{
		Flag: globalProfileFlag,
		Env:  os.Getenv("HAIJ_PROFILE"),
	})
	if err != nil {
		return authcmd.EmitProfileError(err, stdout, stderr, jsonMode)
	}
	if !p.Authenticated() {
		env := envelope.Failure(
			"profile_not_authenticated",
			fmt.Sprintf("profile %q has no token; run `haij auth login --profile %s`", res.Name, res.Name),
			map[string]string{"profile": res.Name},
		)
		env.Breadcrumbs = []envelope.Breadcrumb{
			{Action: "login", Cmd: fmt.Sprintf("haij auth login --profile %s --api-key <token>", res.Name)},
		}
		return emit(env, stdout, stderr, jsonMode, 1)
	}

	c := factory(p, res.Name)

	// 24h cached entitlement re-check (spec 30 tests #14, #15). This
	// runs BEFORE the actual command call so plan_not_entitled / fail-
	// open warnings precede the data round-trip.
	if exit, ok := preflightEntitlements(c, cfg, res.Name, stdout, stderr, jsonMode); !ok {
		return exit
	}

	return run(c, res.Name)
}

// preflightEntitlements runs the 24h-cached entitlement re-check for
// the active profile. Returns (exitCode, ok). When ok is false, the
// outer dispatcher must return exitCode immediately — Refresh has
// already emitted the appropriate envelope to stdout/stderr.
//
// Test affordances:
//
//   - HAIJ_SKIP_ENTITLEMENT_CHECK=1 short-circuits the check (used by
//     unit tests that don't care about the gate).
func preflightEntitlements(c *client.Client, cfg *profile.Config, name string, stdout, stderr io.Writer, jsonMode bool) (int, bool) {
	if os.Getenv("HAIJ_SKIP_ENTITLEMENT_CHECK") == "1" {
		return 0, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := entitle.Refresh(ctx, c, cfg, name, profile.Save, stderr)
	if err == nil {
		return 0, true
	}
	var notEntitled *entitle.PlanNotEntitledError
	if errors.As(err, &notEntitled) {
		env := entitle.PlanNotEntitledEnvelope(notEntitled)
		return emit(env, stdout, stderr, jsonMode, 3), false
	}
	// No cached snapshot AND fetch failed — treat as a fatal network
	// error so the operator sees the underlying cause.
	env := envelope.Failure("entitlement_check_failed", err.Error(), nil)
	env.Breadcrumbs = []envelope.Breadcrumb{
		{Action: "diagnose", Cmd: "haij doctor"},
		{Action: "log in again", Cmd: "haij auth login --api-key <token>"},
	}
	return emit(env, stdout, stderr, jsonMode, 1), false
}

// stripCommonFlags pulls --profile / --json (and -h/--help) out of
// args. Returns (remaining args, profile, jsonMode).
func stripCommonFlags(args []string, profileFlag string, jsonMode bool) ([]string, string, bool) {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--profile":
			if i+1 < len(args) {
				profileFlag = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--profile="):
			profileFlag = strings.TrimPrefix(a, "--profile=")
		case a == "--json":
			jsonMode = true
		default:
			out = append(out, a)
		}
	}
	return out, profileFlag, jsonMode
}

// runList implements `haij forms list [--limit N] [--cursor X] [--include-archived]`.
// Spec 30 test #6 (envelope shape) and #18 (cursor pagination).
func runList(c *client.Client, profileName string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	opts := client.ListFormsOptions{}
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
		case a == "--include-archived":
			opts.IncludeArchived = true
		}
	}

	page, err := c.ListForms(context.Background(), opts)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}

	if jsonMode {
		crumbs := []envelope.Breadcrumb{}
		if page.HasMore {
			crumbs = append(crumbs, envelope.Breadcrumb{
				Action: "next page",
				Cmd:    fmt.Sprintf("haij forms list --cursor %s%s", page.NextCursor, limitFlag(opts.Limit)),
			})
		}
		crumbs = append(crumbs,
			envelope.Breadcrumb{Action: "create form", Cmd: "haij forms create --title <title>"},
			envelope.Breadcrumb{Action: "list MCP tools", Cmd: "haij mcp tools --json"},
		)
		env := cmdutil.ListSuccess(page.Data, page.HasMore, page.NextCursor,
			fmt.Sprintf("Listed %d form%s", len(page.Data), pluralS(len(page.Data))),
			crumbs)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	renderFormsTable(stdout, page.Data)
	if page.HasMore {
		fmt.Fprintf(stdout, "\nMore forms available — pass --cursor %s to continue.\n", page.NextCursor)
	}
	return 0
}

// runGet handles `haij forms get [<id>]`. The id may be elided when
// the cwd has a .haij/project.json with a default_form_id.
func runGet(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := cmdutil.IDArg(args)
	source := "argument"
	if id == "" {
		if d, err := readDefaultFormID(); err == nil && d != "" {
			id = d
			source = "project_file"
		}
	}
	if id == "" {
		env := envelope.Failure(
			"missing_form_id",
			"no form id supplied and .haij/project.json has no default_form_id",
			nil,
		)
		env.Breadcrumbs = []envelope.Breadcrumb{
			{Action: "link cwd to a form", Cmd: "haij link --default-form-id <uuid>"},
			{Action: "list forms", Cmd: "haij forms list"},
		}
		return emit(env, stdout, stderr, jsonMode, 2)
	}

	form, err := c.GetForm(context.Background(), id)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}

	if jsonMode {
		env := envelope.Success(
			form,
			fmt.Sprintf("Form %s (%s)", form.ID, form.Status),
			[]envelope.Breadcrumb{
				{Action: "publish", Cmd: fmt.Sprintf("haij forms publish %s", form.ID)},
				{Action: "archive", Cmd: fmt.Sprintf("haij forms archive %s", form.ID)},
			},
		)
		_ = source // surfaced via envelope summary already
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	renderFormDetail(stdout, form)
	return 0
}

// runCreate posts a new form.
//
// Spec 30 tests:
//   - #7 (breadcrumbs include `haij forms publish <id>` with concrete id)
//   - #19 (data is the created form)
//   - #22 (deterministic Idempotency-Key from --title/--description)
//   - #8 (server validation_failed maps into error.code)
func runCreate(c *client.Client, profileName string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	in := client.FormCreateInput{}
	idempotencyKey := ""
	noIdempotency := false
	rawArgs := []string{} // canonicalized for deterministic key

	args, saveProgress, errMsg := takeOptionalBool(args, "--save-progress-on-device=")
	if errMsg != "" {
		return emit(envelope.Failure("validation_failed", errMsg, nil), stdout, stderr, jsonMode, 2)
	}
	if saveProgress != nil {
		in.SaveProgressOnDevice = saveProgress
		rawArgs = append(rawArgs, fmt.Sprintf("--save-progress-on-device=%t", *saveProgress))
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--title" && i+1 < len(args):
			in.Title = args[i+1]
			rawArgs = append(rawArgs, "--title="+args[i+1])
			i++
		case strings.HasPrefix(a, "--title="):
			in.Title = strings.TrimPrefix(a, "--title=")
			rawArgs = append(rawArgs, a)
		case a == "--description" && i+1 < len(args):
			in.Description = args[i+1]
			rawArgs = append(rawArgs, "--description="+args[i+1])
			i++
		case strings.HasPrefix(a, "--description="):
			in.Description = strings.TrimPrefix(a, "--description=")
			rawArgs = append(rawArgs, a)
		case a == "--display-mode" && i+1 < len(args):
			in.DisplayMode = args[i+1]
			rawArgs = append(rawArgs, "--display-mode="+args[i+1])
			i++
		case strings.HasPrefix(a, "--display-mode="):
			in.DisplayMode = strings.TrimPrefix(a, "--display-mode=")
			rawArgs = append(rawArgs, a)
		case a == "--idempotency-key" && i+1 < len(args):
			idempotencyKey = args[i+1]
			i++
		case strings.HasPrefix(a, "--idempotency-key="):
			idempotencyKey = strings.TrimPrefix(a, "--idempotency-key=")
		case a == "--no-idempotency":
			noIdempotency = true
		}
	}

	if in.Title == "" {
		env := envelope.Failure(
			"missing_title",
			"haij forms create requires --title <string>",
			nil,
		)
		return emit(env, stdout, stderr, jsonMode, 2)
	}
	if in.DisplayMode != "" {
		if code := checkDisplayMode(in.DisplayMode, stdout, stderr, jsonMode); code != 0 {
			return code
		}
	}

	// Auto-generate Idempotency-Key unless explicitly disabled (#22): a
	// rerun within 24 hours returns the first form instead of a second
	// one. That answer is a replay, flagged as one (#47): the form it
	// names may since have been archived or deleted.
	if idempotencyKey == "" && !noIdempotency {
		idempotencyKey = client.IdempotencyKey(profileName, "forms.create", rawArgs)
	}

	again := "haij forms create --title " + cmdutil.ShellQuote(in.Title)
	if in.Description != "" {
		again += " --description " + cmdutil.ShellQuote(in.Description)
	}
	if in.DisplayMode != "" {
		again += " --display-mode " + cmdutil.ShellQuote(in.DisplayMode)
	}
	if in.SaveProgressOnDevice != nil {
		again += fmt.Sprintf(" --save-progress-on-device=%t", *in.SaveProgressOnDevice)
	}
	replay := &cmdutil.Replay{Again: again + " --no-idempotency"}
	form, err := c.CreateForm(client.WithResponseInfo(context.Background(), &replay.Info), in, idempotencyKey)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode,
			envelope.Breadcrumb{Action: "fix payload and retry", Cmd: "haij forms create --title <non-empty>"})
	}
	replay.Check = fmt.Sprintf("haij forms get %s", form.ID)

	if jsonMode {
		env := envelope.Success(
			form,
			fmt.Sprintf("Created form %s (%s)", form.ID, form.Status),
			[]envelope.Breadcrumb{
				{Action: "publish", Cmd: fmt.Sprintf("haij forms publish %s", form.ID)},
				{Action: "fetch", Cmd: fmt.Sprintf("haij forms get %s", form.ID)},
				{Action: "list entries", Cmd: fmt.Sprintf("haij entries list --form-id %s", form.ID)},
			},
		)
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintf(stdout, "Created form %s — \"%s\" (status=%s)\n", form.ID, form.Title, form.Status)
	fmt.Fprintf(stdout, "Next: haij forms publish %s\n", form.ID)
	return 0
}

// runPublish flips a draft form to published.
func runPublish(c *client.Client, profileName string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id, idempotencyKey := parseTransitionArgs(args)
	if id == "" {
		env := envelope.Failure(
			"missing_form_id",
			"haij forms publish requires <form_id>",
			nil,
		)
		return emit(env, stdout, stderr, jsonMode, 2)
	}
	// No derived Idempotency-Key (#47): a key made from the form id alone
	// replayed an earlier publish for 24 hours, so after a state change in
	// between the command reported success and did nothing. Only an
	// explicit --idempotency-key is sent.
	replay := &cmdutil.Replay{
		Check: fmt.Sprintf("haij forms get %s", id),
		Again: fmt.Sprintf("haij forms publish %s", id),
	}
	form, err := c.PublishForm(client.WithResponseInfo(context.Background(), &replay.Info), id, idempotencyKey)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}

	summary := fmt.Sprintf("Published form %s", form.ID)
	if form.WidgetURL != nil {
		summary += "; its public link is " + *form.WidgetURL
	}
	if jsonMode {
		env := envelope.Success(
			form,
			summary,
			[]envelope.Breadcrumb{
				{Action: "fetch", Cmd: fmt.Sprintf("haij forms get %s", form.ID)},
				{Action: "list entries", Cmd: fmt.Sprintf("haij entries list --form-id %s", form.ID)},
				{Action: "archive when done", Cmd: fmt.Sprintf("haij forms archive %s", form.ID)},
			},
		)
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintf(stdout, "Published form %s (status=%s, published_at=%s)\n", form.ID, form.Status, form.PublishedAt)
	if form.WidgetURL != nil {
		fmt.Fprintf(stdout, "link: %s\n", *form.WidgetURL)
	}
	return 0
}

// runArchive moves a form to archived state.
func runArchive(c *client.Client, profileName string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id, idempotencyKey := parseTransitionArgs(args)
	if id == "" {
		env := envelope.Failure(
			"missing_form_id",
			"haij forms archive requires <form_id>",
			nil,
		)
		return emit(env, stdout, stderr, jsonMode, 2)
	}
	// No derived Idempotency-Key (#47): a key made from the form id alone
	// replayed an earlier archive for 24 hours, so after a state change in
	// between the command reported success and did nothing. Only an
	// explicit --idempotency-key is sent.
	replay := &cmdutil.Replay{
		Check: fmt.Sprintf("haij forms get %s", id),
		Again: fmt.Sprintf("haij forms archive %s", id),
	}
	form, err := c.ArchiveForm(client.WithResponseInfo(context.Background(), &replay.Info), id, idempotencyKey)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}

	if jsonMode {
		env := envelope.Success(
			form,
			fmt.Sprintf("Archived form %s", form.ID),
			[]envelope.Breadcrumb{
				{Action: "list active forms", Cmd: "haij forms list"},
				{Action: "include archived in list", Cmd: "haij forms list --include-archived"},
				{Action: "restore", Cmd: fmt.Sprintf("haij forms restore %s", form.ID)},
			},
		)
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintf(stdout, "Archived form %s (status=%s)\n", form.ID, form.Status)
	return 0
}

// deleteWarning says what `forms delete` removes, from haij's spec.
const deleteWarning = "This deletes the form for good, with its fields, sections, conditions, entries and their uploaded files, " +
	"exports, statistics and embed settings; it cannot be undone. Workflows and email templates that used it are kept"

// deleteArgs reads `forms delete`: the form id (positional or --id),
// --yes and --idempotency-key. Unlike get it never falls back to the
// project's default form.
func deleteArgs(args []string) (id, idempotencyKey string, yes bool) {
	var rest []string
	for _, a := range args {
		if a == "--yes" {
			yes = true
			continue
		}
		rest = append(rest, a)
	}
	id, idempotencyKey = parseTransitionArgs(rest)
	return id, idempotencyKey, yes
}

// checkDelete refuses a delete with no form id or no --yes, before any
// request (#52).
func checkDelete(args []string, stdout, stderr io.Writer, jsonMode bool) (int, bool) {
	id, _, yes := deleteArgs(args)
	switch {
	case id == "":
		return emit(envelope.Failure("missing_form_id", "haij forms delete requires <form_id> and --yes", nil), stdout, stderr, jsonMode, 2), false
	case !yes:
		env := envelope.Failure("confirmation_required",
			fmt.Sprintf("haij forms delete %s needs --yes. %s. To keep it recoverable, archive it instead.", id, deleteWarning),
			map[string]string{"form_id": id})
		env.Breadcrumbs = []envelope.Breadcrumb{
			{Action: "check the form first", Cmd: fmt.Sprintf("haij forms get %s", id)},
			{Action: "archive it (recoverable)", Cmd: fmt.Sprintf("haij forms archive %s", id)},
			{Action: "delete it for good", Cmd: fmt.Sprintf("haij forms delete %s --yes", id)},
		}
		return emit(env, stdout, stderr, jsonMode, 2), false
	}
	return 0, true
}

// runDelete implements `haij forms delete <id> --yes` (#52): POST on
// the deletion resource removes the form for good (haij#2586). No
// derived Idempotency-Key, as for every state change (#47); a second
// run answers 404 not_found.
func runDelete(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id, idempotencyKey, _ := deleteArgs(args)
	replay := &cmdutil.Replay{Check: fmt.Sprintf("haij forms get %s", id)}
	del, err := c.DeleteForm(client.WithResponseInfo(context.Background(), &replay.Info), id, idempotencyKey)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	if del.ID == "" {
		del.ID = id
	}
	summary := fmt.Sprintf("Deleted form %s for good", del.ID)
	if jsonMode {
		env := envelope.Success(del, summary, []envelope.Breadcrumb{
			{Action: "list forms", Cmd: "haij forms list"},
		})
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintln(stdout, summary)
	return 0
}

// runRestore implements `haij forms restore <id>`: DELETE on the
// archival resource moves an archived form back to draft.
func runRestore(c *client.Client, profileName string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id, idempotencyKey := parseTransitionArgs(args)
	if id == "" {
		env := envelope.Failure(
			"missing_form_id",
			"haij forms restore requires <form_id>",
			nil,
		)
		return emit(env, stdout, stderr, jsonMode, 2)
	}
	// No derived Idempotency-Key (#47): a key made from the form id alone
	// replayed an earlier restore for 24 hours, so after a state change in
	// between the command reported success and did nothing. Only an
	// explicit --idempotency-key is sent.
	replay := &cmdutil.Replay{
		Check: fmt.Sprintf("haij forms get %s", id),
		Again: fmt.Sprintf("haij forms restore %s", id),
	}
	form, err := c.RestoreForm(client.WithResponseInfo(context.Background(), &replay.Info), id, idempotencyKey)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}

	if jsonMode {
		env := envelope.Success(
			form,
			fmt.Sprintf("Restored form %s", form.ID),
			[]envelope.Breadcrumb{
				{Action: "view form", Cmd: fmt.Sprintf("haij forms get %s", form.ID)},
				{Action: "publish", Cmd: fmt.Sprintf("haij forms publish %s", form.ID)},
			},
		)
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintf(stdout, "Restored form %s (status=%s)\n", form.ID, form.Status)
	return 0
}

// runUnpublish implements `haij forms unpublish <id>` (#52): DELETE on the
// publication resource moves a published form back to draft and its
// public link stops answering. No Idempotency-Key (#47): every run
// reaches haij, and the status printed is the one haij answered.
func runUnpublish(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id, _ := parseTransitionArgs(args)
	if id == "" {
		return emit(envelope.Failure("missing_form_id", "haij forms unpublish requires <form_id>", nil), stdout, stderr, jsonMode, 2)
	}
	form, err := c.UnpublishForm(context.Background(), id)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Form %s is %s; its public link no longer answers", form.ID, form.Status)
	if form.Status == "published" {
		summary = fmt.Sprintf("Form %s is still published", form.ID)
	}
	if jsonMode {
		env := envelope.Success(form, summary, []envelope.Breadcrumb{
			{Action: "view form", Cmd: fmt.Sprintf("haij forms get %s", form.ID)},
			{Action: "publish again", Cmd: fmt.Sprintf("haij forms publish %s", form.ID)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "Unpublished form %s (status=%s)\n", form.ID, form.Status)
	return 0
}

// parseTransitionArgs extracts <id> and --idempotency-key from publish /
// archive / restore argument lists. --no-idempotency is still accepted
// and changes nothing: these commands derive no key since #47.
func parseTransitionArgs(args []string) (id, idempotencyKey string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--idempotency-key" && i+1 < len(args):
			idempotencyKey = args[i+1]
			i++
		case strings.HasPrefix(a, "--idempotency-key="):
			idempotencyKey = strings.TrimPrefix(a, "--idempotency-key=")
		case a == "--no-idempotency":
		case a == "--id" && i+1 < len(args):
			id = args[i+1]
			i++
		case strings.HasPrefix(a, "--id="):
			id = strings.TrimPrefix(a, "--id=")
		case !strings.HasPrefix(a, "--") && id == "":
			id = a
		}
	}
	return id, idempotencyKey
}

// runUpdate patches a form's title, description or display mode. Status
// changes go through publish, archive and restore.
func runUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := ""
	in := client.FormUpdateInput{}
	set := func(dst **string, v string) { *dst = &v }
	args, saveProgress, errMsg := takeOptionalBool(args, "--save-progress-on-device=")
	if errMsg != "" {
		return emit(envelope.Failure("validation_failed", errMsg, nil), stdout, stderr, jsonMode, 2)
	}
	in.SaveProgressOnDevice = saveProgress
	var locale *string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--title" && i+1 < len(args):
			set(&in.Title, args[i+1])
			i++
		case strings.HasPrefix(a, "--title="):
			set(&in.Title, strings.TrimPrefix(a, "--title="))
		case a == "--description" && i+1 < len(args):
			set(&in.Description, args[i+1])
			i++
		case strings.HasPrefix(a, "--description="):
			set(&in.Description, strings.TrimPrefix(a, "--description="))
		case a == "--display-mode" && i+1 < len(args):
			set(&in.DisplayMode, args[i+1])
			i++
		case strings.HasPrefix(a, "--display-mode="):
			set(&in.DisplayMode, strings.TrimPrefix(a, "--display-mode="))
		case a == "--locale" && i+1 < len(args):
			set(&locale, args[i+1])
			i++
		case strings.HasPrefix(a, "--locale="):
			set(&locale, strings.TrimPrefix(a, "--locale="))
		case a == "--submit-button-label" && i+1 < len(args):
			set(&in.SubmitButtonLabel, args[i+1])
			i++
		case strings.HasPrefix(a, "--submit-button-label="):
			set(&in.SubmitButtonLabel, strings.TrimPrefix(a, "--submit-button-label="))
		case a == "--success-title" && i+1 < len(args):
			set(&in.SuccessTitle, args[i+1])
			i++
		case strings.HasPrefix(a, "--success-title="):
			set(&in.SuccessTitle, strings.TrimPrefix(a, "--success-title="))
		case a == "--success-message" && i+1 < len(args):
			set(&in.SuccessMessage, args[i+1])
			i++
		case strings.HasPrefix(a, "--success-message="):
			set(&in.SuccessMessage, strings.TrimPrefix(a, "--success-message="))
		case a == "--back-button-label" && i+1 < len(args):
			set(&in.BackButtonLabel, args[i+1])
			i++
		case strings.HasPrefix(a, "--back-button-label="):
			set(&in.BackButtonLabel, strings.TrimPrefix(a, "--back-button-label="))
		case a == "--next-button-label" && i+1 < len(args):
			set(&in.NextButtonLabel, args[i+1])
			i++
		case strings.HasPrefix(a, "--next-button-label="):
			set(&in.NextButtonLabel, strings.TrimPrefix(a, "--next-button-label="))
		case a == "--respondent-confirmation-message" && i+1 < len(args):
			set(&in.RespondentConfirmationMessage, args[i+1])
			i++
		case strings.HasPrefix(a, "--respondent-confirmation-message="):
			set(&in.RespondentConfirmationMessage, strings.TrimPrefix(a, "--respondent-confirmation-message="))
		case a == "--save-progress-button-label" && i+1 < len(args):
			set(&in.SaveProgressButtonLabel, args[i+1])
			i++
		case strings.HasPrefix(a, "--save-progress-button-label="):
			set(&in.SaveProgressButtonLabel, strings.TrimPrefix(a, "--save-progress-button-label="))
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
		return emit(envelope.Failure("missing_form_id", "haij forms update requires <form_id>", nil), stdout, stderr, jsonMode, 2)
	}
	// --locale names one of the form's languages (haij#2568); a blank one
	// is not "the default language", so it is refused rather than dropped.
	if locale != nil {
		if strings.TrimSpace(*locale) == "" {
			return emit(envelope.Failure("validation_failed", "--locale needs one of the form's languages (haij forms get <id> lists them)", nil), stdout, stderr, jsonMode, 2)
		}
		in.Locale = *locale
	}
	if in.Title == nil && in.Description == nil && in.DisplayMode == nil && in.SaveProgressOnDevice == nil && !formTextsSet(in) {
		return emit(envelope.Failure("nothing_to_update", "haij forms update needs --title, --description, another text (--submit-button-label, …), --display-mode or --save-progress-on-device[=false]", nil), stdout, stderr, jsonMode, 2)
	}
	if in.DisplayMode != nil {
		if code := checkDisplayMode(*in.DisplayMode, stdout, stderr, jsonMode); code != 0 {
			return code
		}
	}
	saved, err := c.UpdateForm(context.Background(), id, in)
	if err != nil {
		return emitFieldErrors(err, stdout, stderr, jsonMode)
	}
	// haij's warnings (e.g. fields_not_on_a_page) go into data.warnings
	// and the summary with --json, and onto stderr for a person (#110).
	summary := fmt.Sprintf("Updated form %s", saved.ID)
	if jsonMode {
		crumbs := []envelope.Breadcrumb{
			{Action: "list fields", Cmd: fmt.Sprintf("haij forms fields list --form-id %s", saved.ID)},
		}
		for _, w := range saved.Warnings {
			summary += "; warning: " + w.Message
			// No id of w.FieldIDs goes into the command: one may be inside
			// a columns or repeater field, which takes no page of its own
			// (422), and this answer does not say which are.
			if w.Code == "fields_not_on_a_page" {
				crumbs = append(crumbs, envelope.Breadcrumb{
					Action: "put a top-level field on a section (for a field inside a columns or repeater field, its container: parent_field_id in the field list)",
					Cmd:    fmt.Sprintf("haij forms fields update <field_id> --form-id %s --page-id <page_id>", saved.ID)})
			}
		}
		b, _ := envelope.Render(envelope.Success(saved, summary, crumbs))
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	for _, w := range saved.Warnings {
		fmt.Fprintf(stderr, "warning: %s (%s)\n", cmdutil.TerminalSafe(w.Message), cmdutil.TerminalSafe(w.Code))
		if len(w.FieldIDs) > 0 {
			fmt.Fprintf(stderr, "  field_ids: %s\n", cmdutil.TerminalSafe(strings.Join(w.FieldIDs, ", ")))
		}
	}
	fmt.Fprintln(stdout, summary)
	renderFormDetail(stdout, &saved.Form)
	return 0
}

// emitFieldErrors is emitClientError with a 422's rejected fields on
// their own lines for a human; --json keeps error.details as sent.
func emitFieldErrors(err error, stdout, stderr io.Writer, jsonMode bool) int {
	var apiErr *client.APIError
	if jsonMode || !errors.As(err, &apiErr) || apiErr.Status != 422 {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	lines := cmdutil.FieldErrorLines(pickDetails(apiErr.Details))
	if len(lines) == 0 {
		return emitClientError(err, stdout, stderr, jsonMode)
	}
	e := *apiErr
	e.Message = strings.TrimSpace(apiErr.Message) + "\n  " + strings.Join(lines, "\n  ")
	return emitClientError(&e, stdout, stderr, jsonMode)
}

// readDefaultFormID parses ./.haij/project.json from cwd (or
// $HAIJ_CWD) and returns default_form_id, if present.
func readDefaultFormID() (string, error) {
	cwd := os.Getenv("HAIJ_CWD")
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	body, err := os.ReadFile(filepath.Join(cwd, ".haij", "project.json"))
	if err != nil {
		return "", err
	}
	var doc struct {
		DefaultFormID string `json:"default_form_id"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", err
	}
	return doc.DefaultFormID, nil
}

// emit renders env in either JSON envelope or human form, then exits.
func emit(env envelope.Envelope, stdout, stderr io.Writer, jsonMode bool, exit int) int {
	if jsonMode {
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return exit
	}
	if env.OK {
		fmt.Fprintln(stdout, env.Summary)
	} else {
		fmt.Fprintf(stderr, "haij: %s\n", env.Error.Message)
	}
	return exit
}

// emitClientError maps a *client.APIError or generic error into the
// basecamp envelope and picks an exit code per spec test #8. retry is the
// command's own next step after a 422; without one a 422 has none (#129).
func emitClientError(err error, stdout, stderr io.Writer, jsonMode bool, retry ...envelope.Breadcrumb) int {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		details := pickDetails(apiErr.Details)
		env := envelope.Failure(apiErr.Code, apiErr.Message, details)
		env.Breadcrumbs = breadcrumbsForError(apiErr, retry)
		exit := exitForStatus(apiErr.Status)
		return emit(env, stdout, stderr, jsonMode, exit)
	}
	env := envelope.Failure("network_error", err.Error(), nil)
	env.Breadcrumbs = []envelope.Breadcrumb{
		{Action: "diagnose", Cmd: "haij doctor"},
	}
	return emit(env, stdout, stderr, jsonMode, 1)
}

// pickDetails decodes the raw JSON details into a structured value
// (map or array) so the envelope renders them inline rather than
// double-quoting the bytes.
func pickDetails(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err == nil {
		return v
	}
	return string(raw)
}

// inAppCode reports whether code says that a person makes the change in
// haij, on the page in error.details.url: neither the key's scopes nor
// the plan is the problem (#113).
func inAppCode(code string) bool {
	switch code {
	case "confirm_in_app", "publish_in_app", "switch_on_in_app":
		return true
	}
	return false
}

// breadcrumbsForError picks the next steps by haij's error code and
// status. It does not know which command failed, so a 422 gets retry,
// what that command passed to emitClientError, and nothing else (#129).
func breadcrumbsForError(e *client.APIError, retry []envelope.Breadcrumb) []envelope.Breadcrumb {
	switch {
	case inAppCode(e.Code):
		// The message ends with the page; a missing scope is a 403 too,
		// with the code forbidden.
		return nil
	case e.Code == "payment_required":
		return []envelope.Breadcrumb{
			{Action: "list forms", Cmd: "haij forms list"},
		}
	case e.Status == 401, e.Code == "unauthorized":
		return []envelope.Breadcrumb{
			{Action: "log in", Cmd: "haij auth login --api-key <token>"},
			{Action: "diagnose", Cmd: "haij doctor"},
		}
	case e.Status == 403, e.Code == "forbidden":
		return []envelope.Breadcrumb{
			{Action: "check entitlements", Cmd: "haij doctor"},
			{Action: "review API key scopes", Cmd: "haij apikeys list --json"},
		}
	case e.Status == 422, e.Code == "validation_failed":
		return retry
	case e.IsNotFound():
		return []envelope.Breadcrumb{
			{Action: "list forms", Cmd: "haij forms list"},
		}
	default:
		return []envelope.Breadcrumb{
			{Action: "diagnose", Cmd: "haij doctor"},
		}
	}
}

// exitForStatus picks a process exit code from the HTTP status. The
// CLI binary signal is per spec test #8: "Exit code is non-zero (>= 1)".
func exitForStatus(status int) int {
	switch {
	case status == 401:
		return 4
	case status == 403:
		return 3
	case status == 404:
		return 5
	default:
		return 1
	}
}

// displayModes are the values haij takes for a form's display_mode
// (FormCreateRequest / FormUpdateRequest in its openapi.yaml), the same
// list the catalogue gives --display-mode on create and update (#50).
var displayModes = []string{"all_on_page", "one_per_page", "hybrid"}

// formTextsSet reports whether update sets any form text besides title
// and description.
func formTextsSet(in client.FormUpdateInput) bool {
	return in.SubmitButtonLabel != nil || in.SuccessTitle != nil || in.SuccessMessage != nil ||
		in.BackButtonLabel != nil || in.NextButtonLabel != nil || in.RespondentConfirmationMessage != nil ||
		in.SaveProgressButtonLabel != nil
}

// renderTranslations prints each language's own texts (haij#2568), in
// keys' order, one line each made terminal-safe (an admin types them).
func renderTranslations(out io.Writer, indent string, tr map[string]map[string]string, keys []string) {
	locales := make([]string, 0, len(tr))
	for l := range tr {
		locales = append(locales, l)
	}
	sort.Strings(locales)
	for _, l := range locales {
		texts := tr[l]
		first := true
		for _, k := range keys {
			v, ok := texts[k]
			if !ok {
				continue
			}
			head := indent + strings.Repeat(" ", 4)
			if first {
				head = indent + fmt.Sprintf("%-4s", cmdutil.TerminalSafe(l))
				first = false
			}
			fmt.Fprintf(out, "%s%s: %s\n", head, k, cmdutil.TerminalSafe(v))
		}
	}
}

// takeOptionalBool removes a boolean flag from args, given as its "--x="
// literal: a bare --x means true, and --x true|false or --x=true|false
// sets it either way (#70: --save-progress-on-device). nil when absent,
// so nothing is sent and the stored value stays. A --x followed by
// anything else is still true, and that word is left for the caller.
func takeOptionalBool(args []string, flagEq string) ([]string, *bool, string) {
	name := strings.TrimSuffix(flagEq, "=")
	var rest []string
	var val *bool
	errMsg := ""
	set := func(v string) {
		switch v {
		case "true", "false":
			b := v == "true"
			val = &b
		default:
			errMsg = fmt.Sprintf("%s=%q must be true or false", name, v)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == name && i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false"):
			set(args[i+1])
			i++
		case a == name:
			set("true")
		case strings.HasPrefix(a, flagEq):
			set(strings.TrimPrefix(a, flagEq))
		default:
			rest = append(rest, a)
		}
	}
	return rest, val, errMsg
}

// checkDisplayMode refuses a --display-mode haij does not take, before
// anything is sent; 0 means it is one of displayModes.
func checkDisplayMode(mode string, stdout, stderr io.Writer, jsonMode bool) int {
	for _, m := range displayModes {
		if mode == m {
			return 0
		}
	}
	env := envelope.Failure("validation_failed",
		fmt.Sprintf("--display-mode=%q is not one of %s", mode, strings.Join(displayModes, ", ")),
		[]map[string]string{{"field": "display_mode", "message": "must be one of " + strings.Join(displayModes, ", ")}})
	return emit(env, stdout, stderr, jsonMode, 2)
}

// renderFormsTable prints a tab-aligned summary table.
func renderFormsTable(out io.Writer, forms []client.Form) {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATUS\tTITLE\tFIELDS\tENTRIES\tUPDATED\tEMBED TOKEN")
	for _, f := range forms {
		updated := f.UpdatedAt
		if t, err := time.Parse(time.RFC3339, f.UpdatedAt); err == nil {
			updated = t.Format("2006-01-02")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\t%s\n", f.ID, f.Status, f.Title, f.FieldsCount, f.EntriesCount, updated, f.EmbedToken)
	}
	_ = tw.Flush()
}

// renderFormDetail prints a single form's fields in a key:value layout.
func renderFormDetail(out io.Writer, form *client.Form) {
	fmt.Fprintf(out, "id:           %s\n", form.ID)
	fmt.Fprintf(out, "title:        %s\n", form.Title)
	fmt.Fprintf(out, "description:  %s\n", form.Description)
	fmt.Fprintf(out, "status:       %s\n", form.Status)
	fmt.Fprintf(out, "display_mode: %s\n", form.DisplayMode)
	fmt.Fprintf(out, "save_progress_on_device: %t\n", form.SaveProgressOnDevice)
	if len(form.Locales) > 0 {
		fmt.Fprintf(out, "locales:      %s\n", cmdutil.TerminalSafe(strings.Join(form.Locales, ", ")))
	}
	if form.WriteLocale != "" {
		fmt.Fprintf(out, "write_locale: %s\n", cmdutil.TerminalSafe(form.WriteLocale))
	}
	if len(form.Translations) > 0 {
		fmt.Fprintln(out, "texts:")
		renderTranslations(out, "  ", form.Translations, client.FormTextKeys)
	}
	if len(form.Sections) > 0 {
		fmt.Fprintln(out, "sections:")
		for _, s := range form.Sections {
			renderSection(out, s)
		}
	}
	if form.PublishedAt != "" {
		fmt.Fprintf(out, "published_at: %s\n", form.PublishedAt)
	}
	if form.WidgetURL != nil {
		fmt.Fprintf(out, "link:         %s\n", *form.WidgetURL)
	}
	if form.EmbedToken != "" {
		fmt.Fprintf(out, "embed_token:  %s\n", form.EmbedToken)
	}
	fmt.Fprintf(out, "created_at:   %s\n", form.CreatedAt)
	fmt.Fprintf(out, "updated_at:   %s\n", form.UpdatedAt)
}

func limitFlag(limit int) string {
	if limit <= 0 {
		return ""
	}
	return fmt.Sprintf(" --limit %d", limit)
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

const helpText = `haij forms — manage forms

Subcommands:
  list      List forms (cursor pagination)
  get       Fetch one form, with its public link once published
  create    Create a draft form
  publish   Flip a draft form to published and print its public link
  archive   Move a form to archived state
  restore   Move an archived form back to draft
  unpublish Move a published form back to draft; its public link stops answering
  delete    Delete a form for good with --yes: its fields, sections, entries and
            their files go too, and it cannot be undone (archive keeps it
            recoverable). A form an installed app owns is refused: uninstall
            the app in haij first
  update    Change a form's --title, --description, --display-mode or
            --save-progress-on-device; its texts (--title, --description,
            --submit-button-label, --success-title, --success-message,
            --back-button-label, --next-button-label,
            --respondent-confirmation-message, --save-progress-button-label) in
            --locale, one of the form's languages (default: the language its
            title is read in, get's write_locale); "" removes that
            language's text. get shows every language's texts and the
            form's sections. Fields on no section of a form in the
            Sections layout (display mode hybrid) that has sections are
            never shown to visitors: an update that sends --display-mode
            hybrid can answer a warning about them (fields_not_on_a_page),
            also when the form is hybrid already. It is printed on stderr
            with their ids; with --json, read the ids in
            data.warnings[].field_ids
  fields    List, add, update and remove a form's fields (haij forms fields --help)
  pages     List, add, update and remove a form's sections (haij forms pages --help)

Common flags:
  --profile <name>      Override the active profile
  --json                Emit basecamp-style JSON envelope
  --idempotency-key K   Send this Idempotency-Key: a rerun with the same key
                        within 24 hours returns the first answer, marked
                        as a replay
  --no-idempotency      create: skip the Idempotency-Key derived from its
                        flags. publish, archive and restore derive none.
`
