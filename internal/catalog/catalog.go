// Package catalog renders the static command catalogue used by
// `haij commands` for agent introspection (spec 30 test #34).
//
// The catalogue is intentionally hand-maintained rather than reflected
// out of the dispatch tree: it is a public contract that LLM-driven
// agents read to plan tool calls. Adding a new subcommand to the
// dispatcher MUST be accompanied by a corresponding entry here so the
// catalogue stays a faithful map of the surface, and a row here without
// a dispatcher is a phantom command that agents will call (#3).
// cmd/haij's TestCatalogHelp runs every row with --help and fails on
// any that does not dispatch.
//
// Acceptance criteria (spec 30 test #34):
//
//   - `data.commands` is an array of {name, flags, summary} objects.
//   - `len(data.commands) >= 40`.
//   - All `name` values are unique.
//   - The 35 spec-listed top-level commands are all present.
package catalog

import "encoding/json"

// Effect values: what running a command changes.
const (
	EffectRead   = "read"   // changes nothing
	EffectWrite  = "write"  // creates or changes server state
	EffectDelete = "delete" // deletes or revokes server state
	EffectLocal  = "local"  // writes local files or runs local processes; no server write
)

// Flag is one flag a command accepts.
type Flag struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"` // bool | string | int | duration | list | json | enum
	Required bool     `json:"required,omitempty"`
	Values   []string `json:"values,omitempty"` // enum only
}

// Arg is one positional argument.
type Arg struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

// Command is a single catalogue entry. It deliberately has a flat,
// stable shape so jq selectors in CI scripts (`. .commands[] | .name`)
// keep working across releases.
type Command struct {
	Name       string
	Flags      []Flag
	Summary    string
	Effect     string
	External   bool
	Idempotent bool
	Args       []Arg
	// Hidden lists flags the command parses but the catalogue does not
	// advertise: test switches. cmd/haij's unknown-flag check accepts
	// them (#24); `haij commands` never prints them.
	Hidden []string `json:"-"`
}

// FlagNames returns the command's flag names in declaration order, the
// same shape the `flags` JSON field and the unknown-flag check use.
func (c Command) FlagNames() []string {
	names := make([]string, len(c.Flags))
	for i, f := range c.Flags {
		names[i] = f.Name
	}
	return names
}

// MarshalJSON emits the catalogue's public shape: flag names under
// `flags` (as before #24), plus the newer `effect`, `external`,
// `idempotent`, `args` and `flag_specs` fields.
func (c Command) MarshalJSON() ([]byte, error) {
	args := c.Args
	if args == nil {
		args = []Arg{}
	}
	flagSpecs := c.Flags
	if flagSpecs == nil {
		flagSpecs = []Flag{}
	}
	return json.Marshal(struct {
		Name       string   `json:"name"`
		Flags      []string `json:"flags"`
		Summary    string   `json:"summary"`
		Effect     string   `json:"effect"`
		External   bool     `json:"external"`
		Idempotent bool     `json:"idempotent"`
		Args       []Arg    `json:"args"`
		FlagSpecs  []Flag   `json:"flag_specs"`
	}{
		Name:       c.Name,
		Flags:      c.FlagNames(),
		Summary:    c.Summary,
		Effect:     c.Effect,
		External:   c.External,
		Idempotent: c.Idempotent,
		Args:       args,
		FlagSpecs:  flagSpecs,
	})
}

// Payload is the `data` block returned by `haij commands [--json]`.
// Keeping it as a struct rather than a bare slice gives the envelope
// a stable JSON shape (`data.commands`, not `data` directly).
type Payload struct {
	Commands []Command `json:"commands"`
}

// All returns the canonical catalogue. Order is loosely grouped by
// surface area (auth → project → forms → entries → workflows →
// webhooks → apikeys → dev-loop → mcp → diagnostics → top-level)
// so a human or agent reading the JSON top-to-bottom gets a sensible
// tour of the CLI.
func All() Payload {
	return Payload{Commands: catalog}
}

