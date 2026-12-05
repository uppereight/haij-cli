// Package layoutcmd implements `haij layout get`: the company email
// layout over GET /api/v1/email_layout (haij#2558). The layout's design
// and its header and footer blocks wrap every email template with
// use_company_layout. A workspace has at most one; the read answers 404
// while it has none and never makes one (the app does, when its email
// builder first opens the layout).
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
	if args[0] != "get" {
		fmt.Fprintf(stderr, "haij layout: unknown subcommand %q\n", args[0])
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
	return runGet(res.Client, stdout, stderr, jsonMode)
}

func runGet(c *client.Client, stdout, stderr io.Writer, jsonMode bool) int {
	l, err := c.GetEmailLayout(context.Background())
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			// No layout yet: say so, and what makes one. Exit 5 as for any 404.
			e := *apiErr
			e.Message = strings.TrimSpace(apiErr.Message) +
				" haij makes it when the email builder first opens the company layout; until then every template is sent as it is."
			return cmdutil.EmitClientError(&e, stdout, stderr, jsonMode, []envelope.Breadcrumb{
				{Action: "check whether it exists", Cmd: "haij env pull --json | jq .data.email_layout_exists"},
			})
		}
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	zones := zoneCounts(l.Blocks)
	if jsonMode {
		env := envelope.Success(l,
			fmt.Sprintf("Company email layout %s: %d block%s (%s)", l.ID, len(l.Blocks), pluralS(len(l.Blocks)), zones),
			[]envelope.Breadcrumb{
				{Action: "templates that use it", Cmd: "haij templates list --json | jq '.data.data[] | select(.use_company_layout)'"},
				{Action: "the brand a blank design value follows", Cmd: "haij brand get"},
			})
		out, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	fmt.Fprintf(stdout, "id:         %s\n", l.ID)
	fmt.Fprintf(stdout, "design:     %s\n", designLine(l.Design))
	fmt.Fprintf(stdout, "blocks:     %d (%s)\n", len(l.Blocks), zones)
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

const helpText = `haij layout — the company email layout (read-only)

Subcommands:
  get    Print the layout: its design and its header and footer blocks, which wrap
         every email template with use_company_layout (the layout's design is then
         the one sent). Exits 5 (not_found) while the workspace has no layout; the
         read never makes one. Edit it in haij's email builder.

Common flags:
  --profile <name>   Override the active profile
  --json             Emit basecamp-style JSON envelope
`
