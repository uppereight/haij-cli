// Package brandcmd implements `haij brand get`: the workspace brand over
// GET /api/v1/brand (haij#2558), exactly as the SDK manifest serves it,
// plus the logo URL. It reads only; the brand is set in the app.
package brandcmd

import (
	"context"
	"encoding/json"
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
		fmt.Fprintf(stderr, "haij brand: unknown subcommand %q\n", args[0])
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
	b, err := c.GetBrand(context.Background())
	if err != nil {
		return cmdutil.EmitClientError(err, stdout, stderr, jsonMode, nil)
	}
	if jsonMode {
		env := envelope.Success(b,
			fmt.Sprintf("Brand: %d core token%s, %d plugin%s", len(tokens(b.Core)), pluralS(len(tokens(b.Core))), len(b.Plugins), pluralS(len(b.Plugins))),
			[]envelope.Breadcrumb{
				{Action: "company email layout", Cmd: "haij layout get"},
				{Action: "list email templates", Cmd: "haij templates list"},
			})
		out, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	render(stdout, b)
	return 0
}

// tokens is the core map without components, which render on their own.
func tokens(core map[string]any) []string {
	keys := make([]string, 0, len(core))
	for k := range core {
		if k != "components" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// render prints the brand for a person: the logo, each core token set,
// each component on one line, and the plugins that draw on the brand.
// An admin sets these values, so every one goes through TerminalSafe.
func render(out io.Writer, b *client.Brand) {
	logo := "(none)"
	if b.LogoURL != nil && *b.LogoURL != "" {
		logo = cmdutil.TerminalSafe(*b.LogoURL)
	}
	fmt.Fprintf(out, "logo_url: %s\n", logo)

	keys := tokens(b.Core)
	fmt.Fprintln(out, "core:")
	if len(keys) == 0 {
		fmt.Fprintln(out, "  (no token set: the blank brand)")
	}
	for _, k := range keys {
		fmt.Fprintf(out, "  %s: %s\n", k, value(b.Core[k]))
	}
	if comps, ok := b.Core["components"].(map[string]any); ok && len(comps) > 0 {
		fmt.Fprintln(out, "components:")
		names := make([]string, 0, len(comps))
		for k := range comps {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			fmt.Fprintf(out, "  %s: %s\n", k, value(comps[k]))
		}
	}

	plugins := make([]string, 0, len(b.Plugins))
	for k := range b.Plugins {
		plugins = append(plugins, cmdutil.TerminalSafe(k))
	}
	sort.Strings(plugins)
	if len(plugins) == 0 {
		fmt.Fprintln(out, "plugins: (none)")
	} else {
		fmt.Fprintf(out, "plugins: %s (their values: %s)\n", strings.Join(plugins, ", "), cmdutil.NextCmd("haij brand get --json"))
	}
}

// value renders a token: a string as it is, anything else as compact JSON.
func value(v any) string {
	if s, ok := v.(string); ok {
		return cmdutil.TerminalSafe(s)
	}
	b, err := json.Marshal(v)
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

const helpText = `haij brand — the workspace brand (read-only)

Subcommands:
  get    Print the brand as the SDK manifest serves it: the core design tokens that
         are set (accent, text, background, font, radius, …), the resolved button,
         input and card components, each enabled plugin's brand values, and logo_url.
         A token never set is absent. Set the brand in haij.

Common flags:
  --profile <name>   Override the active profile
  --json             Emit basecamp-style JSON envelope
`
