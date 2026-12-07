// Package contactscmd implements the `haij contacts ...` subcommand
// family: contacts and their email_marketing consent over
// /api/v1/contacts (haij#1071). Every route needs the API key's
// `contacts` scope on top of read/write.
//
// Commands wired (#39):
//
//	haij contacts list     [--email E] [--external-id X] [--tag T] [--consent S]
//	                       [--limit N] [--cursor C] [--json]
//	haij contacts count    [--email E] [--external-id X] [--tag T] [--consent S] [--json]
//	haij contacts get <id>                                            [--json]
//	haij contacts upsert   [--email E] [--external-id X] [--phone P]
//	                       [--name N] [--locale L] [--traits '<json>'] [--json]
//	haij contacts update <id> [--name N] [--phone P] [--locale L]
//	                       [--traits '<json>']                        [--json]
//	haij contacts tag add <id> <name>                                 [--json]
//	haij contacts tag remove <id> <name>                              [--json]
//	haij contacts consent grant <id> --basis B --statement S --obtained-at T
//	                       --acknowledge [--ip IP] [--user-agent UA] [--json]
//	haij contacts consent withdraw <id>                               [--json]
//
// The API never deletes, merges or exports a contact; that stays in the
// app. A consent grant is the caller's attestation, recorded verbatim
// with the API key and its owner as proof, so --acknowledge is never
// implied.
package contactscmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
)

