// Package layoutcmd implements `haij layout`: the company email layout
// over /api/v1/email_layout. get reads it (haij#2558); create, update and
// blocks write it (haij#2774). The layout's design and its header and
// footer blocks wrap every email template with use_company_layout. A
// workspace has at most one; the read answers 404 while it has none and
// never makes one: create (or the app's email builder) does.
package layoutcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/templatescmd"
)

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
	var run func(c *client.Client) int
	rest := args[1:]
	switch args[0] {
	case "get":
		run = func(c *client.Client) int { return runGet(c, stdout, stderr, jsonMode) }
	case "create":
		run = func(c *client.Client) int { return runCreate(c, rest, stdout, stderr, jsonMode) }
	case "update":
		run = func(c *client.Client) int { return runUpdate(c, rest, stdout, stderr, jsonMode) }
	case "blocks":
		if len(rest) == 0 || cmdutil.IsHelpFlag(rest[0]) {
			fmt.Fprint(stdout, helpText)
			return 0
		}
		sub := rest[0]
		rest = rest[1:]
		switch sub {
		case "add":
			run = func(c *client.Client) int { return templatescmd.LayoutBlocksAdd(c, rest, stdout, stderr, jsonMode) }
		case "update":
			run = func(c *client.Client) int { return templatescmd.LayoutBlocksUpdate(c, rest, stdout, stderr, jsonMode) }
		case "move":
			run = func(c *client.Client) int { return templatescmd.LayoutBlocksMove(c, rest, stdout, stderr, jsonMode) }
		case "remove":
			run = func(c *client.Client) int { return templatescmd.LayoutBlocksRemove(c, rest, stdout, stderr, jsonMode) }
		default:
			fmt.Fprintf(stderr, "haij layout blocks: unknown subcommand %q\n", sub)
			return 2
		}
	default:
		fmt.Fprintf(stderr, "haij layout: unknown subcommand %q\n", args[0])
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
	return run(res.Client)
}

func runGet(c *client.Client, stdout, stderr io.Writer, jsonMode bool) int {
	l, err := c.GetEmailLayout(context.Background())
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			// No layout yet: say so, and what makes one. Exit 5 as for any 404.
			e := *apiErr
			e.Message = strings.TrimSpace(apiErr.Message) +
				" " + cmdutil.NextCmd("haij layout create") + " makes it (as haij's email builder does when it first opens the company layout); until then every template is sent as it is."
			return cmdutil.EmitClientError(&e, stdout, stderr, jsonMode, []envelope.Breadcrumb{
				{Action: "make it", Cmd: "haij layout create"},
				{Action: "check whether it exists", Cmd: "haij env pull --json | jq .data.email_layout_exists"},
			})
		}
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	return emitLayout(l, fmt.Sprintf("Company email layout %s: %d block%s (%s)", l.ID, len(l.Blocks), pluralS(len(l.Blocks)), zoneCounts(l.Blocks)), nil, stdout, stderr, jsonMode)
}

// runCreate is `haij layout create` (haij#2774): makes the layout as the
// app's email builder does on first open, or answers the one there is.
// No Idempotency-Key is derived: haij answers a repeat 200 by itself.
func runCreate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	key := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--idempotency-key" && i+1 < len(args):
			key = args[i+1]
			i++
		case strings.HasPrefix(a, "--idempotency-key="):
			key = strings.TrimPrefix(a, "--idempotency-key=")
		}
	}
	replay := &cmdutil.Replay{Check: "haij layout get"}
	l, made, err := c.CreateEmailLayout(client.WithResponseInfo(context.Background(), &replay.Info), key)
	if err != nil {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	summary := fmt.Sprintf("Made the company email layout %s: the workspace logo or name in the header, its name in the footer, a design that follows the brand", l.ID)
	if !made {
		summary = fmt.Sprintf("The workspace already has company email layout %s; nothing changed", l.ID)
	}
	return emitLayout(l, summary, replay, stdout, stderr, jsonMode)
}

// runUpdate is `haij layout update --design '<json>'` (haij#2774): the
// design is merged, a key replacing the stored one and null removing it.
func runUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	raw, set := "", false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--design" && i+1 < len(args):
			raw, set = args[i+1], true
			i++
		case strings.HasPrefix(a, "--design="):
			raw, set = strings.TrimPrefix(a, "--design="), true
		}
	}
	var design map[string]any
	if !set {
		return cmdutil.Emit(envelope.Failure("nothing_to_update", "haij layout update needs --design '<json>' (merged into the layout's design; null removes a key)", nil), stdout, stderr, jsonMode, 2)
	}
	if err := json.Unmarshal([]byte(raw), &design); err != nil || len(design) == 0 {
		return cmdutil.Emit(envelope.Failure("validation_failed", `--design must be a non-empty JSON object, e.g. '{"accent_color":"#0f766e"}' (null removes a key)`, nil), stdout, stderr, jsonMode, 2)
	}
	l, err := c.UpdateEmailLayout(context.Background(), design)
	if err != nil {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, []envelope.Breadcrumb{{Action: "check the layout", Cmd: "haij layout get"}})
	}
	return emitLayout(l, fmt.Sprintf("Updated the design of company email layout %s; every email sent in it uses the new design from its next send", l.ID), nil, stdout, stderr, jsonMode)
}

