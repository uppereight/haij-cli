// Package envcmd implements the `haij env ...` subcommand family.
//
// Today the only subcommand is `env pull` (spec 30 test #17): a
// sanitized dump of the tenant's developer configuration to stdout,
// with the sending domain, Reviews and email-layout state since
// haij#2558 and the site setup (company key, allowed domains, consent,
// tags) since haij#2569. Since haij#2986 it also carries whether an
// app's setup is done, the addresses of the pages where apps and tags
// are changed, which loader script the site needs, and haij's warnings
// about the setup. Since haij#3193 it says which apps have an update
// that waits for an Owner or Admin, and where they install or approve it.
// The contract is regression-tested both server-side (the controller
// in app/app/controllers/api/v1/env_controller.rb) and client-side
// (this package) — credentials, OAuth secrets, and HMAC signing
// secrets MUST NEVER appear in the output.
//
// Output formats:
//
//   - default: a human-friendly key:value dump suitable for `cat`
//     into a Kubernetes ConfigMap or `tee` to a `.env` template.
//   - --json:  the basecamp envelope with the raw Env payload as
//     `data` and copy-pastable breadcrumbs.
package envcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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

// ClientFactory builds a *client.Client from a profile. Production
// uses DefaultFactory; tests inject httptest-backed factories.
type ClientFactory func(p *profile.Profile, profileName string) *client.Client

// DefaultFactory creates a stock client.Client from the resolved
// profile.
func DefaultFactory(p *profile.Profile, profileName string) *client.Client {
	return client.New(client.Config{
		BaseURL:     p.BaseURL,
		Token:       p.Token,
		CompanyID:   p.CompanyID,
		ProfileName: profileName,
	})
}

// Run dispatches `haij env <sub>` after profile resolution.
// globalProfileFlag carries the value of --profile parsed by the outer
// driver (interleaved-flag handling lives in cmd/haij/main.go).
func Run(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer) int {
	return RunWith(args, globalProfileFlag, jsonMode, stdout, stderr, DefaultFactory)
}

