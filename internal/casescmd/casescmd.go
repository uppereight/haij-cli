// Package casescmd implements the `haij cases ...` subcommand family:
// support cases and their comment threads over /api/v1/cases (haij PR
// #2821, haij-cli #100).
//
// Commands wired:
//
//	haij cases list     [--status S] [--waiting-on W] [--assigned-membership-id M]
//	                    [--contact-id C] [--source K] [--limit N] [--cursor X] [--json]
//	haij cases get <id>                                               [--json]
//	haij cases create   --subject S [--body B] [--priority p1|p2|p3]
//	                    [--requester-email E] [--requester-name N] [--contact-id C]
//	                    [--locale L] [--idempotency-key K] [--no-idempotency] [--json]
//	haij cases update <id> [--subject S] [--priority P] [--status S]  [--json]
//	haij cases assign <id> --email E | --membership-id M | --nobody   [--json]
//	haij cases close <id>                                             [--json]
//	haij cases reopen <id>                                            [--json]
//	haij cases comment <id> --body B [--internal | --customer]        [--json]
//	haij cases comments <id> [--limit N] [--cursor X]                 [--json]
//
// Only create derives an Idempotency-Key (#47): the rest are state
// changes, or a comment that is meant to be added each time it is run.
package casescmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
)

var (
	priorities     = []string{"p1", "p2", "p3"}
	updateStatuses = []string{"new", "in_progress", "not_now"}
	listStatuses   = []string{"new", "in_progress", "done", "not_now"}
	waitingOn      = []string{"team", "customer"}
)

// Run is the public entry. Real network factory.
func Run(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer) int {
	return RunWith(args, globalProfileFlag, jsonMode, stdout, stderr, cmdutil.DefaultFactory)
}

// session is what one run of a subcommand shares: where it writes, the
// profile its generated commands name, and how it reaches haij.
type session struct {
	stdout, stderr io.Writer
	jsonMode       bool
	// profileArg is " --profile <name>" when this command line chose the
	// profile (--profile, or HAIJ_PROFILE without HAIJ_API_KEY), so a
	// breadcrumb pasted later reaches the same workspace.
	profileArg string
	// connect resolves the profile, builds the client and runs the
	// entitlement preflight. A subcommand calls it only after its
	// arguments are read and checked: a refusal sends nothing, not even
	// GET /api/v1/entitlements.
	connect func() cmdutil.Resolved
}

// cmd spells a `haij cases …` command for a breadcrumb or a hint.
func (x *session) cmd(format string, a ...any) string {
	return "haij" + x.profileArg + " cases " + fmt.Sprintf(format, a...)
}

func (x *session) emit(env envelope.Envelope, exit int) int {
	return cmdutil.Emit(env, x.stdout, x.stderr, x.jsonMode, exit)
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
	var run func(*session, []string) int
	switch args[0] {
	case "list":
		run = runList
	case "get":
		run = runGet
	case "create":
		run = runCreate
	case "update":
		run = runUpdate
	case "assign":
		run = runAssign
	case "close":
		run = runClose
	case "reopen":
		run = runReopen
	case "comment":
		run = runComment
	case "comments":
		run = runComments
	default:
		fmt.Fprintf(stderr, "haij cases: unknown subcommand %q\n", args[0])
		return 2
	}
	rest := args[1:]
	if cmdutil.WantsHelp(rest) {
		fmt.Fprint(stdout, helpText)
		return 0
	}

	x := &session{stdout: stdout, stderr: stderr, jsonMode: jsonMode, profileArg: profileArg(globalProfileFlag)}
	x.connect = func() cmdutil.Resolved {
		return cmdutil.ResolveAndPreflight(cmdutil.ResolveOptions{
			GlobalProfileFlag: globalProfileFlag,
			JSONMode:          jsonMode,
			Stdout:            stdout,
			Stderr:            stderr,
			Factory:           factory,
		})
	}
	return run(x, rest)
}

