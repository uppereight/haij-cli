package envcmd

// The site setup writes (#24 items 5-7, haij#2762): allowed embed
// domains, the cookie consent banner and a GA4 tag. env pull reads all
// three.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
)

// siteArgs is what the site setup subcommands parse.
type siteArgs struct {
	value, kind, measurementID, idempotencyKey string
}

func parseSiteArgs(args []string) siteArgs {
	var a siteArgs
	for i := 0; i < len(args); i++ {
		s := args[i]
		switch {
		case s == "--measurement-id" && i+1 < len(args):
			a.measurementID = args[i+1]
			i++
		case strings.HasPrefix(s, "--measurement-id="):
			a.measurementID = strings.TrimPrefix(s, "--measurement-id=")
		case s == "--kind" && i+1 < len(args):
			a.kind = args[i+1]
			i++
		case strings.HasPrefix(s, "--kind="):
			a.kind = strings.TrimPrefix(s, "--kind=")
		case s == "--idempotency-key" && i+1 < len(args):
			a.idempotencyKey = args[i+1]
			i++
		case strings.HasPrefix(s, "--idempotency-key="):
			a.idempotencyKey = strings.TrimPrefix(s, "--idempotency-key=")
		case !strings.HasPrefix(s, "--") && a.value == "":
			a.value = s
		}
	}
	return a
}

// siteRun is one site setup subcommand: its arguments after the verb,
// then the outer driver's profile, output mode and writers.
type siteRun func(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int

// runSite dispatches `env domains|consent|tags <verb>`. Each subcommand
// checks its arguments before resolving the profile, so a refused line
// sends nothing.
func runSite(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	if len(args) < 2 || cmdutil.IsHelpFlag(args[1]) || cmdutil.WantsHelp(args[2:]) {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	runs := map[string]siteRun{
		"domains add":    runDomainsAdd,
		"domains remove": runDomainsRemove,
		"consent enable": runConsentEnable,
		"tags add":       runTagsAdd,
	}
	run, ok := runs[args[0]+" "+args[1]]
	if !ok {
		fmt.Fprintf(stderr, "haij env %s: unknown subcommand %q\n", args[0], args[1])
		return 2
	}
	return run(args[2:], globalProfileFlag, jsonMode, stdout, stderr, factory)
}

func usageError(code, msg string, stdout, stderr io.Writer, jsonMode bool) int {
	return emit(envelope.Failure(code, msg, nil), stdout, stderr, jsonMode, 2)
}

var checkCrumb = envelope.Breadcrumb{Action: "check the site setup", Cmd: "haij env pull"}

func siteContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func runDomainsAdd(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	a := parseSiteArgs(args)
	if strings.TrimSpace(a.value) == "" {
		return usageError("missing_domain", "haij env domains add requires <domain>, e.g. shop.example.com", stdout, stderr, jsonMode)
	}
	c, exit, ok := clientFor(globalProfileFlag, jsonMode, stdout, stderr, factory)
	if !ok {
		return exit
	}
	ctx, cancel := siteContext()
	defer cancel()
	replay := &cmdutil.Replay{Check: "haij env pull"}
	res, err := c.AddAllowedDomain(client.WithResponseInfo(ctx, &replay.Info), a.value, a.idempotencyKey)
	if err != nil {
		var crumbs []envelope.Breadcrumb
		if isCode(err, "domain_limit_reached") {
			crumbs = []envelope.Breadcrumb{checkCrumb, {Action: "remove a domain", Cmd: "haij env domains remove <domain>"}}
		}
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, crumbs)
	}
	summary := fmt.Sprintf("Added %s to the allowed domains; published forms answer there within a few seconds", res.Domain)
	if !res.Added {
		summary = fmt.Sprintf("%s was already an allowed domain; nothing changed", res.Domain)
	}
	return emitSite(res, summary, replay, func() {
		fmt.Fprintf(stdout, "allowed_domains: %s\n", joinSafe(res.AllowedDomains))
	}, stdout, stderr, jsonMode)
}

func runDomainsRemove(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	a := parseSiteArgs(args)
	if strings.TrimSpace(a.value) == "" {
		return usageError("missing_domain", "haij env domains remove requires <domain>", stdout, stderr, jsonMode)
	}
	c, exit, ok := clientFor(globalProfileFlag, jsonMode, stdout, stderr, factory)
	if !ok {
		return exit
	}
	ctx, cancel := siteContext()
	defer cancel()
	if err := c.RemoveAllowedDomain(ctx, a.value); err != nil {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	summary := fmt.Sprintf("%s is not an allowed domain (any more); a form framed there shows blank within a few seconds", safe(a.value))
	return emitSite(map[string]any{"domain": a.value, "removed": true}, summary, nil, nil, stdout, stderr, jsonMode)
}

func runConsentEnable(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	a := parseSiteArgs(args)
	c, exit, ok := clientFor(globalProfileFlag, jsonMode, stdout, stderr, factory)
	if !ok {
		return exit
	}
	ctx, cancel := siteContext()
	defer cancel()
	replay := &cmdutil.Replay{Check: "haij env pull"}
	res, err := c.EnableConsent(client.WithResponseInfo(ctx, &replay.Info), a.idempotencyKey)
	if err != nil {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, []envelope.Breadcrumb{checkCrumb})
	}
	summary := "The cookie consent banner is on"
	if res.InstalledNow {
		summary = "Installed the Cookie Consent app with its default banner and switched it on; edit its texts and design in haij"
	}
	return emitSite(res, summary, replay, nil, stdout, stderr, jsonMode)
}

func runTagsAdd(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	a := parseSiteArgs(args)
	switch {
	case a.kind != "" && a.kind != "ga4":
		return usageError("validation_failed", fmt.Sprintf("--kind=%q: only ga4 tags are set over the API; add other tags in haij", a.kind), stdout, stderr, jsonMode)
	case strings.TrimSpace(a.measurementID) == "":
		return usageError("missing_measurement_id", "haij env tags add requires --measurement-id <G-…>, the GA4 measurement ID", stdout, stderr, jsonMode)
	}
	c, exit, ok := clientFor(globalProfileFlag, jsonMode, stdout, stderr, factory)
	if !ok {
		return exit
	}
	ctx, cancel := siteContext()
	defer cancel()
	replay := &cmdutil.Replay{Check: "haij env pull"}
	res, err := c.AddGA4Tag(client.WithResponseInfo(ctx, &replay.Info), a.measurementID, a.idempotencyKey)
	if err != nil {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	id := orDash(res.MeasurementID, a.measurementID)
	summary := fmt.Sprintf("Added GA4 tag %s (consent category %s)", id, safe(res.Category))
	if !res.Added {
		summary = fmt.Sprintf("The site already had GA4 tag %s; nothing changed, or it was switched on again", id)
	}
	return emitSite(res, summary, replay, nil, stdout, stderr, jsonMode)
}

// emitSite prints a site setup answer: the envelope with --json, else
// the summary and, when given, more lines.
func emitSite(data any, summary string, replay *cmdutil.Replay, more func(), stdout, stderr io.Writer, jsonMode bool) int {
	if jsonMode {
		env := envelope.Success(data, summary, []envelope.Breadcrumb{checkCrumb})
		replay.Mark(&env)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintln(stdout, summary)
	if more != nil {
		more()
	}
	return 0
}

func joinSafe(xs []string) string {
	if len(xs) == 0 {
		return "(none)"
	}
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = safe(x)
	}
	return strings.Join(out, ", ")
}

func isCode(err error, code string) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}