// RunWith is the testable entry point. Tests pass a ClientFactory that
// returns an httptest-backed client.
func RunWith(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	args, globalProfileFlag, jsonMode = stripCommonFlags(args, globalProfileFlag, jsonMode)

	if len(args) == 0 {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	switch {
	case cmdutil.IsHelpFlag(args[0]):
		fmt.Fprint(stdout, helpText)
		return 0
	case args[0] == "pull":
		if cmdutil.WantsHelp(args[1:]) {
			fmt.Fprint(stdout, helpText)
			return 0
		}
		return runPull(args[1:], globalProfileFlag, jsonMode, stdout, stderr, factory)
	case args[0] == "domains" || args[0] == "consent" || args[0] == "tags":
		return runSite(args, globalProfileFlag, jsonMode, stdout, stderr, factory)
	}

	fmt.Fprintf(stderr, "haij env: unknown subcommand %q\n", args[0])
	return 2
}

// runPull resolves the active profile, runs the 24h entitlement
// preflight, and fetches /api/v1/env for the snapshot.
func runPull(args []string, globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) int {
	for _, a := range args {
		if a == "--json" {
			jsonMode = true
		}
	}

	c, exit, ok := clientFor(globalProfileFlag, jsonMode, stdout, stderr, factory)
	if !ok {
		return exit
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pulled, err := c.EnvPull(ctx)
	if err != nil {
		return emitClientError(err, stdout, stderr, jsonMode)
	}

	if jsonMode {
		summary := fmt.Sprintf("%d api key(s), %d webhook(s), %d plugin(s)", len(pulled.APIKeys), len(pulled.Webhooks), len(pulled.Plugins))
		if pulled.Tags != nil {
			summary += fmt.Sprintf(", %d tag(s)", len(pulled.Tags))
		}
		if note := consentNote(pulled); note != "" {
			summary += "; " + note
		}
		for _, w := range pulled.Warnings {
			summary += "; warning: " + w.Message
		}
		env := envelope.Success(
			pulled,
			summary,
			[]envelope.Breadcrumb{
				{Action: "list api keys", Cmd: "haij apikeys list --json"},
				{Action: "list webhooks", Cmd: "haij webhooks list --json"},
				{Action: "tail webhook deliveries", Cmd: "haij webhooks list --json | jq '.data[].id' | head -1"},
			},
		)
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	// The message ends with the warning's address, so nothing follows it.
	// An empty list is no all-clear, so it prints nothing.
	for _, w := range pulled.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", safe(w.Message))
	}
	renderTextDump(stdout, pulled)
	return 0
}

// clientFor resolves the active profile, refuses one with no token, and
// runs the 24h entitlement preflight; ok=false means return exit.
func clientFor(globalProfileFlag string, jsonMode bool, stdout, stderr io.Writer, factory ClientFactory) (*client.Client, int, bool) {
	p, cfg, res, err := profile.LoadAndResolve(profile.ResolveOptions{
		Flag: globalProfileFlag,
		Env:  os.Getenv("HAIJ_PROFILE"),
	})
	if err != nil {
		return nil, authcmd.EmitProfileError(err, stdout, stderr, jsonMode), false
	}
	if !p.Authenticated() {
		env := envelope.Failure(
			"profile_not_authenticated",
			fmt.Sprintf("profile %q has no token; run `haij auth login --profile %s`", res.Name, envelope.ProfileWord(res.Name)),
			map[string]string{"profile": res.Name},
		)
		env.Breadcrumbs = []envelope.Breadcrumb{
			{Action: "login", Cmd: fmt.Sprintf("haij auth login --profile %s --api-key <token>", envelope.ProfileWord(res.Name))},
		}
		return nil, emit(env, stdout, stderr, jsonMode, 1), false
	}
	c := factory(p, res.Name)
	if exit, ok := preflightEntitlements(c, cfg, res.Name, stdout, stderr, jsonMode); !ok {
		return nil, exit, false
	}
	return c, 0, true
}

// preflightEntitlements mirrors formscmd.preflightEntitlements so the
// 24h gate (#14) and the warn-and-proceed branch (#15) cover env pull
// too. Returns (exitCode, ok); when ok=false the caller must return
// exitCode immediately.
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
	env := envelope.Failure("entitlement_check_failed", err.Error(), nil)
	env.Breadcrumbs = []envelope.Breadcrumb{
		{Action: "diagnose", Cmd: "haij doctor"},
	}
	return emit(env, stdout, stderr, jsonMode, 1), false
}

// stripCommonFlags pulls --profile / --json out of args. Returns
// (remaining args, profile, jsonMode).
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

// renderTextDump writes a human-friendly multi-section view. The
// per-section blocks line up via tabwriter so `haij env pull | cat`
// looks reasonable in a terminal AND in a Markdown code block.
func renderTextDump(out io.Writer, env *client.Env) {
	fmt.Fprintf(out, "plan: %s\n\n", env.Plan)

	fmt.Fprintln(out, "API Keys:")
	if len(env.APIKeys) == 0 {
		fmt.Fprintln(out, "  (none)")
	} else {
		tw := tabwriter.NewWriter(out, 2, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  LABEL\tPREFIX")
		for _, k := range env.APIKeys {
			fmt.Fprintf(tw, "  %s\t%s\n", k.Label, k.Prefix)
		}
		_ = tw.Flush()
	}
	fmt.Fprintln(out)

	fmt.Fprintln(out, "Webhooks:")
	if len(env.Webhooks) == 0 {
		fmt.Fprintln(out, "  (none)")
	} else {
		tw := tabwriter.NewWriter(out, 2, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  ID\tURL\tEVENTS\tENABLED")
		for _, w := range env.Webhooks {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%t\n", w.ID, w.URL, strings.Join(w.Events, ","), w.Enabled)
		}
		_ = tw.Flush()
	}
	fmt.Fprintln(out)

	fmt.Fprintln(out, "Plugins:")
	if len(env.Plugins) == 0 {
		fmt.Fprintln(out, "  (none)")
	} else {
		tw := tabwriter.NewWriter(out, 2, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  KEY\tNAME\tVERSION\tINSTALLED_AT\tSETUP\tSETTINGS_URL")
		for _, p := range env.Plugins {
			fmt.Fprintf(tw, "  %s\t%s\t%d\t%s\t%s\t%s\n", p.Key, p.Name, p.Version, p.InstalledAt, setupCell(p.SetupComplete), orDash(p.SettingsURL, "-"))
		}
		_ = tw.Flush()
		for _, p := range env.Plugins {
			if p.SetupComplete != nil && !*p.SetupComplete {
				line := safe(p.Name) + ": setup is not done"
				if p.SetupURL != nil && *p.SetupURL != "" {
					line += "; finish it at " + safe(*p.SetupURL)
				}
				fmt.Fprintf(out, "  %s\n", line)
			}
			if p.NewVersionWaiting != nil && *p.NewVersionWaiting {
				line := safe(p.Name) + ": an update waits for an Owner or Admin"
				if p.NewVersionURL != nil && *p.NewVersionURL != "" {
					line += "; install or approve it at " + safe(*p.NewVersionURL)
				}
				fmt.Fprintf(out, "  %s\n", line)
			}
		}
	}
	fmt.Fprintln(out)

	// haij#2558: the sending domain, Reviews and the email layout. A
	// server from before it sends none of them.
	fmt.Fprintln(out, "Sending domain:")
	if d := env.SendingDomain; d == nil {
		fmt.Fprintln(out, "  (not reported)")
	} else {
		fmt.Fprintf(out, "  domain:    %s\n", orDash(d.Domain, "(none)"))
		fmt.Fprintf(out, "  status:    %s\n", safe(d.Status))
		if d.Blocker != nil && *d.Blocker != "" {
			fmt.Fprintf(out, "  blocker:   %s\n", safe(*d.Blocker))
		}
		fmt.Fprintf(out, "  campaigns: %s\n", safe(d.Campaigns))
	}
	fmt.Fprintln(out)

	fmt.Fprintln(out, "Reviews:")
	if r := env.Reviews; r == nil {
		fmt.Fprintln(out, "  (off: the Reviews app is not installed and enabled)")
	} else {
		fmt.Fprintf(out, "  review_url: %s\n", orDash(r.ReviewURL, "(none: no location enabled)"))
		fmt.Fprintf(out, "  badge:      enabled=%t corner=%s placement=%s dismissible=%t\n",
			r.Badge.Enabled, safe(r.Badge.Corner), safe(r.Badge.Placement), r.Badge.Dismissible)
	}
	fmt.Fprintln(out)

	fmt.Fprintf(out, "email_layout_exists: %t\n", env.EmailLayoutExists)
	fmt.Fprintln(out)

	renderSiteSetup(out, env)
}

// renderSiteSetup prints what a site that embeds haij needs (haij#2569,
// #24): the loader's company key, the sites forms may be framed on, the
// consent banner, which loader script to use (haij#2986) and the tags. A
// server from before it sends none.
func renderSiteSetup(out io.Writer, env *client.Env) {
	fmt.Fprintln(out, "Site setup:")
	if env.CompanyKey == nil && env.AllowedDomains == nil && env.Consent == nil && env.Tags == nil {
		fmt.Fprintln(out, "  (not reported by this haij)")
		return
	}
	fmt.Fprintf(out, "  company_key:     %s\n", orDash(env.CompanyKey, "(not reported)"))
	switch {
	case env.AllowedDomains == nil:
		fmt.Fprintln(out, "  allowed_domains: (not reported)")
	case len(env.AllowedDomains) == 0:
		fmt.Fprintln(out, "  allowed_domains: (none: no outside site can frame a form)")
	default:
		ds := make([]string, len(env.AllowedDomains))
		for i, d := range env.AllowedDomains {
			ds[i] = safe(d)
		}
		fmt.Fprintf(out, "  allowed_domains: %s\n", strings.Join(ds, ", "))
	}
	switch c := env.Consent; {
	case c == nil:
		fmt.Fprintln(out, "  consent:         (not reported)")
	case c.Enabled:
		fmt.Fprintln(out, "  consent:         enabled (the site shows the cookie banner)")
	case c.Installed:
		fmt.Fprintln(out, "  consent:         installed, switched off (no banner)")
	default:
		fmt.Fprintln(out, "  consent:         not installed (no banner)")
	}
	if l := env.Loader; l != nil {
		advice := "the consent loader, first in <head>"
		if l.Async {
			advice = "the plain async loader.js is enough"
		}
		why := safe(l.Reason)
		if l.ScannedAt != nil && *l.ScannedAt != "" {
			why += ", scan of " + safe(*l.ScannedAt)
		}
		fmt.Fprintf(out, "  loader:          %s (%s)\n", advice, why)
	}
	fmt.Fprintln(out)

	fmt.Fprintln(out, "Tags:")
	switch {
	case env.Tags == nil:
		fmt.Fprintln(out, "  (not reported)")
	case len(env.Tags) == 0:
		fmt.Fprintln(out, "  (none)")
	default:
		tw := tabwriter.NewWriter(out, 2, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  KIND\tMEASUREMENT_ID\tCATEGORY\tSOURCE\tSRC\tRULES\tEDIT_URL")
		for _, t := range env.Tags {
			rules := "-"
			if t.RulesCount != nil {
				rules = strconv.Itoa(*t.RulesCount)
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\t%s\n", safe(t.Kind), orDash(t.MeasurementID, "-"), safe(t.Category), safe(t.Source), orDash(t.Src, "-"), rules, orDash(t.EditURL, "-"))
		}
		_ = tw.Flush()
	}
	if note := consentNote(env); note != "" {
		fmt.Fprintf(out, "\nnote: %s\n", note)
	}
}

// consentNote warns when the site loads tags but shows no consent
// banner: a visitor then has nothing to consent to, and a tag that
// waits for consent (Google Analytics among them) never fires. That
// cost a debugging round in #24.
func consentNote(env *client.Env) string {
	if len(env.Tags) == 0 || env.Consent == nil || env.Consent.Enabled {
		return ""
	}
	return "the site loads tags but the Consent app is not enabled, so it shows no banner and a tag that waits for consent never fires"
}

// setupCell says whether an app's setup is done. nil is "-": haij does
// not judge that app, which is not the same as "not done".
func setupCell(done *bool) string {
	switch {
	case done == nil:
		return "-"
	case *done:
		return "done"
	default:
		return "not done"
	}
}

func orDash(p *string, none string) string {
	if p == nil || *p == "" {
		return none
	}
	return safe(*p)
}

func safe(s string) string { return cmdutil.TerminalSafe(s) }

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

// emitClientError mirrors formscmd's mapping. Kept duplicated rather
// than hoisted into envelope/ to avoid an import cycle.
func emitClientError(err error, stdout, stderr io.Writer, jsonMode bool) int {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		env := envelope.Failure(apiErr.Code, apiErr.Message, nil)
		env.Breadcrumbs = []envelope.Breadcrumb{
			{Action: "diagnose", Cmd: "haij doctor"},
		}
		exit := 1
		if apiErr.Status == 401 {
			exit = 4
		}
		return emit(env, stdout, stderr, jsonMode, exit)
	}
	env := envelope.Failure("network_error", err.Error(), nil)
	env.Breadcrumbs = []envelope.Breadcrumb{
		{Action: "diagnose", Cmd: "haij doctor"},
	}
	return emit(env, stdout, stderr, jsonMode, 1)
}

const helpText = `haij env — tenant config and the site setup

Subcommands:
  pull    Print sanitized config to stdout (plan, api keys, webhooks, plugins, the
          sending domain and whether campaigns can be sent, Reviews, and whether
          the company email layout exists) and the site setup: the company key
          (the loader's data-company-key), the sites forms may be framed on,
          whether the consent banner is on, which loader script the site needs
          and why, and the tracking tags (kind, GA4 measurement ID, consent
          category, source, the address of the script a custom_script tag loads,
          its number of event rules, and the page where it is changed).
          Each plugin shows its settings page and whether its setup is done; "-"
          means haij does not judge it, not that something is missing. A line
          below the table names each app whose update waits for an Owner or
          Admin, and the page where they install or approve it; until then the
          app works as before. The pages are for Owners and Admins. haij's
          warnings about the setup go to stderr, and to data.warnings with
          --json; no warning is no all-clear
  domains add <domain>
          Let the forms be embedded on a site (and its subdomains); a URL is
          stored as its bare host. Already listed: nothing changes. A list as
          long as the plan allows is refused (domain_limit_reached, with
          details.limit and details.count)
  domains remove <domain>
          Stop a site from embedding the forms; a domain not on the list is
          fine too. Framed there, a form shows blank within a few seconds
  consent enable
          Turn the cookie consent banner on: installs the Cookie Consent app
          with its default banner if needed and switches it on. It never
          starts a charge: a plan without the app is forbidden (exit 3), one
          that would pay for it as an add-on payment_required (install it in
          haij, where its price shows). Switching it off is done in haij
  tags add --measurement-id <G-…>
          Make the site load Google Analytics 4 with that measurement ID,
          under the analytics consent category (with the banner on, it loads
          once a visitor allows analytics). The same ID again changes nothing;
          another adds a second tag. --kind is ga4, the only kind the API
          sets; changing or removing a tag is done in haij

  domains add, consent enable and tags add take --idempotency-key; none is
  derived, since haij answers a repeat by itself.

Common flags:
  --profile <name>   Override the active profile
  --json             Emit basecamp-style JSON envelope

Sanitization:
  Raw API tokens, OAuth secrets, and HMAC signing secrets are NEVER
  printed. api_keys entries are limited to {label, prefix} and webhooks
  to {id, url, events, enabled}.
`
