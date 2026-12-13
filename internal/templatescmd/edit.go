package templatescmd

// Editing a DRAFT email template over the API (#66, haij#2582):
//
//	haij templates update <id> [--locale L] [--name N] [--subject S] [--design '<json>']
//	                      [--use-company-layout true|false] [--form-id F] [--json]
//	haij templates blocks add <id> --zone Z --type T [--position N] [--locale L]
//	                      [--content '<json>'] [--body-html H] [--style '<json>']
//	                      [--parent-block-id B [--column-index N]]
//	                      [--idempotency-key K] [--json]
//	haij templates blocks update <id> <block_id> [--position N] [--locale L]
//	                      [--content '<json>'] [--body-html H] [--style '<json>']
//	                      [--parent-block-id B] [--column-index N] [--top-level] [--json]
//	haij templates blocks move <id> <block_id> [--position N] [--parent-block-id B]
//	                      [--column-index N] [--top-level] [--json]
//	haij templates blocks remove <id> <block_id> [--json]
//	haij templates locales add <id> <locale> [--json]
//
// Only drafts are edited: a published or archived template and a starter
// answer 422 invalid_state, and a template the AI is still writing 409
// generation_in_progress with Retry-After. Publishing, sending, deleting
// a template and removing a language stay in the app. The block commands
// also serve `haij layout blocks` on the company email layout (blockHost).
//
// No Idempotency-Key is derived for any of these. The PATCHes, the delete
// and the language add are state changes, where a replay would report a
// change that did not happen (#47); and two identical blocks are a fair
// request, so blocks add sends a key only when the caller gives one.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/cmdutil"
	"github.com/uppereight/haij-cli/internal/envelope"
	"github.com/uppereight/haij-cli/internal/templatecheck"
)

// A --locale is passed to haij as given: haij answers an unknown one,
// `ar` included since haij#2609, with 422 and the languages it takes
// ("must be one of: en, es, …"), and the edits take any language the
// template already has. No language list is kept here.

// flags is one subcommand's arguments: positionals, and each flag's last
// value ("" for a bare one), keyed by the flag's name. valued names the
// flags that take a value, each as its "--x=" literal: "--x=v" is read
// by that prefix, and "--x v" consumes v instead of leaving it
// positional. A value flag with no value after it is noted in missing,
// never read as "": a bare trailing --form-id must not unlink the form.
// main's unknown-flag check (#24) has refused any flag the catalogue does
// not list before this runs.
type flags struct {
	pos     []string
	values  map[string]string
	missing string
}

func parseFlags(args []string, valued ...string) flags {
	f := flags{values: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		matched := false
		for _, v := range valued {
			name := strings.TrimSuffix(v, "=")
			switch {
			case strings.HasPrefix(a, v):
				f.values[name] = strings.TrimPrefix(a, v)
			case a == name && i+1 < len(args):
				f.values[name] = args[i+1]
				i++
			case a == name:
				f.missing = name
			default:
				continue
			}
			matched = true
			break
		}
		switch {
		case matched:
		case strings.HasPrefix(a, "--"):
			f.values[a] = ""
		default:
			f.pos = append(f.pos, a)
		}
	}
	return f
}

func (f flags) has(name string) bool { _, ok := f.values[name]; return ok }

// missingValue is the usage error for a value flag given no value; ok
// is false when there is one to emit.
func (f flags) missingValue(stdout, stderr io.Writer, jsonMode bool) (int, bool) {
	if f.missing == "" {
		return 0, true
	}
	return usageError("validation_failed", fmt.Sprintf("%s needs a value", f.missing), stdout, stderr, jsonMode), false
}

// usageError is exit 2 with code and message, before any request.
func usageError(code, message string, stdout, stderr io.Writer, jsonMode bool) int {
	return cmdutil.Emit(envelope.Failure(code, message, nil), stdout, stderr, jsonMode, 2)
}

// jsonObject reads a --content, --style or --design value: a JSON object,
// whose null values are kept (they remove a key).
func jsonObject(name, raw string) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return nil, fmt.Errorf("%s must be a JSON object, e.g. '{\"key\":\"value\"}' (null removes a key)", name)
	}
	return m, nil
}

// position reads --position: a whole number of 0 or more.
func position(raw string) (*int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return nil, fmt.Errorf("--position=%q must be a whole number of 0 or more (0 is first; past the end is last)", raw)
	}
	return &n, nil
}

func runUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parseFlags(args, "--id=", "--locale=", "--name=", "--subject=", "--design=", "--use-company-layout=", "--form-id=")
	if exit, ok := f.missingValue(stdout, stderr, jsonMode); !ok {
		return exit
	}
	id := f.values["--id"]
	if id == "" && len(f.pos) > 0 {
		id = f.pos[0]
	}
	if id == "" {
		return usageError("missing_template_id", "haij templates update requires <template_id>", stdout, stderr, jsonMode)
	}
	in := client.EmailTemplateUpdateInput{Locale: f.values["--locale"]}
	if f.has("--name") {
		v := f.values["--name"]
		in.Name = &v
	}
	if f.has("--subject") {
		v := f.values["--subject"]
		in.Subject = &v
	}
	if f.has("--form-id") {
		v := f.values["--form-id"] // "" unlinks the form
		in.FormID = &v
	}
	switch v := f.values["--use-company-layout"]; {
	case !f.has("--use-company-layout"):
	case v == "true" || v == "false":
		b := v == "true"
		in.UseCompanyLayout = &b
	default:
		return usageError("validation_failed", fmt.Sprintf("--use-company-layout=%q must be true or false", v), stdout, stderr, jsonMode)
	}
	if f.has("--design") {
		d, err := jsonObject("--design", f.values["--design"])
		if err != nil {
			return usageError("validation_failed", err.Error(), stdout, stderr, jsonMode)
		}
		in.Design = d
	}
	if in.Empty() {
		return usageError("nothing_to_update",
			"haij templates update needs --name, --subject, --design, --use-company-layout or --form-id", stdout, stderr, jsonMode)
	}

	t, err := c.UpdateEmailTemplate(context.Background(), id, in)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	view := templatecheck.ViewOf(t)
	summary := fmt.Sprintf("Updated draft template %s", t.ID)
	if jsonMode {
		env := envelope.Success(view, summary+templatecheck.Summary(view.Warnings), []envelope.Breadcrumb{
			{Action: "preview", Cmd: fmt.Sprintf("haij templates preview %s", t.ID)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, summary)
	renderTemplate(stdout, t)
	templatecheck.Print(stderr, view.Warnings)
	return 0
}

// blockInput reads the flags a block create and update share.
func blockInput(f flags) (client.EmailTemplateBlockInput, error) {
	in := client.EmailTemplateBlockInput{Locale: f.values["--locale"]}
	if f.has("--position") {
		p, err := position(f.values["--position"])
		if err != nil {
			return in, err
		}
		in.Position = p
	}
	for _, o := range []struct {
		flag string
		dst  *map[string]any
	}{{"--content", &in.Content}, {"--style", &in.Style}} {
		if !f.has(o.flag) {
			continue
		}
		m, err := jsonObject(o.flag, f.values[o.flag])
		if err != nil {
			return in, err
		}
		if len(m) > 0 {
			*o.dst = m
		}
	}
	if f.has("--body-html") {
		v := f.values["--body-html"]
		in.BodyHTML = &v
	}
	// Inside a Columns or Dynamic content block (haij#2773): a blank
	// --parent-block-id is refused rather than read as the top level,
	// which --top-level names.
	if f.has("--parent-block-id") {
		v := strings.TrimSpace(f.values["--parent-block-id"])
		if v == "" {
			return in, fmt.Errorf("--parent-block-id needs the id of a Columns or Dynamic content block; --top-level moves a block out of one")
		}
		in.ParentBlockID = &v
	}
	if f.has("--column-index") {
		n, err := strconv.Atoi(strings.TrimSpace(f.values["--column-index"]))
		if err != nil || n < 0 {
			return in, fmt.Errorf("--column-index=%q must be a whole number of 0 or more (a column, or a Dynamic content variant's place)", f.values["--column-index"])
		}
		in.ColumnIndex = &n
	}
	in.TopLevel = f.has("--top-level")
	switch {
	case in.TopLevel && in.ParentBlockID != nil:
		return in, fmt.Errorf("--parent-block-id and --top-level contradict each other: give one")
	case in.TopLevel && in.ColumnIndex != nil:
		return in, fmt.Errorf("--column-index has no meaning with --top-level: a top-level block has no column")
	}
	return in, nil
}

// blockHost is where blocks live: a draft template (id) or the company
// email layout (haij#2774). The blocks commands are the same for both;
// only the routes, the words and the check command differ. The calls are
// plain functions, not methods, so the catalogue test's walk sees which
// client methods each command reaches.
type blockHost struct {
	layout bool
	id     string // the template id; empty for the layout
}

func (h blockHost) cmd() string {
	if h.layout {
		return "haij layout blocks"
	}
	return "haij templates blocks"
}

func (h blockHost) name() string {
	if h.layout {
		return "the company email layout"
	}
	return "template " + h.id
}

func (h blockHost) check() envelope.Breadcrumb {
	if h.layout {
		return envelope.Breadcrumb{Action: "check the layout", Cmd: "haij layout get"}
	}
	return envelope.Breadcrumb{Action: "check the template", Cmd: fmt.Sprintf("haij templates get %s", h.id)}
}

func createBlock(c *client.Client, h blockHost, ctx context.Context, in client.EmailTemplateBlockInput, key string) (*client.EmailTemplateBlock, error) {
	if h.layout {
		return c.CreateEmailLayoutBlock(ctx, in, key)
	}
	return c.CreateEmailTemplateBlock(ctx, h.id, in, key)
}

func updateBlockCall(c *client.Client, h blockHost, ctx context.Context, blockID string, in client.EmailTemplateBlockInput) (*client.EmailTemplateBlock, error) {
	if h.layout {
		return c.UpdateEmailLayoutBlock(ctx, blockID, in)
	}
	return c.UpdateEmailTemplateBlock(ctx, h.id, blockID, in)
}

func removeBlockCall(c *client.Client, h blockHost, ctx context.Context, blockID string) error {
	if h.layout {
		return c.DeleteEmailLayoutBlock(ctx, blockID)
	}
	return c.DeleteEmailTemplateBlock(ctx, h.id, blockID)
}

// hostArgs takes the host from the positionals: a template's id first,
// nothing for the layout. ok is false when a template id is missing.
func hostArgs(layout bool, pos []string) (blockHost, []string, bool) {
	if layout {
		return blockHost{layout: true}, pos, true
	}
	if len(pos) == 0 {
		return blockHost{}, nil, false
	}
	return blockHost{id: pos[0]}, pos[1:], true
}

func runBlocksAdd(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return blocksAdd(c, false, args, stdout, stderr, jsonMode)
}

func runBlocksUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return updateBlock(c, false, "update", args, stdout, stderr, jsonMode)
}

func runBlocksMove(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return updateBlock(c, false, "move", args, stdout, stderr, jsonMode)
}

func runBlocksRemove(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return removeBlock(c, false, args, stdout, stderr, jsonMode)
}

// LayoutBlocksAdd, LayoutBlocksUpdate, LayoutBlocksMove and
// LayoutBlocksRemove are `haij layout blocks …` (haij#2774): the
// template block commands on the company email layout's header and
// footer. layoutcmd dispatches to them.
func LayoutBlocksAdd(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return blocksAdd(c, true, args, stdout, stderr, jsonMode)
}

func LayoutBlocksUpdate(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return updateBlock(c, true, "update", args, stdout, stderr, jsonMode)
}

func LayoutBlocksMove(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return updateBlock(c, true, "move", args, stdout, stderr, jsonMode)
}

func LayoutBlocksRemove(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	return removeBlock(c, true, args, stdout, stderr, jsonMode)
}

func blocksAdd(c *client.Client, layout bool, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parseFlags(args, "--zone=", "--type=", "--position=", "--locale=", "--content=", "--body-html=", "--style=",
		"--parent-block-id=", "--column-index=", "--idempotency-key=")
	if exit, ok := f.missingValue(stdout, stderr, jsonMode); !ok {
		return exit
	}
	h, _, ok := hostArgs(layout, f.pos)
	if !ok {
		return usageError("missing_template_id", "haij templates blocks add requires <template_id>", stdout, stderr, jsonMode)
	}
	in, err := blockInput(f)
	if err != nil {
		return usageError("validation_failed", err.Error(), stdout, stderr, jsonMode)
	}
	if in.TopLevel {
		return usageError("validation_failed", "--top-level is for update: without --parent-block-id a new block is at its zone's top level", stdout, stderr, jsonMode)
	}
	in.Zone, in.BlockType = f.values["--zone"], f.values["--type"]
	zones := "header|body|footer"
	if layout {
		zones = "header|footer"
	}
	// A block put inside another takes that block's zone.
	if (in.Zone == "" && in.ParentBlockID == nil) || in.BlockType == "" {
		return usageError("validation_failed",
			fmt.Sprintf("%s add requires --zone %s (or --parent-block-id) and --type <block type> (text, heading, button, image, …)", h.cmd(), zones), stdout, stderr, jsonMode)
	}

	replay := &cmdutil.Replay{Check: h.check().Cmd}
	b, err := createBlock(c, h, client.WithResponseInfo(context.Background(), &replay.Info), in, f.values["--idempotency-key"])
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Added %s block %s to %s (%s, position %d)", b.BlockType, b.ID, h.name(), b.Zone, b.Position)
	if b.ParentBlockID != nil {
		summary = fmt.Sprintf("Added %s block %s to %s, inside block %s (position %d)", b.BlockType, b.ID, h.name(), *b.ParentBlockID, b.Position)
	}
	return emitBlock(b, h, summary, replay, stdout, stderr, jsonMode)
}

// updateBlock is blocks update and blocks move: move sends only where
// the block goes (--position, --parent-block-id, --column-index,
// --top-level).
func updateBlock(c *client.Client, layout bool, verb string, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parseFlags(args, "--position=", "--locale=", "--content=", "--body-html=", "--style=",
		"--parent-block-id=", "--column-index=")
	if exit, ok := f.missingValue(stdout, stderr, jsonMode); !ok {
		return exit
	}
	h, rest, ok := hostArgs(layout, f.pos)
	if !ok || len(rest) == 0 {
		usage := fmt.Sprintf("haij templates blocks %s requires <template_id> <block_id>", verb)
		if layout {
			usage = fmt.Sprintf("haij layout blocks %s requires <block_id>", verb)
		}
		return usageError("missing_block_id", usage, stdout, stderr, jsonMode)
	}
	blockID := rest[0]
	in, err := blockInput(f)
	if err != nil {
		return usageError("validation_failed", err.Error(), stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Updated block %s of %s", blockID, h.name())
	if verb == "move" {
		if !in.Moves() {
			return usageError("validation_failed", fmt.Sprintf("%s move requires --position N (0 is first), --parent-block-id, --column-index or --top-level", h.cmd()), stdout, stderr, jsonMode)
		}
		in = client.EmailTemplateBlockInput{Position: in.Position, ParentBlockID: in.ParentBlockID, TopLevel: in.TopLevel, ColumnIndex: in.ColumnIndex}
		summary = fmt.Sprintf("Moved block %s of %s", blockID, h.name())
		switch {
		case in.ParentBlockID != nil:
			summary += " into block " + *in.ParentBlockID
		case in.TopLevel:
			summary += " out to its zone's top level"
		}
		if in.Position != nil {
			summary += fmt.Sprintf(" to position %d", *in.Position)
		}
	} else if !in.Moves() && in.Content == nil && in.Style == nil && in.BodyHTML == nil {
		return usageError("nothing_to_update",
			fmt.Sprintf("%s update needs --content, --body-html, --style, --position, --parent-block-id, --column-index or --top-level", h.cmd()), stdout, stderr, jsonMode)
	}

	b, err := updateBlockCall(c, h, context.Background(), blockID, in)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	return emitBlock(b, h, summary, nil, stdout, stderr, jsonMode)
}

func removeBlock(c *client.Client, layout bool, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parseFlags(args)
	h, rest, ok := hostArgs(layout, f.pos)
	if !ok || len(rest) == 0 {
		usage := "haij templates blocks remove requires <template_id> <block_id>"
		if layout {
			usage = "haij layout blocks remove requires <block_id>"
		}
		return usageError("missing_block_id", usage, stdout, stderr, jsonMode)
	}
	blockID := rest[0]
	if err := removeBlockCall(c, h, context.Background(), blockID); err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Removed block %s from %s, with any blocks inside it", blockID, h.name())
	if jsonMode {
		data := map[string]string{"block_id": blockID}
		if !layout {
			data["template_id"] = h.id
		}
		env := envelope.Success(data, summary, []envelope.Breadcrumb{h.check()})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, summary)
	return 0
}

func runLocalesAdd(c *client.Client, args []string, stdout, stderr io.Writer, jsonMode bool) int {
	f := parseFlags(args)
	if len(f.pos) < 2 || strings.TrimSpace(f.pos[1]) == "" {
		return usageError("validation_failed", "haij templates locales add requires <template_id> <locale> (e.g. en, sv, de)", stdout, stderr, jsonMode)
	}
	tplID, locale := f.pos[0], f.pos[1]
	t, added, err := c.AddEmailTemplateLocale(context.Background(), tplID, locale)
	if err != nil {
		return emitError(err, stdout, stderr, jsonMode)
	}
	summary := fmt.Sprintf("Added %s to template %s, copied from its main language; translate it with --locale %s", locale, t.ID, locale)
	if !added {
		summary = fmt.Sprintf("Template %s already has %s; nothing changed", t.ID, locale)
	}
	if jsonMode {
		view := templatecheck.ViewOf(t)
		env := envelope.Success(view, summary, []envelope.Breadcrumb{
			{Action: "translate the name and subject", Cmd: fmt.Sprintf("haij templates update %s --locale %s --subject <subject>", t.ID, locale)},
			{Action: "preview it", Cmd: fmt.Sprintf("haij templates preview %s --locale %s", t.ID, locale)},
		})
		b, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintln(stdout, summary)
	renderTemplate(stdout, t)
	return 0
}

// emitBlock writes one block written by blocks add, update or move.
func emitBlock(b *client.EmailTemplateBlock, h blockHost, summary string, replay *cmdutil.Replay, stdout, stderr io.Writer, jsonMode bool) int {
	if jsonMode {
		crumbs := []envelope.Breadcrumb{h.check()}
		if !h.layout {
			crumbs = append(crumbs, envelope.Breadcrumb{Action: "preview", Cmd: fmt.Sprintf("haij templates preview %s", h.id)})
		}
		env := envelope.Success(b, summary, crumbs)
		replay.Mark(&env)
		out, _ := envelope.Render(env)
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	replay.Note(stderr)
	fmt.Fprintln(stdout, summary)
	fmt.Fprintf(stdout, "id:        %s\n", safe(b.ID))
	fmt.Fprintf(stdout, "type:      %s\n", safe(b.BlockType))
	fmt.Fprintf(stdout, "zone:      %s\n", safe(b.Zone))
	fmt.Fprintf(stdout, "position:  %d\n", b.Position)
	if b.ParentBlockID != nil {
		col := "-"
		if b.ColumnIndex != nil {
			col = strconv.Itoa(*b.ColumnIndex)
		}
		fmt.Fprintf(stdout, "inside:    %s (column %s)\n", safe(*b.ParentBlockID), col)
	}
	fmt.Fprintf(stdout, "content:   %s\n", compactJSON(b.Content))
	if len(b.BodyHTML) > 0 {
		locales := make([]string, 0, len(b.BodyHTML))
		for l := range b.BodyHTML {
			locales = append(locales, safe(l))
		}
		sort.Strings(locales)
		fmt.Fprintf(stdout, "body_html: in %s\n", strings.Join(locales, ", "))
	}
	fmt.Fprintf(stdout, "style:     %s\n", compactJSON(b.Style))
	return 0
}

// compactJSON is a value on one terminal-safe line; "-" when empty.
func compactJSON(m map[string]any) string {
	if len(m) == 0 {
		return "-"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "-"
	}
	return safe(string(b))
}

// BlockRows renders a template's blocks for `get` and the edit commands,
// and the company layout's for `haij layout get`:
// one line each, by zone (header, body, footer) and position, a nested
// block under its parent by column, so a person can find the id to edit.
func BlockRows(blocks []map[string]any) []string {
	zoneRank := map[string]int{"header": 0, "body": 1, "footer": 2}
	num := func(v any) int {
		if f, ok := v.(float64); ok {
			return int(f)
		}
		return 0
	}
	str := func(v any) string { s, _ := v.(string); return s }
	children := map[string][]map[string]any{}
	var top []map[string]any
	for _, b := range blocks {
		if p := str(b["parent_block_id"]); p != "" {
			children[p] = append(children[p], b)
		} else {
			top = append(top, b)
		}
	}
	less := func(list []map[string]any) func(i, j int) bool {
		return func(i, j int) bool {
			a, b := list[i], list[j]
			if za, zb := zoneRank[str(a["zone"])], zoneRank[str(b["zone"])]; za != zb {
				return za < zb
			}
			if ca, cb := num(a["column_index"]), num(b["column_index"]); ca != cb {
				return ca < cb
			}
			return num(a["position"]) < num(b["position"])
		}
	}
	var rows []string
	var walk func(list []map[string]any, depth int)
	walk = func(list []map[string]any, depth int) {
		sort.SliceStable(list, less(list))
		for _, b := range list {
			id := str(b["id"])
			where := str(b["zone"])
			if depth > 0 {
				where = "column " + strconv.Itoa(num(b["column_index"]))
			}
			rows = append(rows, fmt.Sprintf("%s%-8s %2d  %-15s %s", strings.Repeat("  ", depth+1), safe(where), num(b["position"]), safe(str(b["block_type"])), safe(id)))
			if depth < 3 && id != "" {
				walk(children[id], depth+1)
			}
		}
	}
	walk(top, 0)
	return rows
}