// profileArg is the profile a generated command must name: the one
// --profile gave, else HAIJ_PROFILE's (which HAIJ_API_KEY outranks).
// A profile picked by .haij.yaml or default_profile needs none.
func profileArg(flag string) string {
	name := strings.TrimSpace(flag)
	if name == "" && strings.TrimSpace(os.Getenv("HAIJ_API_KEY")) == "" {
		name = strings.TrimSpace(os.Getenv("HAIJ_PROFILE"))
	}
	if name == "" {
		return ""
	}
	return " --profile " + cmdutil.ShellQuote(name)
}

// takesValue reports whether the value flag at args[i] has a value to
// take: a next argument that is not itself a flag. A value flag never
// swallows a "--x" (an empty shell variable before it would make
// `--body --internal` record "--internal"); a text that starts with
// dashes goes in the --flag=<text> form.
func takesValue(args []string, i int) bool {
	return i+1 < len(args) && !strings.HasPrefix(args[i+1], "--")
}

// refuseUnread refuses, before any request, an argument a subcommand's
// parser does not read: an unknown flag, a switch given a value
// (--internal=true), a single-dash flag, a value flag with no value, or a
// second word of an unquoted text. Skipping it would write what is left,
// and a case's line is never edited or deleted.
func refuseUnread(x *session, verb, arg string) int {
	env := envelope.Failure("validation_failed",
		fmt.Sprintf("haij cases %s does not read %q, so nothing was sent: quote a text with spaces, give a value flag its value "+
			"(a text that starts with \"--\" as --flag=<text>), and give a switch no value", verb, arg),
		map[string]any{"argument": arg})
	return x.emit(env, 2)
}