// emitLayout prints the layout: the envelope with --json, else its id,
// design and blocks, one line each, by zone and position.
func emitLayout(l *client.EmailLayout, summary string, replay *cmdutil.Replay, stdout, stderr io.Writer, jsonMode bool) int {
	if jsonMode {
		env := envelope.Success(l, summary, []envelope.Breadcrumb{
			{Action: "templates that use it", Cmd: "haij templates list --json | jq '.data[] | select(.use_company_layout)'"},
			{Action: "edit a footer block", Cmd: "haij layout blocks update <block_id> --body-html '<p>…</p>'"},
			{Action: "the brand a blank design value follows", Cmd: "haij brand get"},
		})
		replay.Mark(&env)
		out, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintln(stdout, summary)
	fmt.Fprintf(stdout, "id:         %s\n", l.ID)
	fmt.Fprintf(stdout, "design:     %s\n", designLine(l.Design))
	fmt.Fprintf(stdout, "blocks:     %d (%s)\n", len(l.Blocks), zoneCounts(l.Blocks))
	for _, row := range templatescmd.BlockRows(l.Blocks) {
		fmt.Fprintln(stdout, row)
	}
	fmt.Fprintf(stdout, "updated_at: %s\n", l.UpdatedAt)
	return 0
}

// zoneCounts renders "header 2, footer 1" from the blocks' zones.
func zoneCounts(blocks []map[string]any) string {
	if len(blocks) == 0 {
		return "none"
	}
	counts := map[string]int{}
	for _, b := range blocks {
		z, _ := b["zone"].(string)
		if z == "" {
			z = "?"
		}
		counts[z]++
	}
	// header before footer, anything else after, by name.
	order := func(z string) string {
		switch z {
		case "header":
			return "0"
		case "footer":
			return "1"
		}
		return "2" + z
	}
	names := make([]string, 0, len(counts))
	for z := range counts {
		names = append(names, z)
	}
	sort.Slice(names, func(i, j int) bool { return order(names[i]) < order(names[j]) })
	parts := make([]string, 0, len(names))
	for _, z := range names {
		parts = append(parts, fmt.Sprintf("%s %d", cmdutil.TerminalSafe(z), counts[z]))
	}
	return strings.Join(parts, ", ")
}

// designLine renders the layout's design on one line. An admin types
// these values, so the line goes through TerminalSafe.
func designLine(d map[string]any) string {
	if len(d) == 0 {
		return "(none set; follows the workspace brand)"
	}
	b, err := json.Marshal(d)
	if err != nil {
		return "-"
	}
	return cmdutil.TerminalSafe(string(b))
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

const helpText = `haij layout — the company email layout

Subcommands:
  get    Print the layout: its design and its header and footer blocks (with
         their ids), which wrap every email template with use_company_layout (the
         layout's design is then the one sent). Exits 5 (not_found) while the
         workspace has no layout; the read never makes one.
  create Make the layout as haij's email builder does when it first opens it: the
         workspace logo or name in the header, its name in the footer, a design
         that follows the brand. A layout that exists is answered unchanged. A
         template made before then is put in it with
         haij templates update <id> --use-company-layout true
  update --design '<json>'
         Merge into the layout's design (a key replaces the stored one, null
         removes it, so that setting follows the brand again). Its zones are
         header and footer only, template_style stays styled, and tracking is
         each template's own: changing those is validation_failed
  blocks add|update|move|remove
         The header and footer blocks, as haij templates blocks edits a
         template's (no <template_id>): add --zone header|footer --type <type>
         [--parent-block-id B [--column-index N]] [--position N] [--locale L]
         [--content '<json>'] [--body-html H] [--style '<json>']; update <block_id>
         (content and style merge); move <block_id> --position N /
         --parent-block-id / --top-level; remove <block_id>, with any blocks
         inside it. --locale is one of the layout's languages (en, sv and de for
         a layout haij made); a body block is refused

Every change reaches every email sent in the layout from its next send or
preview, campaigns already scheduled included; nothing asks first.
create, and blocks add, take --idempotency-key; none is derived.

Common flags:
  --profile <name>   Override the active profile
  --json             Emit basecamp-style JSON envelope
`