// Find returns the row named name ("haij forms list"), if there is one.
func Find(name string) (Command, bool) {
	for _, c := range catalog {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}

// profileFlag and jsonFlag are the two globally-stripped flags
// (main.stripGlobalProfile, cmdutil.StripCommonFlags): every row that
// lists them uses these exact specs.
var (
	profileFlag = Flag{Name: "--profile", Type: "string"}
	jsonFlag    = Flag{Name: "--json", Type: "bool"}
)

// catalog is the source of truth. Changes here are intentional API
// surface changes — the test #34 acceptance criterion will catch
// drops accidentally.
var catalog = []Command{
	// ---- auth (3) -----------------------------------------------------
	{
		Name: "haij auth login",
		Flags: []Flag{
			{Name: "--api-key", Type: "string"},
			profileFlag,
			{Name: "--base-url", Type: "string"},
			jsonFlag,
		},
		Hidden:  []string{"--skip-entitlements"},
		Summary: "Sign in and write a profile to ~/.config/haij/config.json: without --api-key through the browser (a code, haij's sign-in page, which asks for the workspace); with --api-key haij_xxxx by a key made in haij. A server without browser sign-in needs --api-key (exit 2, missing_api_key). Signing in again to a profile revokes the key it held. One profile per workspace: --profile <slug>.",
		Effect:  EffectWrite,
	},
	{
		Name:       "haij auth whoami",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Print the active profile's company info.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij auth entitlements",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Ask haij, live, whether the company may use the CLI and MCP and why (plan_entitled, admin_granted or plan_not_entitled), with the upgrade link.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij auth logout",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Revoke the active profile's key on the server when browser sign-in made it, then clear the token (the rest of the config stays). A pasted API key stays active, and the answer says how to revoke it; data.server is revoked, not_a_login_key, unknown_key, not_offered or failed.",
		Effect:     EffectDelete,
		Idempotent: true,
	},

	// ---- project linkage (1) -----------------------------------------
	{
		Name: "haij link",
		Flags: []Flag{
			profileFlag,
			{Name: "--default-form-id", Type: "string", Required: true},
			{Name: "--no-gitignore", Type: "bool"},
			jsonFlag,
		},
		Summary:    "Bind the cwd to a profile by writing .haij/project.json.",
		Effect:     EffectLocal,
		Idempotent: true,
	},

	// ---- env (5) ------------------------------------------------------
	{
		Name:       "haij env pull",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Print sanitized tenant config (api-key labels, plan, webhook endpoints, plugins) and setup state: the sending domain (status, blocker, whether campaigns can be sent), Reviews (review link and badge, when the app is on), email_layout_exists, and the site setup: company_key (the loader's data-company-key), allowed_domains (the sites forms may be framed on), consent (installed, enabled) and tags (kind, GA4 measurement_id, category, source, src: the script a custom_script tag loads, else null, edit_url, rules_count, rules_url). Each plugin has settings_url, setup_complete (null means not judged, not missing), setup_url, new_version_waiting (true: an update of the app waits for an Owner or Admin, who installs or approves it at new_version_url; tell the user, and go on: the app still works as before, without what the update adds; no command or tool does it) and new_version_url (null when none waits); the pages are for Owners and Admins. loader {async, reason, scanned_at, pre_consent, managed_in_html} says which loader script the site needs (null without the Consent app, where the plain async loader.js is the only snippet, and from a haij older than the key). warnings [{code, message, count, scanned_at, url}] is haij's advice about the setup: show message as it is, it ends with the address; count is a number of hosts; an empty list is no all-clear.",
		Effect:     EffectRead,
		Idempotent: true,
	}, {
		Name:       "haij env domains add",
		Flags:      []Flag{{Name: "--idempotency-key", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Let the forms be embedded on a site and its subdomains (POST /allowed_domains); a URL is stored as its bare host. data is {domain, allowed_domains, added}; added is false when the list held it already (nothing changed). A list as long as the plan allows is domain_limit_reached, with details.limit and details.count. No derived Idempotency-Key.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "domain", Required: true}},
	},
	{
		Name:       "haij env domains remove",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Stop a site from embedding the forms (DELETE /allowed_domains/:name); a domain the list does not hold is fine too. A form framed there shows blank within a few seconds.",
		Effect:     EffectDelete,
		Idempotent: true,
		Args:       []Arg{{Name: "domain", Required: true}},
	},
	{
		Name:       "haij env consent enable",
		Flags:      []Flag{{Name: "--idempotency-key", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Turn the cookie consent banner on (POST /consent/activation): installs the Cookie Consent app with its default banner if needed and switches it on. data is {installed, enabled, installed_now}. Never starts a charge: a plan without the app is forbidden (exit 3), a billed add-on payment_required. Switching it off is done in haij.",
		Effect:     EffectWrite,
		Idempotent: true,
	},
	{
		Name: "haij env tags add",
		Flags: []Flag{
			{Name: "--measurement-id", Type: "string", Required: true},
			{Name: "--kind", Type: "enum", Values: []string{"ga4"}},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Make the site load Google Analytics 4 with --measurement-id (POST /tracking_tags), under the analytics consent category. data is the tag {kind, measurement_id, category, source, src, edit_url, rules_count, rules_url, added} (src is the script a custom_script tag loads, else null, so null here; edit_url is the page where the tag is changed and rules_url the one that adds an event rule, for Owners and Admins; rules_count is how many rules it has); the same ID again changes nothing (or switches it on again), another adds a second tag. Changing or removing a tag is done in haij.",
		Effect:     EffectWrite,
		Idempotent: true,
	},

	// ---- forms (5, plus restore below) -------------------------------
	{
		Name: "haij forms list",
		Flags: []Flag{
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			{Name: "--include-archived", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List forms with cursor pagination, each with its embed_token; archived forms are hidden unless --include-archived. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij forms get",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Fetch a single form by id (--id or positional; defaults to .haij/project.json's default_form_id) with its embed_token and, once published, widget_url; its fields: haij forms fields list.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: false}},
	},
	{
		Name: "haij forms create",
		Flags: []Flag{
			{Name: "--title", Type: "string", Required: true},
			{Name: "--description", Type: "string"},
			{Name: "--display-mode", Type: "enum", Values: []string{"all_on_page", "one_per_page", "hybrid"}},
			{Name: "--save-progress-on-device", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--idempotency-key", Type: "string"},
			{Name: "--no-idempotency", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Create a draft form. --save-progress-on-device (bare: true) shows \"Save and continue later\" (off by default). A rerun with the same flags within 24 hours returns the first form, marked replayed: true (derived Idempotency-Key); --no-idempotency creates another.",
		Effect:     EffectWrite,
		Idempotent: true,
	},
	{
		Name: "haij forms publish",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--idempotency-key", Type: "string"},
			{Name: "--no-idempotency", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Flip a draft form to published. Every run reaches haij (no derived Idempotency-Key); --no-idempotency is still accepted and changes nothing.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij forms archive",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--idempotency-key", Type: "string"},
			{Name: "--no-idempotency", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Move a form to the archived state (recoverable). Every run reaches haij (no derived Idempotency-Key); --no-idempotency is still accepted and changes nothing.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},

	// ---- entries (3) --------------------------------------------------
	{
		Name: "haij entries list",
		Flags: []Flag{
			{Name: "--form-id", Type: "string"},
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			{Name: "--since", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List entries oldest first, one form's (--form-id) or every form's, with cursor pagination; --since starts at a date or time. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name: "haij entries get",
		Flags: []Flag{
			{Name: "--form-id", Type: "string", Required: true},
			{Name: "--id", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Fetch a single entry by id; the entry route is nested under its form, so --form-id is required.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "entry_id", Required: true}},
	},
	{
		Name: "haij entries create",
		Flags: []Flag{
			{Name: "--form-id", Type: "string", Required: true},
			{Name: "--data", Type: "json", Required: true},
			{Name: "--external-id", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Submit an entry to a published form; like a web submission it fires the entry.created webhooks, the form's notification and confirmation emails and its workflows. A repeat with the same --form-id, --external-id and --data within 24 hours returns the first entry, marked replayed: true (Idempotency-Key). haij does not store the external id. haij checks the answers against the form's fields first; a refusal is validation_failed (exit 1) with error.details keyed by field id, and stores nothing.",
		Effect:     EffectWrite,
		External:   true,
		Idempotent: true,
	},

	// ---- workflows (7) ------------------------------------------------
	{
		Name: "haij workflows list",
		Flags: []Flag{
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List workflows with cursor pagination; each has edit_url, its page in haij. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij workflows get",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Fetch a single workflow by id, with edit_url, its page in haij, where a person adds its steps and publishes it.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij workflows create",
		Flags: []Flag{
			{Name: "--name", Type: "string", Required: true},
			{Name: "--trigger-type", Type: "string", Required: true},
			{Name: "--form-id", Type: "string"},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Create a draft workflow with no steps; its steps are added, and it is published, in haij, on the page in edit_url.",
		Effect:     EffectWrite,
		Idempotent: true,
		// --definition is refused with steps_not_supported (no steps API yet).
		Hidden: []string{"--definition"},
	},
	{
		Name: "haij workflows update",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--name", Type: "string", Required: true},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Rename a workflow; its steps are edited in haij, on the page in edit_url.",
		Hidden:     []string{"--definition"},
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij workflows publish",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Ask to publish a workflow; haij answers 403 publish_in_app with the page where a person publishes it.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij workflows unpublish",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Move a published workflow back to draft so it stops running (idempotent); publishing again happens in the app, on the page in edit_url.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij workflows destroy",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Permanently delete a workflow.",
		Effect:     EffectDelete,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij workflows run",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--payload", Type: "json"},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:  "Execute a published workflow with a payload; its steps run for real (emails, webhooks).",
		Effect:   EffectWrite,
		External: true,
		Args:     []Arg{{Name: "id", Required: true}},
	},

	// ---- webhooks (5) -------------------------------------------------
	{
		Name: "haij webhooks list",
		Flags: []Flag{
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List outbound webhook subscriptions. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij webhooks get",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Fetch a single webhook subscription by id.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij webhooks create",
		Flags: []Flag{
			{Name: "--url", Type: "string", Required: true},
			{Name: "--events", Type: "list", Required: true},
			{Name: "--label", Type: "string"},
			{Name: "--secret", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Subscribe a URL to one or more event names; --label defaults to the URL's host, and a signing secret is generated and shown once unless --secret is given.",
		Effect:     EffectWrite,
		Idempotent: false,
	},
	{
		Name: "haij webhooks update",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--label", Type: "string"},
			{Name: "--url", Type: "string"},
			{Name: "--events", Type: "list"},
			{Name: "--active", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--secret", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a webhook's label, URL, events (replaces the list) or active flag, or rotate its signing secret.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij webhooks deliveries",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--status", Type: "enum", Values: []string{"pending", "succeeded", "failed", "exhausted"}},
			{Name: "--event-type", Type: "string"},
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List webhook delivery records, for one webhook (positional id) or for all, with cursor pagination. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: false}},
	},
	{
		Name: "haij webhooks retry",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--webhook-id", Type: "string", Required: true},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Queue a failed webhook delivery again; only status failed can be retried.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "delivery_id", Required: true}},
	},
	{
		Name:       "haij webhooks destroy",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Unsubscribe (delete) a webhook subscription.",
		Effect:     EffectDelete,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:     "haij webhooks test",
		Flags:    []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:  "Send the fixed webhook.test delivery through the real signing pipeline and report the receiver's response.",
		Effect:   EffectWrite,
		External: true,
		Args:     []Arg{{Name: "id", Required: true}},
	},

	// ---- templates (4) ------------------------------------------------
	{
		Name: "haij templates list",
		Flags: []Flag{
			{Name: "--status", Type: "enum", Values: []string{"draft", "published", "archived"}},
			{Name: "--category", Type: "enum", Values: []string{"marketing", "transactional", "notification"}},
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List email templates, starters included, with cursor pagination; filter by --status and --category. Each carries use_company_layout (effective) and its own design. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij templates get",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Fetch one email template with its blocks, sendable_by_api, use_company_layout, design and AI generation status; data.warnings lists placeholder \"#\" links and form blocks with no form.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij templates preview",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--contact", Type: "string"},
			{Name: "--text", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Render one locale of a template (HTML, or plain text with --text); --contact <id> renders the contact.* and company.* tags for that contact as a campaign would (needs the contacts scope). Writes nothing.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij templates create",
		Flags: []Flag{
			{Name: "--name", Type: "string", Required: true},
			{Name: "--brief", Type: "string", Required: true},
			{Name: "--category", Type: "enum", Values: []string{"marketing", "transactional", "notification"}},
			{Name: "--locale", Type: "string"},
			{Name: "--form-id", Type: "string"},
			{Name: "--rating", Type: "bool"},
			{Name: "--use-company-layout", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--idempotency-key", Type: "string"},
			{Name: "--wait", Type: "bool"},
			{Name: "--timeout", Type: "duration"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Create a draft email template from a brief and queue its AI generation (202, uses AI credits); --form-id links one of your forms and --rating asks for a Rating block linked to it; --use-company-layout false keeps the company layout off (default: on when the workspace has one; templates update changes it on a draft); --wait polls until it finishes. data.warnings says why a requested Rating block will not be built and, once generated, lists broken blocks. A person publishes it in haij.",
		Effect:     EffectWrite,
		Idempotent: true,
	},
	{
		Name: "haij templates update",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--name", Type: "string"},
			{Name: "--subject", Type: "string"},
			{Name: "--design", Type: "json"},
			{Name: "--use-company-layout", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--form-id", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a draft template: name and subject in --locale (default its main language), --design merged into its design (null removes a key), --use-company-layout, --form-id (\"\" unlinks the form). A published, archived or starter template is invalid_state; one the AI is writing is generation_in_progress.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij templates blocks add",
		Flags: []Flag{
			{Name: "--zone", Type: "enum", Values: []string{"header", "body", "footer"}},
			{Name: "--type", Type: "string", Required: true},
			{Name: "--position", Type: "int"},
			{Name: "--locale", Type: "string"},
			{Name: "--content", Type: "json"},
			{Name: "--body-html", Type: "string"},
			{Name: "--style", Type: "json"},
			{Name: "--parent-block-id", Type: "string"},
			{Name: "--column-index", Type: "int"},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Add a block to a draft template's --zone, or with --parent-block-id inside a Columns block's column or a Dynamic content block's variant (--column-index, default 0; it takes that block's zone), last or at --position (from 0). --content values are text; a Text block's copy is --body-html. Two identical adds make two blocks unless the same --idempotency-key is given.",
		Effect:     EffectWrite,
		Idempotent: false,
		Args:       []Arg{{Name: "template_id", Required: true}},
	},
	{
		Name: "haij templates blocks update",
		Flags: []Flag{
			{Name: "--position", Type: "int"},
			{Name: "--locale", Type: "string"},
			{Name: "--content", Type: "json"},
			{Name: "--body-html", Type: "string"},
			{Name: "--style", Type: "json"},
			{Name: "--parent-block-id", Type: "string"},
			{Name: "--column-index", Type: "int"},
			{Name: "--top-level", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a block of a draft template: --content and --style merge into its copy in --locale (null removes a key), --body-html replaces a Text block's copy, --position moves it, --parent-block-id/--column-index move it inside a Columns or Dynamic content block and --top-level out to its zone. Its type never changes.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "template_id", Required: true}, {Name: "block_id", Required: true}},
	},
	{
		Name:       "haij templates blocks move",
		Flags:      []Flag{{Name: "--position", Type: "int"}, {Name: "--parent-block-id", Type: "string"}, {Name: "--column-index", Type: "int"}, {Name: "--top-level", Type: "bool"}, profileFlag, jsonFlag},
		Summary:    "Move a block of a draft template: to --position among its siblings (0 is first; past the end, last), into a Columns or Dynamic content block (--parent-block-id, --column-index) or out to its zone (--top-level); without --position it goes last there.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "template_id", Required: true}, {Name: "block_id", Required: true}},
	},
	{
		Name:       "haij templates blocks remove",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Delete a block of a draft template, with the blocks inside it (Columns, Dynamic content); a second call answers 404.",
		Effect:     EffectDelete,
		Idempotent: false,
		Args:       []Arg{{Name: "template_id", Required: true}, {Name: "block_id", Required: true}},
	},
	{
		Name:       "haij templates locales add",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Add a language to a draft template, copied from its main language; then translate it with --locale on update and blocks update. A template that has it already is left as it is. Removing a language is done in haij.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "template_id", Required: true}, {Name: "locale", Required: true}},
	},

	// ---- email layout and brand (8) -----------------------------------
	{
		Name:       "haij layout get",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Show the company email layout: its design and header and footer blocks (with their ids), which wrap every template with use_company_layout. Exits 5 (not_found) while the workspace has none; the read never makes one (layout create does).",
		Effect:     EffectRead,
		Idempotent: true,
	}, {
		Name:       "haij layout create",
		Flags:      []Flag{{Name: "--idempotency-key", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Make the company email layout as haij's email builder does on first open (the workspace logo or name in the header, its name in the footer, a design that follows the brand); a layout that exists is answered unchanged. A template made before then needs templates update --use-company-layout true.",
		Effect:     EffectWrite,
		Idempotent: true,
	},
	{
		Name:       "haij layout update",
		Flags:      []Flag{{Name: "--design", Type: "json", Required: true}, profileFlag, jsonFlag},
		Summary:    "Merge --design into the company email layout's design (a key replaces the stored one, null removes it). Zones are header and footer only, template_style stays styled, tracking is each template's own. Reaches every email sent in the layout from its next send.",
		Effect:     EffectWrite,
		Idempotent: true,
	},
	{
		Name: "haij layout blocks add",
		Flags: []Flag{
			{Name: "--zone", Type: "enum", Values: []string{"header", "footer"}},
			{Name: "--type", Type: "string", Required: true},
			{Name: "--position", Type: "int"},
			{Name: "--locale", Type: "string"},
			{Name: "--content", Type: "json"},
			{Name: "--body-html", Type: "string"},
			{Name: "--style", Type: "json"},
			{Name: "--parent-block-id", Type: "string"},
			{Name: "--column-index", Type: "int"},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Add a block to the company email layout's header or footer, or inside one of its Columns or Dynamic content blocks; the rules of templates blocks add (a body block is refused). --locale is one of the layout's languages.",
		Effect:     EffectWrite,
		Idempotent: false,
	},
	{
		Name: "haij layout blocks update",
		Flags: []Flag{
			{Name: "--position", Type: "int"},
			{Name: "--locale", Type: "string"},
			{Name: "--content", Type: "json"},
			{Name: "--body-html", Type: "string"},
			{Name: "--style", Type: "json"},
			{Name: "--parent-block-id", Type: "string"},
			{Name: "--column-index", Type: "int"},
			{Name: "--top-level", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change or move a block of the company email layout, as templates blocks update does a template's.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "block_id", Required: true}},
	},
	{
		Name:       "haij layout blocks move",
		Flags:      []Flag{{Name: "--position", Type: "int"}, {Name: "--parent-block-id", Type: "string"}, {Name: "--column-index", Type: "int"}, {Name: "--top-level", Type: "bool"}, profileFlag, jsonFlag},
		Summary:    "Move a block of the company email layout, as templates blocks move does a template's.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "block_id", Required: true}},
	},
	{
		Name:       "haij layout blocks remove",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Delete a block of the company email layout, with the blocks inside it; a second call answers 404.",
		Effect:     EffectDelete,
		Idempotent: false,
		Args:       []Arg{{Name: "block_id", Required: true}},
	},

	{
		Name:       "haij brand get",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Show the workspace brand as the SDK manifest serves it (core tokens, components, per-plugin values) plus logo_url.",
		Effect:     EffectRead,
		Idempotent: true,
	},

	// ---- contacts (7) -------------------------------------------------
	{
		Name: "haij contacts list",
		Flags: []Flag{
			{Name: "--email", Type: "string"},
			{Name: "--external-id", Type: "string"},
			{Name: "--tag", Type: "string"},
			{Name: "--consent", Type: "enum", Values: []string{"granted", "withdrawn", "denied"}},
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List contacts with cursor pagination; --email and --external-id match one identifier exactly, --tag a tag by name, --consent the email_marketing state (filters AND). A consent-filtered page can be short, even empty, with has_more true: follow the cursor. Needs the contacts scope. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name: "haij contacts count",
		Flags: []Flag{
			{Name: "--email", Type: "string"},
			{Name: "--external-id", Type: "string"},
			{Name: "--tag", Type: "string"},
			{Name: "--consent", Type: "enum", Values: []string{"granted", "withdrawn", "denied"}},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Count the contacts the contacts-list filters match (every contact without one). Needs the contacts scope.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij contacts get",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Fetch a contact with its identifiers and email_marketing consent state (granted, withdrawn, denied or unknown).",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij contacts upsert",
		Flags: []Flag{
			{Name: "--email", Type: "string"},
			{Name: "--external-id", Type: "string"},
			{Name: "--phone", Type: "string"},
			{Name: "--name", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--traits", Type: "json"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Find or create a contact by email, external id or phone; a found contact keeps its name, locale and traits. A suppressed email creates nothing.",
		Effect:     EffectWrite,
		Idempotent: true,
	},
	{
		Name: "haij contacts update",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--name", Type: "string"},
			{Name: "--phone", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--traits", Type: "json"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a contact's display name, phone or preferred locale (an empty value clears it), or merge --traits, a JSON object, into its traits: a key sent is set, a key sent as null is removed, a nested object is replaced whole, every other key stays.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij contacts tag add",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Put a tag on a contact by name (needs the write scope too). Any letter case reuses the company's tag and a new name creates it (1-50 characters); a contact that already carries it is left as it is.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}, {Name: "name", Required: true}},
	},
	{
		Name:       "haij contacts tag remove",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Take a tag off a contact by name, in any letter case. Succeeds whether or not the contact carried it; the tag itself and other contacts' tags stay.",
		Effect:     EffectDelete,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}, {Name: "name", Required: true}},
	},
	{
		Name: "haij contacts consent grant",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--basis", Type: "string", Required: true},
			{Name: "--statement", Type: "string", Required: true},
			{Name: "--obtained-at", Type: "string", Required: true},
			{Name: "--acknowledge", Type: "bool", Required: true},
			{Name: "--ip", Type: "string"},
			{Name: "--user-agent", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Record an attested email_marketing grant: basis and statement are stored verbatim as proof, with this key and its owner. Needs an explicit --acknowledge. Each run records another decision; haij refuses it after a withdrawal (409 consent_withdrawn).",
		Effect:     EffectWrite,
		Idempotent: false,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij contacts consent withdraw",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Withdraw a contact's email_marketing consent (idempotent).",
		Effect:     EffectDelete,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},

	// ---- cases (9) ----------------------------------------------------
	{
		Name: "haij cases list",
		Flags: []Flag{
			{Name: "--status", Type: "enum", Values: []string{"new", "in_progress", "done", "not_now"}},
			{Name: "--waiting-on", Type: "enum", Values: []string{"team", "customer"}},
			{Name: "--assigned-membership-id", Type: "string"},
			{Name: "--contact-id", Type: "string"},
			{Name: "--source", Type: "string"},
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "List support cases, oldest first, with cursor pagination; filter by status, who the case waits on, assignee, contact or source kind (filters AND). --contact-id needs the contacts scope. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij cases get",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Fetch a case: number, subject, status, priority, who it waits on, requester, assignee, source and timestamps.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij cases create",
		Flags: []Flag{
			{Name: "--subject", Type: "string", Required: true},
			{Name: "--body", Type: "string"},
			{Name: "--requester-email", Type: "string"},
			{Name: "--requester-name", Type: "string"},
			{Name: "--contact-id", Type: "string"},
			{Name: "--priority", Type: "enum", Values: []string{"p1", "p2", "p3"}},
			{Name: "--locale", Type: "string"},
			{Name: "--idempotency-key", Type: "string"},
			{Name: "--no-idempotency", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Open a support case (priority p2 unless given). Derives an Idempotency-Key, so a rerun within 24 hours returns the first case, marked replayed; --no-idempotency opens another. --contact-id needs the contacts scope.",
		Effect:     EffectWrite,
		Idempotent: false,
	},
	{
		Name: "haij cases update",
		Flags: []Flag{
			{Name: "--subject", Type: "string"},
			{Name: "--priority", Type: "enum", Values: []string{"p1", "p2", "p3"}},
			{Name: "--status", Type: "enum", Values: []string{"new", "in_progress", "not_now"}},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a case's subject, priority or status (new, in_progress or not_now). A case is closed with haij cases close, never with --status done.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij cases assign",
		Flags: []Flag{
			{Name: "--email", Type: "string"},
			{Name: "--membership-id", Type: "string"},
			{Name: "--nobody", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Hand a case to the member with that sign-in email or membership id, or leave it to nobody; give exactly one of the three.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij cases close",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Close a case (status done); closing a closed case changes nothing.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij cases reopen",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Reopen a closed case into status new.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij cases comment",
		Flags: []Flag{
			{Name: "--body", Type: "string", Required: true},
			{Name: "--internal", Type: "bool"},
			{Name: "--customer", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Add a line to a case's thread: a team reply (recorded on the case; haij does not send it to the customer), an --internal note only the team sees, or the --customer's words. Each run adds a line.",
		Effect:     EffectWrite,
		Idempotent: false,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij cases comments",
		Flags: []Flag{
			{Name: "--cursor", Type: "string"},
			{Name: "--limit", Type: "int"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Read a case's thread, oldest first, with cursor pagination. --json puts the comments at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},

	// ---- search (1) ---------------------------------------------------
	{
		Name: "haij search",
		Flags: []Flag{
			{Name: "--types", Type: "list"},
			{Name: "--form-ids", Type: "list"},
			{Name: "--limit", Type: "int"},
			{Name: "--cursor", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Search the tenant's forms, entries and workflows; entry hits are ids only, within --form-ids or the last 90 days. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
		Args:       []Arg{{Name: "query", Required: true}},
	},

	// ---- apikeys (3) --------------------------------------------------
	{
		Name:       "haij apikeys list",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "List the active tenant's API keys (labels + plan, never the secret); not paginated. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name: "haij apikeys create",
		Flags: []Flag{
			{Name: "--label", Type: "string", Required: true},
			{Name: "--scopes", Type: "list", Required: true},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Mint a new API key (scopes read, write, contacts, send; only ones the calling key holds); the secret is shown once. Each run mints another key.",
		Effect:     EffectWrite,
		Idempotent: false,
	},
	{
		Name:       "haij apikeys revoke",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Revoke an API key by id.",
		Effect:     EffectDelete,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},

	// ---- dev-loop (2) -------------------------------------------------
	{
		Name: "haij listen",
		Flags: []Flag{
			{Name: "--forward-to", Type: "string", Required: true},
			{Name: "--events", Type: "list"},
			{Name: "--poll-interval", Type: "duration"},
			{Name: "--slow", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Hidden:   []string{"--once", "--skip-preflight"},
		Summary:  "Cursor-poll /api/v1/events and forward newly-emitted events to a local URL.",
		Effect:   EffectLocal,
		External: true,
	},
	{
		Name: "haij trigger",
		Flags: []Flag{
			{Name: "--event", Type: "string"},
			{Name: "--fixture", Type: "string"},
			{Name: "--inline", Type: "json"},
			{Name: "--yes", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:  "Fire a fixture event through the real webhook pipeline; the event type is positional or --event. On production it asks for --yes when any webhook would get it.",
		Effect:   EffectWrite,
		External: true,
		Args:     []Arg{{Name: "event_type", Required: true}},
	},

	// ---- mcp (2) ------------------------------------------------------
	{
		Name:    "haij mcp serve",
		Flags:   []Flag{profileFlag, {Name: "--read-only", Type: "bool"}},
		Summary: "Start a stdio JSON-RPC MCP server bound to the active profile; --read-only serves only read tools.",
		Effect:  EffectWrite,
	},
	{
		Name:       "haij mcp tools",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Print the MCP tool catalogue without launching the JSON-RPC server.",
		Effect:     EffectRead,
		Idempotent: true,
	},

	// ---- diagnostics (2) ---------------------------------------------
	{
		Name:       "haij doctor",
		Flags:      []Flag{profileFlag, jsonFlag},
		Summary:    "Run preflight checks: profile, token, TLS, clock skew, ping latency.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij commands",
		Flags:      []Flag{jsonFlag},
		Summary:    "Print this command catalogue (machine-readable agent introspection).",
		Effect:     EffectRead,
		Idempotent: true,
	},

	// ---- top-level introspection (3) — surface beyond the 35 spec subcommands
	{
		Name:       "haij --help",
		Flags:      []Flag{{Name: "--agent", Type: "bool"}},
		Summary:    "Print the top-level usage; --agent emits the embedded SKILL.md verbatim for agents.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name:       "haij --version",
		Flags:      []Flag{jsonFlag},
		Summary:    "Print version, build commit, Go runtime, and OS/arch metadata.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name: "haij forms restore",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--idempotency-key", Type: "string"},
			{Name: "--no-idempotency", Type: "bool"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Move an archived form back to draft (inverse of `haij forms archive`). --no-idempotency is still accepted and changes nothing.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij forms delete",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--yes", Type: "bool", Required: true},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Delete a form for good (POST /forms/:id/deletion): its fields, sections, conditions, entries and their files, exports and statistics go too; workflows and email templates that used it are kept. Cannot be undone; needs --yes, and without it nothing is sent (archive keeps a form recoverable). A form an installed app owns is invalid_state; an unknown or already deleted one not_found. No derived Idempotency-Key.",
		Effect:     EffectDelete,
		Idempotent: false,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij forms unpublish",
		Flags:      []Flag{{Name: "--id", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "Move a published form back to draft (inverse of `haij forms publish`); its public link stops answering. Every run reaches haij (no Idempotency-Key).",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name: "haij forms update",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--title", Type: "string"},
			{Name: "--description", Type: "string"},
			{Name: "--display-mode", Type: "enum", Values: []string{"all_on_page", "one_per_page", "hybrid"}},
			{Name: "--save-progress-on-device", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--locale", Type: "string"},
			{Name: "--submit-button-label", Type: "string"},
			{Name: "--success-title", Type: "string"},
			{Name: "--success-message", Type: "string"},
			{Name: "--back-button-label", Type: "string"},
			{Name: "--next-button-label", Type: "string"},
			{Name: "--respondent-confirmation-message", Type: "string"},
			{Name: "--save-progress-button-label", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a form's texts in --locale (one of its languages; default the language its title is read in; \"\" removes that language's text), display mode or --save-progress-on-device[=false] (\"Save and continue later\"; left out, the stored value stays), in any status; status changes go through publish, archive and restore. data.warnings: a request that sends --display-mode hybrid, also on a form that is hybrid already, can answer [{code: fields_not_on_a_page, message, count, field_ids}] when the form has sections and fields on none, which visitors never see; [] otherwise. Read the fields' ids in data.warnings[].field_ids with --json.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "id", Required: true}},
	},
	{
		Name:       "haij forms pages list",
		Flags:      []Flag{{Name: "--form-id", Type: "string", Required: true}, {Name: "--locale", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "List a form's sections (pages) in order: position from 0, id, title (in --locale's own text with --locale), show_heading, and its own next_button_label and back_button_label (null: the form's), with every language's title in translations. A form in the Sections layout (display_mode hybrid) shows them one at a time. Not paginated.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name: "haij forms pages add",
		Flags: []Flag{
			{Name: "--form-id", Type: "string", Required: true},
			{Name: "--title", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--position", Type: "int"},
			{Name: "--show-heading", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--next-button-label", Type: "string"},
			{Name: "--back-button-label", Type: "string"},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Add a section to a form (at least one of --title, --position, --show-heading, --next-button-label, --back-button-label); last unless --position (0 or less also appends). The first section of a form in the Sections layout takes in the fields on none; a later one starts empty. --title is written in --locale. Never changes display_mode. Not keyed unless --idempotency-key.",
		Effect:     EffectWrite,
		Idempotent: false,
	},
	{
		Name: "haij forms pages update",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--form-id", Type: "string", Required: true},
			{Name: "--title", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--position", Type: "int"},
			{Name: "--show-heading", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--next-button-label", Type: "string"},
			{Name: "--back-button-label", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a form section; only the flags given are sent. --position moves it to that index from 0; --title is written in --locale (\"\" removes that language's title); \"\" for a button label uses the form's.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "page_id", Required: true}},
	},
	{
		Name:       "haij forms pages remove",
		Flags:      []Flag{{Name: "--id", Type: "string"}, {Name: "--form-id", Type: "string", Required: true}, profileFlag, jsonFlag},
		Summary:    "Delete a form section that has no fields, with the show/hide rules that skip to it; one with fields is invalid_state (move them first with forms fields update --page-id); a second call answers 404.",
		Effect:     EffectDelete,
		Idempotent: false,
		Args:       []Arg{{Name: "page_id", Required: true}},
	},
	{
		Name:       "haij forms fields list",
		Flags:      []Flag{{Name: "--form-id", Type: "string", Required: true}, {Name: "--locale", Type: "string"}, profileFlag, jsonFlag},
		Summary:    "List a form's fields by position (id, type, label, placeholder, hint, required, parent_field_id, column_index, config, and every language's texts in translations); a field inside a columns or repeater field is listed under it, and a SECTION column (the section's position) shows once a field is on a section; --locale shows the texts stored in that language; not paginated. --json puts the list at data and paging at meta.",
		Effect:     EffectRead,
		Idempotent: true,
	},
	{
		Name: "haij forms fields add",
		Flags: []Flag{
			{Name: "--form-id", Type: "string", Required: true},
			{Name: "--type", Type: "string", Required: true},
			{Name: "--label", Type: "string"},
			{Name: "--required", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--position", Type: "int"},
			{Name: "--placeholder", Type: "string"},
			{Name: "--hint", Type: "string"},
			{Name: "--prompt", Type: "string"},
			{Name: "--alt-text", Type: "string"},
			{Name: "--privacy-policy-label", Type: "string"},
			{Name: "--body-html", Type: "string"},
			{Name: "--add-row-label", Type: "string"},
			{Name: "--consent-statement", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--parent-id", Type: "string"},
			{Name: "--column-index", Type: "int"},
			{Name: "--page-id", Type: "string"},
			{Name: "--config", Type: "json"},
			{Name: "--idempotency-key", Type: "string"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Add a field to a form (last unless --position); --type is one of the field types in `haij forms fields --help`; its texts are written in --locale (default the language the form's title is read in). --consent-statement is the sentence beside a consent field's box; haij's own for its config.consent_kind shows where none was written. --parent-id puts it inside a columns or repeater field (--column-index: a columns field's column, from 0), --page-id on a section of the form; haij's warnings (field_not_on_a_page) are in data.warnings and on stderr. Not keyed unless --idempotency-key.",
		Effect:     EffectWrite,
		Idempotent: false,
	},
	{
		Name: "haij forms fields update",
		Flags: []Flag{
			{Name: "--id", Type: "string"},
			{Name: "--form-id", Type: "string", Required: true},
			{Name: "--type", Type: "string"},
			{Name: "--label", Type: "string"},
			{Name: "--required", Type: "enum", Values: []string{"true", "false"}},
			{Name: "--position", Type: "int"},
			{Name: "--placeholder", Type: "string"},
			{Name: "--hint", Type: "string"},
			{Name: "--prompt", Type: "string"},
			{Name: "--alt-text", Type: "string"},
			{Name: "--privacy-policy-label", Type: "string"},
			{Name: "--body-html", Type: "string"},
			{Name: "--add-row-label", Type: "string"},
			{Name: "--consent-statement", Type: "string"},
			{Name: "--locale", Type: "string"},
			{Name: "--parent-id", Type: "string"},
			{Name: "--top-level", Type: "bool"},
			{Name: "--column-index", Type: "int"},
			{Name: "--page-id", Type: "string"},
			{Name: "--no-page", Type: "bool"},
			{Name: "--config", Type: "json"},
			profileFlag,
			jsonFlag,
		},
		Summary:    "Change a form field; only the flags given are sent, and --config REPLACES the whole config (a consent field's without consent_kind makes it data_processing, and so required). Its texts (--label, --placeholder, --hint, --prompt, --alt-text, --privacy-policy-label, --body-html, --add-row-label, --consent-statement) are written in --locale, one of the form's languages; \"\" removes that language's text. A consent sentence somebody wrote stays when config.consent_kind changes: send the new one with the new kind. --parent-id moves it into a columns or repeater field, --top-level out of one; --page-id puts it on a section, --no-page takes it off. haij's warnings are in data.warnings and on stderr.",
		Effect:     EffectWrite,
		Idempotent: true,
		Args:       []Arg{{Name: "field_id", Required: true}},
	},
	{
		Name:       "haij forms fields remove",
		Flags:      []Flag{{Name: "--id", Type: "string"}, {Name: "--form-id", Type: "string", Required: true}, profileFlag, jsonFlag},
		Summary:    "Delete a form field for good, with its child fields and the conditions that use it; a second call answers 404.",
		Effect:     EffectDelete,
		Idempotent: false,
		Args:       []Arg{{Name: "id", Required: true}},
	},
}