// filterArgs renders a case filter back as flags, for a breadcrumb that
// repeats the same query: the cursor is a position, and the next page
// needs the same filter.
func filterArgs(f client.CaseFilter) string {
	var parts []string
	for _, kv := range [][2]string{
		{"--status", f.Status},
		{"--waiting-on", f.WaitingOn},
		{"--assigned-membership-id", f.AssignedMembershipID},
		{"--contact-id", f.ContactID},
		{"--source", f.Source},
	} {
		if kv[1] != "" {
			parts = append(parts, kv[0]+" "+cmdutil.ShellQuote(kv[1]))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

// parseLimit reads a --limit value; a value that is not a number is
// ignored, as the other list commands do.
func parseLimit(v string, dst *int) {
	if n, err := strconv.Atoi(v); err == nil {
		*dst = n
	}
}

func runList(x *session, args []string) int {
	opts := client.ListCasesOptions{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := takesValue(args, i)
		switch {
		case a == "--status" && next:
			opts.Status = args[i+1]
			i++
		case strings.HasPrefix(a, "--status="):
			opts.Status = strings.TrimPrefix(a, "--status=")
		case a == "--waiting-on" && next:
			opts.WaitingOn = args[i+1]
			i++
		case strings.HasPrefix(a, "--waiting-on="):
			opts.WaitingOn = strings.TrimPrefix(a, "--waiting-on=")
		case a == "--assigned-membership-id" && next:
			opts.AssignedMembershipID = args[i+1]
			i++
		case strings.HasPrefix(a, "--assigned-membership-id="):
			opts.AssignedMembershipID = strings.TrimPrefix(a, "--assigned-membership-id=")
		case a == "--contact-id" && next:
			opts.ContactID = args[i+1]
			i++
		case strings.HasPrefix(a, "--contact-id="):
			opts.ContactID = strings.TrimPrefix(a, "--contact-id=")
		case a == "--source" && next:
			opts.Source = args[i+1]
			i++
		case strings.HasPrefix(a, "--source="):
			opts.Source = strings.TrimPrefix(a, "--source=")
		case a == "--limit" && next:
			parseLimit(args[i+1], &opts.Limit)
			i++
		case strings.HasPrefix(a, "--limit="):
			parseLimit(strings.TrimPrefix(a, "--limit="), &opts.Limit)
		case a == "--cursor" && next:
			opts.Cursor = args[i+1]
			i++
		case strings.HasPrefix(a, "--cursor="):
			opts.Cursor = strings.TrimPrefix(a, "--cursor=")
		default:
			return refuseUnread(x, "list", a)
		}
	}
	// haij ignores a status or waiting_on it does not know and answers
	// every case, which would read as the filtered list: refuse it here.
	if opts.Status != "" && !oneOf(opts.Status, listStatuses) {
		return refuseEnum(x, "--status", opts.Status, listStatuses)
	}
	if opts.WaitingOn != "" && !oneOf(opts.WaitingOn, waitingOn) {
		return refuseEnum(x, "--waiting-on", opts.WaitingOn, waitingOn)
	}

	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	page, err := res.Client.ListCases(context.Background(), opts)
	if err != nil {
		return emitError(x, err)
	}
	limit := ""
	if opts.Limit > 0 {
		limit = fmt.Sprintf(" --limit %d", opts.Limit)
	}
	next := x.cmd("list%s%s --cursor %s", filterArgs(opts.CaseFilter), limit, cmdutil.ShellQuote(page.NextCursor))
	if x.jsonMode {
		crumbs := []envelope.Breadcrumb{}
		if page.HasMore {
			crumbs = append(crumbs, envelope.Breadcrumb{Action: "next page", Cmd: next})
		}
		crumbs = append(crumbs,
			envelope.Breadcrumb{Action: "fetch a case", Cmd: x.cmd("get <id>")},
			envelope.Breadcrumb{Action: "open a case", Cmd: x.cmd("create --subject <subject>")},
		)
		env := cmdutil.ListSuccess(page.Data, page.HasMore, page.NextCursor,
			fmt.Sprintf("Listed %d case%s", len(page.Data), pluralS(len(page.Data))), crumbs)
		b, _ := envelope.Render(env)
		fmt.Fprintln(x.stdout, string(b))
		return 0
	}
	tw := tabwriter.NewWriter(x.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NUMBER\tID\tSTATUS\tPRIORITY\tWAITING_ON\tASSIGNEE\tSUBJECT")
	for _, cs := range page.Data {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", cs.Number, safe(cs.ID), safe(cs.Status), safe(cs.Priority),
			safe(cs.WaitingOn), assigneeEmail(cs.Assignee), oneLine(cs.Subject))
	}
	_ = tw.Flush()
	if page.HasMore {
		fmt.Fprintf(x.stderr, "more: %s\n", next)
	}
	return 0
}

func runGet(x *session, args []string) int {
	id, exit, ok := caseIDArg(x, "get", args)
	if !ok {
		return exit
	}
	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	cs, err := res.Client.GetCase(context.Background(), id)
	if err != nil {
		return emitError(x, err)
	}
	return emitCase(x, cs, fmt.Sprintf("Case #%d %s (%s, %s)", cs.Number, cs.ID, cs.Status, cs.Priority), nil)
}

func runCreate(x *session, args []string) int {
	in := client.CaseCreateInput{}
	idempotencyKey := ""
	noIdempotency := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := takesValue(args, i)
		switch {
		case a == "--subject" && next:
			in.Subject = args[i+1]
			i++
		case strings.HasPrefix(a, "--subject="):
			in.Subject = strings.TrimPrefix(a, "--subject=")
		case a == "--body" && next:
			in.Body = args[i+1]
			i++
		case strings.HasPrefix(a, "--body="):
			in.Body = strings.TrimPrefix(a, "--body=")
		case a == "--priority" && next:
			in.Priority = args[i+1]
			i++
		case strings.HasPrefix(a, "--priority="):
			in.Priority = strings.TrimPrefix(a, "--priority=")
		case a == "--requester-email" && next:
			in.RequesterEmail = args[i+1]
			i++
		case strings.HasPrefix(a, "--requester-email="):
			in.RequesterEmail = strings.TrimPrefix(a, "--requester-email=")
		case a == "--requester-name" && next:
			in.RequesterName = args[i+1]
			i++
		case strings.HasPrefix(a, "--requester-name="):
			in.RequesterName = strings.TrimPrefix(a, "--requester-name=")
		case a == "--contact-id" && next:
			in.ContactID = args[i+1]
			i++
		case strings.HasPrefix(a, "--contact-id="):
			in.ContactID = strings.TrimPrefix(a, "--contact-id=")
		case a == "--locale" && next:
			in.Locale = args[i+1]
			i++
		case strings.HasPrefix(a, "--locale="):
			in.Locale = strings.TrimPrefix(a, "--locale=")
		case a == "--idempotency-key" && next:
			idempotencyKey = args[i+1]
			i++
		case strings.HasPrefix(a, "--idempotency-key="):
			idempotencyKey = strings.TrimPrefix(a, "--idempotency-key=")
		case a == "--no-idempotency":
			noIdempotency = true
		default:
			return refuseUnread(x, "create", a)
		}
	}
	if strings.TrimSpace(in.Subject) == "" {
		env := envelope.Failure("missing_subject", "haij cases create requires --subject <text>", nil)
		return x.emit(env, 2)
	}
	if in.Priority != "" && !oneOf(in.Priority, priorities) {
		return refuseEnum(x, "--priority", in.Priority, priorities)
	}

	// The fields the request sends, in one order: the derived key and the
	// command that does it again are built from them, so a flag given
	// twice counts once, as the value the request carries.
	fields := [][2]string{
		{"--subject", in.Subject}, {"--body", in.Body}, {"--priority", in.Priority},
		{"--requester-email", in.RequesterEmail}, {"--requester-name", in.RequesterName},
		{"--contact-id", in.ContactID}, {"--locale", in.Locale},
	}
	var keyArgs []string
	again := "create"
	for _, kv := range fields {
		if kv[1] != "" {
			keyArgs = append(keyArgs, kv[0]+"="+kv[1])
			again += " " + kv[0] + " " + cmdutil.ShellQuote(kv[1])
		}
	}

	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	// A create derives its key (#22, #47): a rerun within 24 hours
	// returns the first case instead of opening a second one, flagged as
	// a replay.
	if idempotencyKey == "" && !noIdempotency {
		idempotencyKey = client.IdempotencyKey(res.ProfileName, "cases.create", keyArgs)
	}
	replay := &cmdutil.Replay{Check: x.cmd("list"), Again: x.cmd("%s --no-idempotency", again)}
	cs, err := res.Client.CreateCase(client.WithResponseInfo(context.Background(), &replay.Info), in, idempotencyKey)
	if err != nil {
		return emitError(x, err)
	}
	replay.Check = x.cmd("get %s", cs.ID)
	return emitCase(x, cs, fmt.Sprintf("Opened case #%d %s (%s, %s)", cs.Number, cs.ID, cs.Status, cs.Priority), replay)
}

func runUpdate(x *session, args []string) int {
	id := ""
	in := client.CaseUpdateInput{}
	set := func(dst **string, v string) { *dst = &v }
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := takesValue(args, i)
		switch {
		case a == "--subject" && next:
			set(&in.Subject, args[i+1])
			i++
		case strings.HasPrefix(a, "--subject="):
			set(&in.Subject, strings.TrimPrefix(a, "--subject="))
		case a == "--priority" && next:
			set(&in.Priority, args[i+1])
			i++
		case strings.HasPrefix(a, "--priority="):
			set(&in.Priority, strings.TrimPrefix(a, "--priority="))
		case a == "--status" && next:
			set(&in.Status, args[i+1])
			i++
		case strings.HasPrefix(a, "--status="):
			set(&in.Status, strings.TrimPrefix(a, "--status="))
		case !strings.HasPrefix(a, "-") && id == "":
			id = a
		default:
			return refuseUnread(x, "update", a)
		}
	}
	if id == "" {
		env := envelope.Failure("missing_case_id", "haij cases update requires <case_id>", nil)
		return x.emit(env, 2)
	}
	if in.Status != nil && *in.Status == "done" {
		closeCmd := x.cmd("close %s", id)
		env := envelope.Failure("validation_failed",
			fmt.Sprintf("a case is closed with %s, never with update --status done", closeCmd),
			map[string]any{"status": updateStatuses})
		env.Breadcrumbs = []envelope.Breadcrumb{{Action: "close the case", Cmd: closeCmd}}
		return x.emit(env, 2)
	}
	if in.Status != nil && !oneOf(*in.Status, updateStatuses) {
		return refuseEnum(x, "--status", *in.Status, updateStatuses)
	}
	if in.Priority != nil && !oneOf(*in.Priority, priorities) {
		return refuseEnum(x, "--priority", *in.Priority, priorities)
	}
	if in.Subject == nil && in.Priority == nil && in.Status == nil {
		env := envelope.Failure("nothing_to_update",
			"haij cases update needs --subject, --priority (p1|p2|p3) or --status (new|in_progress|not_now)", nil)
		return x.emit(env, 2)
	}
	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	cs, err := res.Client.UpdateCase(context.Background(), id, in)
	if err != nil {
		return emitError(x, err)
	}
	return emitCase(x, cs, fmt.Sprintf("Updated case #%d %s (%s, %s)", cs.Number, cs.ID, cs.Status, cs.Priority), nil)
}

func runAssign(x *session, args []string) int {
	id, email, membershipID := "", "", ""
	nobody := false
	given := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := takesValue(args, i)
		switch {
		case a == "--email" && next:
			email = args[i+1]
			given++
			i++
		case strings.HasPrefix(a, "--email="):
			email = strings.TrimPrefix(a, "--email=")
			given++
		case a == "--membership-id" && next:
			membershipID = args[i+1]
			given++
			i++
		case strings.HasPrefix(a, "--membership-id="):
			membershipID = strings.TrimPrefix(a, "--membership-id=")
			given++
		case a == "--nobody":
			nobody = true
			given++
		case !strings.HasPrefix(a, "-") && id == "":
			id = a
		default:
			// --email or --membership-id with no value, an unknown flag or a
			// second positional: refused, never skipped, so `--nobody
			// --email` with an empty variable does not unassign the case.
			return refuseUnread(x, "assign", a)
		}
	}
	if id == "" {
		env := envelope.Failure("missing_case_id", "haij cases assign requires <case_id>", nil)
		return x.emit(env, 2)
	}
	if given != 1 || (!nobody && email == "" && membershipID == "") {
		env := envelope.Failure("validation_failed",
			"haij cases assign takes exactly one of --email <sign-in email>, --membership-id <id> or --nobody", nil)
		return x.emit(env, 2)
	}
	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	var cs *client.Case
	var err error
	if nobody {
		cs, err = res.Client.UnassignCase(context.Background(), id)
	} else {
		cs, err = res.Client.AssignCase(context.Background(), id, email, membershipID)
	}
	if err != nil {
		return emitError(x, err)
	}
	summary := fmt.Sprintf("Case #%d %s is now unassigned", cs.Number, cs.ID)
	if cs.Assignee != nil {
		summary = fmt.Sprintf("Assigned case #%d %s to %s", cs.Number, cs.ID, cs.Assignee.Email)
	}
	return emitCase(x, cs, summary, nil)
}