const purpose = "email_marketing"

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
	rest := args[1:]
	switch args[0] {
	case "list":
		run = func(res cmdutil.Resolved) int { return runList(res.Client, rest, stdout, stderr, jsonMode) }
	case "count":
		run = func(res cmdutil.Resolved) int { return runCount(res.Client, rest, stdout, stderr, jsonMode) }
	case "get":
		run = func(res cmdutil.Resolved) int { return runGet(res.Client, rest, stdout, stderr, jsonMode) }
	case "upsert":
		run = func(res cmdutil.Resolved) int { return runUpsert(res.Client, rest, stdout, stderr, jsonMode) }
	case "update":
		run = func(res cmdutil.Resolved) int { return runUpdate(res.Client, rest, stdout, stderr, jsonMode) }
	case "tag":
		if len(rest) == 0 || cmdutil.IsHelpFlag(rest[0]) {
			fmt.Fprint(stdout, helpText)
			return 0
		}
		sub := rest[0]
		rest = rest[1:]
		switch sub {
		case "add":
			run = func(res cmdutil.Resolved) int { return runTagAdd(res.Client, rest, stdout, stderr, jsonMode) }
		case "remove":
			run = func(res cmdutil.Resolved) int { return runTagRemove(res.Client, rest, stdout, stderr, jsonMode) }
		default:
			fmt.Fprintf(stderr, "haij contacts tag: unknown subcommand %q\n", sub)
			return 2
		}
	case "consent":
		if len(rest) == 0 || cmdutil.IsHelpFlag(rest[0]) {
			fmt.Fprint(stdout, helpText)
			return 0
		}
		sub := rest[0]
		rest = rest[1:]
		switch sub {
		case "grant":
			run = func(res cmdutil.Resolved) int {
				return runConsentGrant(res.Client, res.ProfileName, rest, stdout, stderr, jsonMode)
			}
		case "withdraw":
			run = func(res cmdutil.Resolved) int { return runConsentWithdraw(res.Client, rest, stdout, stderr, jsonMode) }
		default:
			fmt.Fprintf(stderr, "haij contacts consent: unknown subcommand %q\n", sub)
			return 2
		}
	default:
		fmt.Fprintf(stderr, "haij contacts: unknown subcommand %q\n", args[0])
		return 2
	}
	if cmdutil.WantsHelp(rest) {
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

// parseFilter reads one contact filter flag at args[i]: the filters
// contacts list and contacts count share. It returns how many arguments
// it used (0 when args[i] is not a filter flag).
func parseFilter(f *client.ContactFilter, args []string, i int) int {
	a := args[i]
	hasValue := i+1 < len(args)
	switch {
	case a == "--email" && hasValue:
		f.Email = args[i+1]
	case a == "--external-id" && hasValue:
		f.ExternalID = args[i+1]
	case a == "--tag" && hasValue:
		f.Tag = args[i+1]
	case a == "--consent" && hasValue:
		f.Consent = args[i+1]
	case strings.HasPrefix(a, "--email="):
		f.Email = strings.TrimPrefix(a, "--email=")
		return 1
	case strings.HasPrefix(a, "--external-id="):
		f.ExternalID = strings.TrimPrefix(a, "--external-id=")
		return 1
	case strings.HasPrefix(a, "--tag="):
		f.Tag = strings.TrimPrefix(a, "--tag=")
		return 1
	case strings.HasPrefix(a, "--consent="):
		f.Consent = strings.TrimPrefix(a, "--consent=")
		return 1
	default:
		return 0
	}
	return 2
}

// checkConsent refuses a --consent the API would answer 422 for, before
// the request.
func checkConsent(f client.ContactFilter, stdout, stderr io.Writer, jsonMode bool) (int, bool) {
	if f.Consent == "" {
		return 0, true
	}
	for _, v := range client.ContactConsentStates {
		if f.Consent == v {
			return 0, true
		}
	}
	env := envelope.Failure("validation_failed",
		fmt.Sprintf("--consent=%q is not one of %s (a contact with no decision on file reads unknown, which is not a filter)",
			f.Consent, strings.Join(client.ContactConsentStates, ", ")),
		map[string]any{"consent": client.ContactConsentStates})
	return cmdutil.Emit(env, stdout, stderr, jsonMode, 2), false
}

// filterArgs renders the filter back as flags, for a breadcrumb that
// repeats the same query: the cursor is a position, and the next page
// needs the same filter.
func filterArgs(f client.ContactFilter) string {
	var parts []string
	for _, kv := range [][2]string{
		{"--email", f.Email},
		{"--external-id", f.ExternalID},
		{"--tag", f.Tag},
		{"--consent", f.Consent},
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

func runList(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	args, legacy := cmdutil.TakeLegacyEnvelope(args, stderr)
	opts := client.ListContactsOptions{}
	for i := 0; i < len(args); i++ {
		if n := parseFilter(&opts.ContactFilter, args, i); n > 0 {
			i += n - 1
			continue
		}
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
		}
	}
	if exit, ok := checkConsent(opts.ContactFilter, stdout, stderr, jsonMode); !ok {
		return exit
	}

	page, err := c.ListContacts(context.Background(), opts)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	if jsonMode {
		data := map[string]any{
			"data":        page.Data,
			"has_more":    page.HasMore,
			"next_cursor": page.NextCursor,
		}
		crumbs := []envelope.Breadcrumb{}
		summary := fmt.Sprintf("Listed %d contact%s", len(page.Data), pluralS(len(page.Data)))
		if page.HasMore {
			crumbs = append(crumbs, envelope.Breadcrumb{
				Action: "next page",
				Cmd:    nextPageCmd(opts, page.NextCursor),
			})
			if opts.Consent != "" {
				summary += "; a consent-filtered page reads at most 2,000 contacts, so follow meta.next_cursor until meta.has_more is false"
			}
		}
		crumbs = append(crumbs,
			envelope.Breadcrumb{Action: "count matches", Cmd: "haij contacts count" + filterArgs(opts.ContactFilter)},
			envelope.Breadcrumb{Action: "find or create a contact", Cmd: "haij contacts upsert --email <email>"},
		)
		env := cmdutil.ListSuccess(page.Data, page.HasMore, page.NextCursor, summary, crumbs, legacy, data)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tEMAIL\tNAME\tEMAIL_MARKETING\tTAGS")
	for _, ct := range page.Data {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", safe(ct.ID), str(ct.Email), str(ct.DisplayName), safe(ct.Consent.EmailMarketing), tagList(ct.Tags))
	}
	_ = tw.Flush()
	if page.HasMore {
		// A consent-filtered page can be short, or empty, with more to come.
		fmt.Fprintf(stderr, "more: %s\n", nextPageCmd(opts, page.NextCursor))
	}
	return 0
}

func nextPageCmd(opts client.ListContactsOptions, cursor string) string {
	limit := ""
	if opts.Limit > 0 {
		limit = fmt.Sprintf(" --limit %d", opts.Limit)
	}
	return fmt.Sprintf("haij contacts list%s%s --cursor %s", filterArgs(opts.ContactFilter), limit, cmdutil.ShellQuote(cursor))
}

func runCount(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := client.ContactFilter{}
	for i := 0; i < len(args); i++ {
		if n := parseFilter(&f, args, i); n > 0 {
			i += n - 1
		}
	}
	if exit, ok := checkConsent(f, stdout, stderr, jsonMode); !ok {
		return exit
	}
	n, err := c.CountContacts(context.Background(), f)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	if jsonMode {
		env := envelope.Success(map[string]int{"count": n},
			fmt.Sprintf("%d contact%s match", n, pluralS(n)),
			[]envelope.Breadcrumb{{Action: "list them", Cmd: "haij contacts list" + filterArgs(f)}})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, n)
	return 0
}

func runGet(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := cmdutil.IDArg(args)
	if id == "" {
		env := envelope.Failure("missing_contact_id", "haij contacts get requires <contact_id>", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	ct, err := c.GetContact(context.Background(), id)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	return emitContact(ct, fmt.Sprintf("Contact %s (email_marketing %s)", ct.ID, ct.Consent.EmailMarketing), stdout, jsonMode)
}

func runUpsert(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	in := client.ContactUpsertInput{}
	traitsRaw := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--email" && i+1 < len(args):
			in.Email = args[i+1]
			i++
		case strings.HasPrefix(a, "--email="):
			in.Email = strings.TrimPrefix(a, "--email=")
		case a == "--external-id" && i+1 < len(args):
			in.ExternalID = args[i+1]
			i++
		case strings.HasPrefix(a, "--external-id="):
			in.ExternalID = strings.TrimPrefix(a, "--external-id=")
		case a == "--phone" && i+1 < len(args):
			in.Phone = args[i+1]
			i++
		case strings.HasPrefix(a, "--phone="):
			in.Phone = strings.TrimPrefix(a, "--phone=")
		case a == "--name" && i+1 < len(args):
			in.DisplayName = args[i+1]
			i++
		case strings.HasPrefix(a, "--name="):
			in.DisplayName = strings.TrimPrefix(a, "--name=")
		case a == "--locale" && i+1 < len(args):
			in.PreferredLocale = args[i+1]
			i++
		case strings.HasPrefix(a, "--locale="):
			in.PreferredLocale = strings.TrimPrefix(a, "--locale=")
		case a == "--traits" && i+1 < len(args):
			traitsRaw = args[i+1]
			i++
		case strings.HasPrefix(a, "--traits="):
			traitsRaw = strings.TrimPrefix(a, "--traits=")
		}
	}
	if in.Email == "" && in.ExternalID == "" && in.Phone == "" {
		env := envelope.Failure("missing_identifier", "haij contacts upsert requires at least one of --email, --external-id or --phone", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	if traitsRaw != "" {
		if err := json.Unmarshal([]byte(traitsRaw), &in.Traits); err != nil || in.Traits == nil {
			env := envelope.Failure("validation_failed", "--traits must be a JSON object, e.g. '{\"plan\":\"pro\"}'", nil)
			return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
		}
	}

	ct, created, err := c.UpsertContact(context.Background(), in)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Created contact %s", ct.ID)
	if !created {
		// First write wins on a found contact: the server attached any new
		// identifier and left name, locale and traits as they were.
		summary = fmt.Sprintf("Found existing contact %s; its name, locale and traits are unchanged (use haij contacts update)", ct.ID)
	}
	return emitContact(ct, summary, stdout, jsonMode)
}

func runUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := ""
	traitsRaw := ""
	in := client.ContactUpdateInput{}
	set := func(dst **string, v string) { *dst = &v }
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--name" && i+1 < len(args):
			set(&in.DisplayName, args[i+1])
			i++
		case strings.HasPrefix(a, "--name="):
			set(&in.DisplayName, strings.TrimPrefix(a, "--name="))
		case a == "--phone" && i+1 < len(args):
			set(&in.Phone, args[i+1])
			i++
		case strings.HasPrefix(a, "--phone="):
			set(&in.Phone, strings.TrimPrefix(a, "--phone="))
		case a == "--locale" && i+1 < len(args):
			set(&in.PreferredLocale, args[i+1])
			i++
		case strings.HasPrefix(a, "--locale="):
			set(&in.PreferredLocale, strings.TrimPrefix(a, "--locale="))
		case a == "--traits" && i+1 < len(args):
			traitsRaw = args[i+1]
			i++
		case strings.HasPrefix(a, "--traits="):
			traitsRaw = strings.TrimPrefix(a, "--traits=")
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
		env := envelope.Failure("missing_contact_id", "haij contacts update requires <contact_id>", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	// --traits merges (haij#2605): a key sent is set, a key sent as null
	// is removed, a nested object is replaced whole, the rest stay. {}
	// changes nothing, so it counts as no --traits.
	if traitsRaw != "" {
		if err := json.Unmarshal([]byte(traitsRaw), &in.Traits); err != nil || in.Traits == nil {
			env := envelope.Failure("validation_failed", "--traits must be a JSON object, e.g. '{\"plan\":\"pro\",\"old_key\":null}' (null removes a key)", nil)
			return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
		}
		if len(in.Traits) == 0 {
			in.Traits = nil
		}
	}
	if in.DisplayName == nil && in.Phone == nil && in.PreferredLocale == nil && in.Traits == nil {
		env := envelope.Failure("nothing_to_update", "haij contacts update needs --name, --phone, --locale (an empty value clears the field) or --traits (a JSON object; null removes a key)", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	ct, err := c.UpdateContact(context.Background(), id, in)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	return emitContact(ct, fmt.Sprintf("Updated contact %s", ct.ID), stdout, jsonMode)
}

// tagArgs reads `<contact_id> <name>` for contacts tag add and remove. A
// name with a space is one shell word only when quoted; a third word is
// refused rather than dropped, so an unquoted "VIP customers" never
// tags the contact "VIP".
func tagArgs(verb string, args []string, stdout, stderr io.Writer, jsonMode bool) (id, name string, exit int, ok bool) {
	var pos []string
	for _, a := range args {
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
		}
	}
	usage := fmt.Sprintf("haij contacts tag %s <contact_id> <name>", verb)
	switch {
	case len(pos) == 0:
		env := envelope.Failure("missing_contact_id", usage+": <contact_id> is missing", nil)
		return "", "", cmdutil.Emit(env, stdout, stderr, jsonMode, 2), false
	case len(pos) == 1 || strings.TrimSpace(pos[1]) == "":
		env := envelope.Failure("missing_tag_name", usage+": <name> is missing", nil)
		return "", "", cmdutil.Emit(env, stdout, stderr, jsonMode, 2), false
	case len(pos) > 2:
		env := envelope.Failure("validation_failed", usage+": too many arguments; quote a tag name that has spaces", nil)
		return "", "", cmdutil.Emit(env, stdout, stderr, jsonMode, 2), false
	}
	return pos[0], pos[1], 0, true
}

// runTagAdd puts a tag on a contact by name (haij#2605). haij reuses the
// company's tag of that name in any letter case and creates a new one
// otherwise; 200 means the contact already carried it.
func runTagAdd(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id, name, exit, ok := tagArgs("add", args, stdout, stderr, jsonMode)
	if !ok {
		return exit
	}
	ct, created, err := c.AddContactTag(context.Background(), id, name)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Tagged contact %s with %q", ct.ID, name)
	if !created {
		summary = fmt.Sprintf("Contact %s already had the tag %q; nothing changed", ct.ID, name)
	}
	return emitContact(ct, summary, stdout, jsonMode)
}

// runTagRemove takes a tag off a contact by name. haij answers 204
// whether or not the contact carried it, and keeps the tag itself.
func runTagRemove(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id, name, exit, ok := tagArgs("remove", args, stdout, stderr, jsonMode)
	if !ok {
		return exit
	}
	if err := c.RemoveContactTag(context.Background(), id, name); err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Contact %s no longer carries the tag %q (in any letter case); the tag itself stays", id, name)
	if jsonMode {
		env := envelope.Success(
			map[string]string{"contact_id": id, "tag": name},
			summary,
			[]envelope.Breadcrumb{{Action: "fetch contact", Cmd: fmt.Sprintf("haij contacts get %s", id)}},
		)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, safe(summary))
	return 0
}

func runConsentGrant(c *client.Client, profileName string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := ""
	in := client.ConsentGrantInput{Purpose: purpose}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--basis" && i+1 < len(args):
			in.Basis = args[i+1]
			i++
		case strings.HasPrefix(a, "--basis="):
			in.Basis = strings.TrimPrefix(a, "--basis=")
		case a == "--statement" && i+1 < len(args):
			in.Statement = args[i+1]
			i++
		case strings.HasPrefix(a, "--statement="):
			in.Statement = strings.TrimPrefix(a, "--statement=")
		case a == "--obtained-at" && i+1 < len(args):
			in.ObtainedAt = args[i+1]
			i++
		case strings.HasPrefix(a, "--obtained-at="):
			in.ObtainedAt = strings.TrimPrefix(a, "--obtained-at=")
		case a == "--acknowledge":
			in.Acknowledged = true
		case a == "--ip" && i+1 < len(args):
			in.IP = args[i+1]
			i++
		case strings.HasPrefix(a, "--ip="):
			in.IP = strings.TrimPrefix(a, "--ip=")
		case a == "--user-agent" && i+1 < len(args):
			in.UserAgent = args[i+1]
			i++
		case strings.HasPrefix(a, "--user-agent="):
			in.UserAgent = strings.TrimPrefix(a, "--user-agent=")
		case a == "--id" && i+1 < len(args):
			id = args[i+1]
			i++
		case strings.HasPrefix(a, "--id="):
			id = strings.TrimPrefix(a, "--id=")
		case !strings.HasPrefix(a, "--") && id == "":
			id = a
		}
	}
	var missing []string
	if id == "" {
		missing = append(missing, "<contact_id>")
	}
	if strings.TrimSpace(in.Basis) == "" {
		missing = append(missing, "--basis")
	}
	if strings.TrimSpace(in.Statement) == "" {
		missing = append(missing, "--statement")
	}
	if strings.TrimSpace(in.ObtainedAt) == "" {
		missing = append(missing, "--obtained-at")
	}
	if len(missing) > 0 {
		env := envelope.Failure("missing_arguments",
			fmt.Sprintf("haij contacts consent grant requires %s", strings.Join(missing, ", ")),
			map[string]any{"missing": missing})
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	if _, err := time.Parse(time.RFC3339, in.ObtainedAt); err != nil {
		env := envelope.Failure("validation_failed",
			fmt.Sprintf("--obtained-at=%q is not an ISO 8601 timestamp (e.g. 2026-10-04T09:30:00Z)", in.ObtainedAt), nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	if !in.Acknowledged {
		env := envelope.Failure("acknowledgement_required",
			"haij contacts consent grant records an attestation: haij stores --basis and --statement word for word "+
				"as proof that this person gave permission to receive marketing email, attributed to this API key and its owner. "+
				"Pass --acknowledge to state that this is true; it is never assumed.", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}

	// No Idempotency-Key (#47). A key made from the attested values
	// replayed the first grant's 201 for 24 hours, ahead of haij's check,
	// so a grant after a withdrawal reported "granted" where haij refuses
	// it (409 consent_withdrawn). A repeated grant records one more
	// granted decision with the same proof.
	d, err := c.GrantConsent(context.Background(), id, in, "")
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}

	summary := fmt.Sprintf("Recorded %s consent for contact %s: %s", d.Purpose, d.ContactID, d.State)
	if jsonMode {
		data := map[string]any{"decision": d, "statement": in.Statement}
		env := envelope.Success(data, summary, []envelope.Breadcrumb{
			{Action: "fetch contact", Cmd: fmt.Sprintf("haij contacts get %s", id)},
			{Action: "withdraw", Cmd: fmt.Sprintf("haij contacts consent withdraw %s", id)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, safe(summary))
	fmt.Fprintf(stdout, "  basis:       %s\n", safe(d.Basis))
	fmt.Fprintf(stdout, "  statement:   %s\n", safe(in.Statement))
	fmt.Fprintf(stdout, "  obtained_at: %s\n", safe(d.OccurredAt))
	fmt.Fprintf(stdout, "  recorded_at: %s (source %s)\n", safe(d.RecordedAt), safe(d.Source))
	fmt.Fprintln(stdout, "Recorded verbatim as your attestation, with this API key and its owner as proof.")
	return 0
}

func runConsentWithdraw(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	id := cmdutil.IDArg(args)
	if id == "" {
		env := envelope.Failure("missing_contact_id", "haij contacts consent withdraw requires <contact_id>", nil)
		return cmdutil.Emit(env, stdout, stderr, jsonMode, 2)
	}
	if err := c.WithdrawConsent(context.Background(), id); err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Withdrew %s consent for contact %s", purpose, id)
	if jsonMode {
		env := envelope.Success(
			map[string]string{"contact_id": id, "purpose": purpose, "state": "withdrawn"},
			summary,
			[]envelope.Breadcrumb{{Action: "fetch contact", Cmd: fmt.Sprintf("haij contacts get %s", id)}},
		)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, summary)
	return 0
}

func emitContact(ct *client.Contact, summary string, stdout io.Writer, jsonMode bool) int {
	if jsonMode {
		env := envelope.Success(ct, summary, []envelope.Breadcrumb{
			{Action: "update", Cmd: fmt.Sprintf("haij contacts update %s --name <name>", ct.ID)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, safe(summary))
	fmt.Fprintf(stdout, "id:               %s\n", safe(ct.ID))
	fmt.Fprintf(stdout, "email:            %s\n", str(ct.Email))
	fmt.Fprintf(stdout, "phone:            %s\n", str(ct.Phone))
	fmt.Fprintf(stdout, "name:             %s\n", str(ct.DisplayName))
	fmt.Fprintf(stdout, "preferred_locale: %s\n", str(ct.PreferredLocale))
	fmt.Fprintf(stdout, "email_marketing:  %s\n", safe(ct.Consent.EmailMarketing))
	fmt.Fprintf(stdout, "tags:             %s\n", tagList(ct.Tags))
	fmt.Fprintf(stdout, "traits:           %s\n", traitsLine(ct.Traits))
	ids := make([]string, 0, len(ct.Identifiers))
	for _, x := range ct.Identifiers {
		ids = append(ids, safe(x.Kind)+"="+safe(x.Value))
	}
	fmt.Fprintf(stdout, "identifiers:      %s\n", strings.Join(ids, ", "))
	return 0
}

// emitError is cmdutil.EmitClientError with what to do next for the
// contacts-specific answers.
func emitError(err error, stdout, stderr io.Writer, jsonMode bool) int {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	hint := ""
	if apiErr.Status == 403 && strings.Contains(apiErr.Message, "contacts scope") {
		hint = " Use a key with the contacts scope: create one in haij under Settings → API keys " +
			"(haij apikeys create can only give a new key scopes the calling key holds)."
	}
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

// tagList renders a contact's tags for the terminal: "-" for none.
func tagList(tags []string) string {
	if len(tags) == 0 {
		return "-"
	}
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = safe(t)
	}
	return strings.Join(out, ", ")
}

// traitsLine renders a contact's traits as one line of JSON ("-" for
// none). encoding/json escapes control characters; safe catches the
// bidi overrides it leaves.
func traitsLine(traits map[string]any) string {
	if len(traits) == 0 {
		return "-"
	}
	b, err := json.Marshal(traits)
	if err != nil {
		return "-"
	}
	return safe(string(b))
}

// str renders a nullable server field for the terminal. Contact fields
// can be typed by anyone into a public form, so every one goes through
// cmdutil.TerminalSafe.
func str(p *string) string {
	if p == nil || *p == "" {
		return "-"
	}
	return safe(*p)
}

func safe(s string) string { return cmdutil.TerminalSafe(s) }

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

const helpText = `haij contacts — contacts and email_marketing consent (needs the contacts scope)

Subcommands:
  list               List contacts; --email / --external-id match one exactly, --tag a tag's
                     name in any case, --consent granted|withdrawn|denied (a consent-filtered
                     page can be short with more to come: follow the cursor)
  count              Count the contacts the same filters match (every contact without one)
  get                Fetch a contact with its identifiers and consent state
  upsert             Find or create a contact by --email, --external-id or --phone
  update             Change a contact's --name, --phone or --locale ("" clears), or merge
                     --traits '<json object>' into its traits: a key sent is set, a key sent
                     as null is removed ('{"old_key":null}'), a nested object is replaced
                     whole, every other key stays
  tag add            Put a tag on a contact by name: <contact_id> <name> (quote a name with
                     spaces). Any letter case reuses the company's tag; a new name creates
                     it (1-50 characters). Needs the write scope too
  tag remove         Take a tag off a contact by name, in any letter case; the tag itself
                     stays. Succeeds whether or not the contact carried it
  consent grant      Record an attested email_marketing grant (--basis, --statement,
                     --obtained-at and an explicit --acknowledge)
  consent withdraw   Withdraw email_marketing consent (idempotent)

The API never deletes, merges or exports contacts; do that in haij.
`