func runClose(x *session, args []string) int {
	id, exit, ok := caseIDArg(x, "close", args)
	if !ok {
		return exit
	}
	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	cs, err := res.Client.CloseCase(context.Background(), id)
	if err != nil {
		return emitError(x, err)
	}
	return emitCase(x, cs, fmt.Sprintf("Closed case #%d %s (status %s)", cs.Number, cs.ID, cs.Status), nil)
}

// runReopen reopens a closed case into new. haij changes only a closed
// case and answers 200 with the case either way. A case answered in any
// status but new was not closed, and nothing changed. One answered in new
// was reopened or was new already, and the answer does not say which, so
// the summary says only what is true of both (#103).
func runReopen(x *session, args []string) int {
	id, exit, ok := caseIDArg(x, "reopen", args)
	if !ok {
		return exit
	}
	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	cs, err := res.Client.ReopenCase(context.Background(), id)
	if err != nil {
		return emitError(x, err)
	}
	summary := fmt.Sprintf("Case #%d %s is open (status %s)", cs.Number, cs.ID, cs.Status)
	if cs.Status != "new" {
		summary = fmt.Sprintf("Case #%d %s was not closed, so nothing changed (status %s); a case that is not closed moves with %s",
			cs.Number, cs.ID, cs.Status, x.cmd("update %s --status new", cs.ID))
	}
	return emitCase(x, cs, summary, nil)
}

func runComment(x *session, args []string) int {
	id := ""
	in := client.CaseCommentInput{}
	hasBody, customer := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--body" && takesValue(args, i):
			in.Body = args[i+1]
			hasBody = true
			i++
		case strings.HasPrefix(a, "--body="):
			in.Body = strings.TrimPrefix(a, "--body=")
			hasBody = true
		case a == "--internal":
			in.Internal = true
		case a == "--customer":
			customer = true
		case !strings.HasPrefix(a, "-") && id == "":
			id = a
		default:
			return refuseUnread(x, "comment", a)
		}
	}
	if id == "" {
		env := envelope.Failure("missing_case_id", "haij cases comment requires <case_id>", nil)
		return x.emit(env, 2)
	}
	if !hasBody || strings.TrimSpace(in.Body) == "" {
		env := envelope.Failure("missing_body", "haij cases comment requires --body <text>", nil)
		return x.emit(env, 2)
	}
	if in.Internal && customer {
		env := envelope.Failure("validation_failed",
			"--internal and --customer do not go together: only the team writes an internal note", nil)
		return x.emit(env, 2)
	}
	if customer {
		in.Author = "customer"
	}

	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	// No Idempotency-Key (#47): the same words twice are two lines.
	cm, err := res.Client.CommentOnCase(context.Background(), id, in)
	if err != nil {
		return emitError(x, err)
	}
	var summary string
	switch {
	case cm.Internal:
		summary = fmt.Sprintf("Added an internal note to case %s", id)
	case cm.Author == "customer":
		summary = fmt.Sprintf("Recorded a customer comment on case %s", id)
	default:
		summary = fmt.Sprintf("Added a team reply to case %s: recorded on the case; haij does not send it to the customer", id)
	}
	if x.jsonMode {
		env := envelope.Success(cm, summary, []envelope.Breadcrumb{
			{Action: "read the thread", Cmd: x.cmd("comments %s", id)},
			{Action: "fetch the case", Cmd: x.cmd("get %s", id)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(x.stdout, string(b))
		return 0
	}
	fmt.Fprintln(x.stdout, safe(summary))
	return 0
}

func runComments(x *session, args []string) int {
	id := ""
	limit := 0
	cursor := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := i+1 < len(args)
		switch {
		case a == "--limit" && next:
			parseLimit(args[i+1], &limit)
			i++
		case strings.HasPrefix(a, "--limit="):
			parseLimit(strings.TrimPrefix(a, "--limit="), &limit)
		case a == "--cursor" && next:
			cursor = args[i+1]
			i++
		case strings.HasPrefix(a, "--cursor="):
			cursor = strings.TrimPrefix(a, "--cursor=")
		case !strings.HasPrefix(a, "--") && id == "":
			id = a
		}
	}
	if id == "" {
		env := envelope.Failure("missing_case_id", "haij cases comments requires <case_id>", nil)
		return x.emit(env, 2)
	}
	res := x.connect()
	if !res.ExitOK {
		return res.ExitCode
	}
	page, err := res.Client.ListCaseComments(context.Background(), id, limit, cursor)
	if err != nil {
		return emitError(x, err)
	}
	limitArg := ""
	if limit > 0 {
		limitArg = fmt.Sprintf(" --limit %d", limit)
	}
	next := x.cmd("comments %s%s --cursor %s", cmdutil.ShellQuote(id), limitArg, cmdutil.ShellQuote(page.NextCursor))
	if x.jsonMode {
		crumbs := []envelope.Breadcrumb{}
		if page.HasMore {
			crumbs = append(crumbs, envelope.Breadcrumb{Action: "next page", Cmd: next})
		}
		crumbs = append(crumbs, envelope.Breadcrumb{Action: "add a line", Cmd: x.cmd("comment %s --body <text>", id)})
		env := cmdutil.ListSuccess(page.Data, page.HasMore, page.NextCursor,
			fmt.Sprintf("Listed %d comment%s on case %s", len(page.Data), pluralS(len(page.Data)), id), crumbs)
		b, _ := envelope.Render(env)
		fmt.Fprintln(x.stdout, string(b))
		return 0
	}
	for _, cm := range page.Data {
		visibility := "public"
		if cm.Internal {
			visibility = "internal"
		}
		fmt.Fprintf(x.stdout, "%s  %s  %s  %s\n", safe(cm.CreatedAt), safe(cm.Author), visibility, oneLine(cm.Body))
	}
	if page.HasMore {
		fmt.Fprintf(x.stderr, "more: %s\n", next)
	}
	return 0
}

// caseIDArg reads the <case_id> a subcommand needs, refusing its absence.
func caseIDArg(x *session, verb string, args []string) (string, int, bool) {
	id := cmdutil.IDArg(args)
	if id == "" {
		env := envelope.Failure("missing_case_id", fmt.Sprintf("haij cases %s requires <case_id>", verb), nil)
		return "", x.emit(env, 2), false
	}
	return id, 0, true
}

func oneOf(v string, allowed []string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// refuseEnum refuses a flag value outside its enum before the request:
// one the API would answer 422 for, or a list filter haij would ignore.
func refuseEnum(x *session, flag, value string, allowed []string) int {
	env := envelope.Failure("validation_failed",
		fmt.Sprintf("%s=%q is not one of %s", flag, value, strings.Join(allowed, ", ")),
		map[string]any{strings.TrimPrefix(flag, "--"): allowed})
	return x.emit(env, 2)
}

// emitCase prints one case: the envelope with it at data, or its fields
// for a human. replay, when not nil, marks a replayed create.
func emitCase(x *session, cs *client.Case, summary string, replay *cmdutil.Replay) int {
	if x.jsonMode {
		// A closed case's next step is reopen; any other's is close.
		last := envelope.Breadcrumb{Action: "close", Cmd: x.cmd("close %s", cs.ID)}
		if cs.Status == "done" {
			last = envelope.Breadcrumb{Action: "reopen", Cmd: x.cmd("reopen %s", cs.ID)}
		}
		env := envelope.Success(cs, summary, []envelope.Breadcrumb{
			{Action: "read the thread", Cmd: x.cmd("comments %s", cs.ID)},
			{Action: "add a line", Cmd: x.cmd("comment %s --body <text>", cs.ID)},
			last,
		})
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(x.stdout, string(b))
		return 0
	}
	replay.Note(x.stderr)
	source := safe(cs.Source.Kind)
	if cs.Source.ID != nil && *cs.Source.ID != "" {
		source += " " + safe(*cs.Source.ID)
	}
	if cs.Source.Path != nil && *cs.Source.Path != "" {
		source += " " + safe(*cs.Source.Path)
	}
	assignee := assigneeEmail(cs.Assignee)
	if cs.Assignee != nil && cs.Assignee.MembershipID != "" {
		assignee += " (membership " + safe(cs.Assignee.MembershipID) + ")"
	}
	stdout := x.stdout
	fmt.Fprintln(stdout, oneLine(summary))
	fmt.Fprintf(stdout, "id:                %s\n", safe(cs.ID))
	fmt.Fprintf(stdout, "number:            %d\n", cs.Number)
	fmt.Fprintf(stdout, "subject:           %s\n", oneLine(cs.Subject))
	fmt.Fprintf(stdout, "status:            %s\n", safe(cs.Status))
	fmt.Fprintf(stdout, "priority:          %s\n", safe(cs.Priority))
	fmt.Fprintf(stdout, "waiting_on:        %s (since %s)\n", safe(cs.WaitingOn), dash(cs.WaitingSince))
	fmt.Fprintf(stdout, "assignee:          %s\n", assignee)
	fmt.Fprintf(stdout, "requester:         %s %s\n", str(cs.RequesterEmail), str(cs.RequesterName))
	fmt.Fprintf(stdout, "contact_id:        %s\n", str(cs.ContactID))
	fmt.Fprintf(stdout, "locale:            %s\n", str(cs.Locale))
	fmt.Fprintf(stdout, "source:            %s\n", source)
	fmt.Fprintf(stdout, "first_response_at: %s\n", str(cs.FirstResponseAt))
	fmt.Fprintf(stdout, "resolved_at:       %s\n", str(cs.ResolvedAt))
	fmt.Fprintf(stdout, "created_at:        %s\n", dash(cs.CreatedAt))
	fmt.Fprintf(stdout, "updated_at:        %s\n", dash(cs.UpdatedAt))
	return 0
}

// emitError is cmdutil.EmitClientError (exit 3 on 403, 4 on 401, 5 on
// 404) with what to do next for a key without the contacts scope. In
// text mode the server's message and field lines go through
// cmdutil.TerminalSafe; --json needs nothing, since encoding/json escapes
// control characters.
func emitError(x *session, err error) int {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return cmdutil.EmitClientError(err, x.stdout, x.stderr, x.jsonMode, nil)
	}
	hint := ""
	if apiErr.Status == 403 && strings.Contains(apiErr.Message, "contacts scope") {
		hint = " contact_id needs a key with the contacts scope: create one in haij under Settings → API keys, or leave --contact-id out."
	}
	if x.jsonMode {
		if hint == "" {
			return cmdutil.EmitClientError(err, x.stdout, x.stderr, x.jsonMode, nil)
		}
		e := *apiErr
		e.Message = strings.TrimSpace(apiErr.Message) + hint
		return cmdutil.EmitClientError(&e, x.stdout, x.stderr, x.jsonMode, nil)
	}
	e := *apiErr
	e.Message = safe(strings.TrimSpace(apiErr.Message)) + hint
	if apiErr.Status == 422 {
		for _, line := range cmdutil.FieldErrorLines(cmdutil.PickDetails(apiErr.Details)) {
			e.Message += "\n  " + safe(line)
		}
	}
	return cmdutil.EmitClientError(&e, x.stdout, x.stderr, x.jsonMode, nil)
}

func assigneeEmail(a *client.CaseAssignee) string {
	if a == nil || a.Email == "" {
		return "-"
	}
	return safe(a.Email)
}

// str renders a nullable server field for the terminal ("-" for none).
// A requester types a case's text, so every field goes through
// cmdutil.TerminalSafe.
func str(p *string) string {
	if p == nil {
		return "-"
	}
	return dash(*p)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return safe(s)
}

// oneLine renders text on one terminal line: terminal-safe, with line
// breaks and tabs as spaces, so a table row or a comment line stays one.
func oneLine(s string) string {
	return safe(strings.NewReplacer("\r\n", " ", "\n", " ", "\t", " ").Replace(s))
}

func safe(s string) string { return cmdutil.TerminalSafe(s) }

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

const helpText = `haij cases — support cases and their comment threads

Subcommands:
  list       List cases, oldest first: --status new|in_progress|done|not_now,
             --waiting-on team|customer, --assigned-membership-id <id>,
             --contact-id <id>, --source <kind> (filters AND), --limit N, --cursor <c>
  get        Fetch a case: get <case_id>
  create     Open a case: --subject <text> (required), --body, --priority p1|p2|p3
             (default p2), --requester-email, --requester-name, --contact-id,
             --locale, --idempotency-key <k>, --no-idempotency
  update     Change a case: update <case_id> --subject, --priority p1|p2|p3,
             --status new|in_progress|not_now
  assign     Hand a case to a member: assign <case_id> with exactly one of
             --email <sign-in email>, --membership-id <id> or --nobody
  close      Close a case (status done): close <case_id>; repeating changes nothing
  reopen     Reopen a closed case into new: reopen <case_id>
  comment    Add a line to the thread: comment <case_id> --body <text>, with
             --internal (a note only the team sees) or --customer (the customer's
             words). A team reply is recorded on the case; haij does not send it
  comments   Read the thread, oldest first: comments <case_id> --limit N --cursor <c>

A contact_id (--contact-id on list and create) needs the API key's contacts scope;
without it haij answers 403 and shows contact_id as null.
create derives an Idempotency-Key, so a rerun within 24 hours returns the first case
(--no-idempotency opens another); the other subcommands send none.
A case is closed with haij cases close, never with update --status done.
`
