# haij CLI — agent skill

The `haij` CLI is a single Go binary that wraps the haij Public API v1
(spec 27) and the AI Gateway (spec 26). Every command supports
`--json`, which emits a basecamp-style envelope:

```json
{
  "ok": true,
  "data": {},
  "summary": "Listed 3 forms",
  "breadcrumbs": [
    {"action": "open", "cmd": "haij forms get <id>"}
  ],
  "error": null
}
```

**List commands** (`forms list`, `forms fields list`, `entries list`,
`workflows list`, `webhooks list`, `webhooks deliveries`, `apikeys list`,
`templates list`, `contacts list`, `cases list`, `cases comments`,
`search`) put the items at `data` as a
plain array and their paging in `meta`:

```json
{
  "ok": true,
  "data": [{"id": "..."}, {"id": "..."}],
  "meta": {"has_more": true, "next_cursor": "0192..."},
  "summary": "Listed 2 contacts",
  "breadcrumbs": [{"action": "next page", "cmd": "haij contacts list --cursor 0192..."}],
  "error": null
}
```

Read the items with `jq '.data[]'`. While `meta.has_more` is true, run the
`next page` breadcrumb (or the same command with `--cursor
<meta.next_cursor>`); `next_cursor` is `null` on the last page. A list
that never pages (`apikeys list`, `forms fields list`) reads `has_more:
false`, so one loop serves every list. Other commands have no `meta`.

Before 0.13 the list sat one level down (`.data.data[]`, and
`.data.forms[]` for `forms list`) with `has_more` / `next_cursor` beside
it. That shape is gone since 0.14: `--legacy-envelope` is refused and
`HAIJ_LEGACY_ENVELOPE=1` only prints a warning. Read `.data[]` and `.meta`.

**A replayed write** carries `"replayed": true` (absent otherwise). haij
answered from its Idempotency-Key cache, so the command changed nothing
now: `data` is the answer to an earlier request with the same key, and
may no longer be the current state. The summary starts with `Replayed:`,
the first breadcrumb checks the current state, the next one (when there
is one) makes the request anew, and a human run prints a warning on
stderr. Branch on `.replayed`, not on the summary text.

This file is embedded into the binary via `//go:embed` (see
`cli/cmd/haij/main.go`); `haij --help --agent` prints it verbatim so
agents can introspect the surface without a network round-trip.

For an agent or CI job, two environment variables replace the setup:

```bash
export HAIJ_API_KEY=haij_xxx   # authenticate: no `auth login`, no config.json
export HAIJ_JSON=1             # the envelope by default: --json can be left off
haij auth whoami               # asks the server whose key it is
```

`HAIJ_BASE_URL` points `HAIJ_API_KEY` at another server (default
`https://app.haij.eu`).

`haij commands --json` describes every command: `effect` (`read`,
`write`, `delete` or `local`), `external` (sends something outside haij),
`idempotent`, positional `args` (`name`, `required`) and `flag_specs`
(`name`, `type`: bool, string, int, duration, list, json or enum with
`values`, and `required`). Check `effect` before running a command you
have not run before.

## Top-level commands

### `auth` — sign in and inspect the active profile

```bash
# Browser sign-in: shows a code, opens haij's sign-in page, waits while a
# person approves there (the page asks which workspace). One profile per
# workspace: name it after the workspace.
haij auth login --profile acme

# Or paste an API key from app.haij.eu/c/<slug>/api_keys
haij auth login --api-key haij_xxx --profile prod

# Inspect the active profile (with HAIJ_API_KEY: source "HAIJ_API_KEY",
# and the tenant comes from the server)
haij auth whoami --json

# Ask haij, live, whether the company may use the CLI and MCP and why
# (data.reason: plan_entitled, admin_granted or plan_not_entitled)
haij auth entitlements --json

# Revoke the active profile's key on the server, then drop it locally
haij auth logout
```

Browser sign-in needs a person at the browser: an agent without one uses an
API key (`--api-key`, or `HAIJ_API_KEY`). A server that does not offer browser
sign-in answers it with exit 2, `missing_api_key` ("this server does not
offer browser sign-in; use --api-key"). The key a browser sign-in makes is
the profile's: `auth logout` revokes it on the server (`data.server`:
`revoked`), and signing in again to the same profile revokes the key it held
(`data.previous_key`). A pasted API key is never revoked from the CLI
(`data.server`: `not_a_login_key`): the answer says how to revoke it in haij.

### `link` — bind a project directory to a profile

```bash
# Writes .haij/project.json with the profile name + repo metadata
haij link --profile prod
```

### `env` — pull sanitized tenant config and setup state

```bash
# API key labels, plan, webhook endpoints, installed plugins (no secrets)
haij env pull --json > .env.haij.json
```

Each of `plugins` has `settings_url`, the app's settings page in haij, and
`setup_complete` with `setup_url`, the page where its setup is done.
`setup_complete: null` means haij does not judge that app's setup, not that it
is missing: say nothing about it. `false` means a person finishes it at
`setup_url`. `new_version_waiting: true` means an update of the app waits for an
Owner or Admin, who installs or approves it at `new_version_url` (`null` when
none waits): tell the user, and go on, because the app still works as before,
without what the update adds. No command or tool does it. `env pull` prints a
line for each such app below the plugins table. These pages, and those of the
tags below, are for Owners and Admins.

`warnings` is haij's advice about the setup, `[{code, message, count,
scanned_at, url}]`, e.g. `script_loaded_twice` (the site's own HTML loads a
tracker that haij loads too, so it runs before the visitor's consent choice).
Show `message` as it is: it ends with the address in `url`, so do not add that
again. `count` is a number of hosts, not of trackers. An empty list is no
all-clear: never tell a person that the setup has no problems because of it.
`env pull` prints each as `warning: <message>` on stderr, and `--json` adds it
to the summary.

`data` also says how far the workspace is set up for email:

- `sending_domain`: `{domain, status, blocker, campaigns}`. `domain` is the
  custom sending domain or `null`; `status` is `none`, `pending`, `blocked`
  or `verified`; `blocker` names what holds verification up (e.g.
  `dmarc_missing`) or is `null`; `campaigns` is `sendable`,
  `needs_plan_upgrade` (the plan has no custom domain) or
  `needs_verified_domain`. No mail-server secret is ever included.
- `reviews`: `null` unless the Reviews app is installed and enabled, else
  `{review_url, badge: {enabled, corner, placement, dismissible}}`
  (`review_url` is `null` while no location is enabled).
- `email_layout_exists`: whether the company email layout exists (see
  `layout` below).

And what a site that embeds haij needs (`env pull` prints them under "Site
setup" and "Tags"):

- `company_key`: the loader script's `data-company-key`. It is public, not a
  secret: `haij env pull --json | jq -r '.data.company_key'`.
- `allowed_domains`: the sites forms may be framed on, e.g.
  `["shop.acme.com"]`. A form framed on any other site shows blank; an empty
  list means no outside site can frame them.
- `consent`: `{installed, enabled}`, the Consent app that shows the cookie
  banner. While `enabled` is false the site shows no banner, so a visitor
  cannot consent and a tag that waits for consent (Google Analytics) never
  fires; `env pull` says so in a `note:` line, and `--json` in the summary.
- `loader`: `{async, reason, scanned_at, pre_consent, managed_in_html}`, which
  loader script the site needs. `async: true`: the plain async `loader.js` is
  enough; `false`: the consent loader, first in `<head>`. `reason` is
  `no_rows`, `no_scan`, `theme_snippets`, `unconfirmed` or `managed_only`; the
  last three keys come from the cookie scan it rests on and are `null` without
  one. `loader` is `null` without the Consent app, where the plain async
  `loader.js` is the only snippet, and from a haij older than the key.
- `tags`: `[{kind, measurement_id, category, source, src, edit_url,
  rules_count, rules_url}]`, the tracking tags
  the site loads (a disabled one is left out). `measurement_id` is the GA4 ID of a
  `ga4` tag, `null` for any other kind; `source` is `tenant` for a tag set up
  on the Tracking page, else the key of the app that adds it; `src` is the
  address of the script a `custom_script` tag loads, else `null`; `edit_url` is
  the page where the tag is changed; `rules_count` is how many event rules it
  has and `rules_url` the page that adds one, both `null` for a tag an app adds
  and for a kind that sends no events.

A haij older than these fields sends none of them (`null` in `--json`, "not
reported" in the text). `warnings` is `[]` then, and a missing `loader` or
`setup_complete` prints no line or `-`. A missing `new_version_waiting` is
`null` and prints no line: it means unknown, not that no update waits.

#### Set up the site: domains, the consent banner, GA4

```bash
haij env domains add shop.example.com --json      # also covers www.shop.example.com
haij env domains remove old.example.com
haij env consent enable --json                    # installs the Cookie Consent app if needed
haij env tags add --measurement-id G-1A2BCD345E --json
haij env pull                                     # check: Site setup and Tags
```

- `domains add` stores a pasted URL as its bare host and answers `{domain,
  allowed_domains, added}`; `added: false` means the list held it already and
  nothing changed. A wildcard or a name without a dot is `validation_failed`.
  A list as long as the plan allows is `domain_limit_reached` (exit 1), with
  `details.limit` and `details.count`: remove `count - limit + 1` domains
  first, or the owner changes the plan. `domains remove` answers the same
  whether the domain was listed or not. Forms answer on a new site, or show
  blank on a removed one, within a few seconds.
- `consent enable` answers `{installed, enabled, installed_now}`. It never
  starts a charge: a plan without the app is `forbidden` (exit 3), and one
  that would pay for it as an add-on is `payment_required` (exit 1); then the
  owner installs it in haij, where its price shows. The banner's texts and
  design, and switching it off, are done in haij.
- `tags add` sets a GA4 tag only (`--kind ga4`, the default) under the
  `analytics` consent category: with the banner on it loads once a visitor
  allows analytics. The same ID again changes nothing (`added: false`, or a
  tag switched off is on again); another ID adds a second tag. `data` is the
  tag as `env pull` lists it, with `added`. Changing or removing a tag is done
  in haij, at its `edit_url`; its event rules are added at `rules_url`.
- None of them derives an Idempotency-Key (haij answers a repeat by itself);
  `--idempotency-key` is sent when given. MCP: `haij_add_allowed_domain`,
  `haij_remove_allowed_domain`, `haij_enable_consent`, `haij_add_ga4_tag`.

### `forms` — manage forms

```bash
# List forms scoped to the active tenant
haij forms list --json

# Fetch a specific form (its fields: haij forms fields list)
haij forms get <form_id> --json

# Create from CLI flags (a new form has no fields), then change it
haij forms create --title "Lead capture" --json
haij forms update <form_id> --title "Lead capture 2026" --display-mode one_per_page
# "Save and continue later" on the respondent's device: on, then off again
haij forms update <form_id> --save-progress-on-device
haij forms update <form_id> --save-progress-on-device=false

# Move from draft to published; prints the public link (data.widget_url)
haij forms publish <form_id>

# Back to draft: the public link stops answering
haij forms unpublish <form_id>

# Archive a published form, and move it back to draft
haij forms archive <form_id>
haij forms restore <form_id>

# Delete a form for good: cannot be undone, needs --yes
haij forms delete <form_id> --yes
```

`forms delete` removes the form with its fields, sections, conditions, entries
and their uploaded files, exports and statistics; workflows and email
templates that used it are kept, detached. It cannot be undone, so it needs
`--yes`: without it the command sends nothing and exits 2
(`confirmation_required`). Prefer `forms archive` unless the owner asked for
the form to be gone. A form an installed app owns (e.g. the Withdrawal Button
form) is `invalid_state` (exit 1): it is removed by uninstalling the app in
haij. A second delete, or an unknown id, is `not_found` (exit 5).

`save_progress_on_device` (in `forms get`, `list`, `create` and `update`) says
whether the form shows "Save and continue later", which keeps a respondent's
answers in their own browser on that device for 30 days; it is off by default.
`--save-progress-on-device` (or `=true`) turns it on and `=false` off, on
`create` and `update`; left out, the stored value stays. The MCP tools
`haij_create_form` and `haij_update_form` take `save_progress_on_device`
(boolean); `haij_update_form` also changes the title, description and display
mode, as `forms update` does.

**Texts in every language.** A form's languages are `locales` (a language is
the form's when its title is set in it; languages are added and removed in
the app), and `translations` holds every language's own texts, nothing filled
in: `{"en": {"title": …, "description": …, "submit_button_label": …}, "sv": {…}}`.
`forms get` shows them (`--json`: `data.locales`, `data.translations`, and
`data.fields[]` with each field's). `title` and `description` are read in
English when the form has English, else in its own language, which
`write_locale` names. Check a translation here, not on the form's page.
`forms get` also lists the form's sections (`data.sections[]`), the pages a
form in the Sections layout shows one at a time: `forms pages` below.

```bash
haij forms update <form_id> --locale sv --title "Kontakta oss" \
  --submit-button-label "Skicka" --success-message ""   # "" removes sv's own text
```

`forms update --locale <l>` writes the texts given (`--title`,
`--description`, `--submit-button-label`, `--success-title`,
`--success-message`, `--back-button-label`, `--next-button-label`,
`--respondent-confirmation-message`, `--save-progress-button-label`) in that
language, which must be one of the form's `locales`; the other languages keep
theirs. Without `--locale` they go to `write_locale`, the language `title`
is read in. `locale` is sent inside the form (or field) object, never beside
it; haij refuses one outside. `""`
removes that language's own text (its page then shows the widget's
fallback); `title` is never blank. A language the form does not have is
`validation_failed` and nothing is saved. MCP: `haij_update_form` takes
`locale` and the same texts.

Every form's `embed_token` (in `forms get`, `forms list`, `forms publish` and
`forms archive`, drafts included) is the value for `<haij-form token="…">` when
you embed the form on a site: `haij forms get <form_id> --json | jq -r
'.data.embed_token'`. It is not a secret. A published form's `widget_url` is its
public link, `https://…/w/<embed token>`; it is null for a draft or an archived
form. The loader's `data-company-key` is `company_key` in `haij env pull`;
`allowed_domains` there lists the sites a form may be framed on.

#### `forms fields` — build a form's fields

```bash
haij forms fields list --form-id <form_id> --json
# Without --position a field goes last
haij forms fields add --form-id <form_id> --type email --label "Work email" --required --json
haij forms fields add --form-id <form_id> --type dropdown --label "Team size" \
  --config '{"options":["1-10","11-50","51+"]}' --json
# A calculated field: {{token}} is another field's English label as a slug
haij forms fields add --form-id <form_id> --type calculated --label "Total" \
  --config '{"formula":"{{quantity}} * {{unit_price}}","prefix":"€","decimals":2}' --json
haij forms fields update <field_id> --form-id <form_id> --required false
haij forms fields remove <field_id> --form-id <form_id>
# Texts in one language: --label --placeholder --hint --prompt --alt-text
# --privacy-policy-label --body-html --consent-statement, written in --locale
haij forms fields update <field_id> --form-id <form_id> --locale de \
  --label "Ihr Name" --placeholder "Max Mustermann"
haij forms fields list --form-id <form_id> --locale de   # de's own texts; "-" where none
# A repeater: the respondent repeats the fields inside it, a row at a time
haij forms fields add --form-id <form_id> --type repeater --label "Attendees" \
  --config '{"min_rows":1,"max_rows":5}' --add-row-label "Add attendee" --json
haij forms fields add --form-id <form_id> --parent-id <repeater_id> --type short_text --label "Name" --required --json
haij forms fields add --form-id <form_id> --parent-id <repeater_id> --type email --label "Email" --json
# Move a field into a columns field's second column, or back to the top level
haij forms fields update <field_id> --form-id <form_id> --parent-id <columns_id> --column-index 1
haij forms fields update <field_id> --form-id <form_id> --top-level
```

Each field carries `placeholder` and `hint` beside `label` (read in the
language of the form's title) and `translations`, every language's own texts
(`label`, `placeholder`, `hint`, `prompt`, `alt_text`, `privacy_policy_label`,
`body_html`, `add_row_label`, `consent_statement`). `fields add` and
`fields update` write the texts given in `--locale`, one of the form's
languages, as `forms update` does; `""` removes that language's text.
A choice's labels per language are in `config.option_labels`; removing or
renaming a choice drops its labels in every language. MCP: `haij_add_field`
and `haij_update_field` take `locale` and the same texts; `haij_get_form` and
`haij_list_fields` return the translations.

Field types: `short_text long_text name number email phone date
multiple_choice dropdown checkbox radio consent file_upload rating
likert_scale hidden calculated repeater`, plus layout types that collect nothing: `heading
paragraph image divider spacer columns button`. `update --config`
**replaces** the whole config, so send every key you want kept. A consent
field's config without `consent_kind` makes it `data_processing`, so an
Email marketing field becomes a required one. `remove`
is permanent and also deletes the field's child fields and the conditions
that use it. A `calculated` field's `config.formula` uses `+ - * / ( )`,
comparisons, `AND`, `OR` and `SUM MIN MAX ABS ROUND(x, n) IF(cond, a, b)`
over `{{tokens}}` naming number, rating, likert_scale, dropdown, radio,
multiple_choice, checkbox or calculated fields; optional `decimals` (0–6,
default 2), `prefix`, `suffix`, `visible` (`"0"` hides it). It is never
required; a formula that does not parse or names no single such field is a
422 on `config`. `add` is not keyed (two dividers are a normal form): pass
`--idempotency-key` when a retry must not add a second field. Fields can
change on a published form.

**Consent fields.** A `consent` field also carries `consent_statement`, the
sentence beside its box as the form's page shows it: one somebody wrote, else
haij's own for its `config.consent_kind` (`data_processing`, the default, or
`email_marketing`). `translations` has each language's own; `config` does not
hold it. Write it with `--consent-statement`, in `--locale`; `""` removes that
language's own. A sentence somebody wrote stays, in every language, when the
kind changes, so send the new one with the new kind, once per language. MCP:
`haij_add_field` and `haij_update_field` take `consent_statement`;
`haij_update_field` refuses `config.consent_statement: null`, which would
remove nothing: send `consent_statement: ""` with `locale`. The kind also
decides whether the field is required: `data_processing` always is,
`email_marketing` never; `--required` (MCP: `required`) does not change it.
`haij_update_field` merges `config`: without `consent_kind` the field keeps
its kind, while `consent_kind: null` or `"data_processing"` turns an Email
marketing field into a required one.

**Containers.** A `columns` or `repeater` field holds other fields: each
carries `parent_field_id` (null at the top level) and `column_index` (its
column in a columns field, from 0; always 0 in a repeater), and `position`
counts among its siblings. `fields list` shows a container's fields under it,
indented. `--parent-id` on `add` puts a field inside one; on `update` it moves
one in, `--top-level` moves it out, and without `--position` it goes last
there. A `repeater` takes `short_text`, `long_text`, `number`, `email`,
`phone`, `date`, `dropdown`, `radio` and `checkbox` fields; its `config` has
`min_rows` (0–50, default 1), `max_rows` (1–50, default 10) and
`fields_per_line` (1–3, default 2), and `--add-row-label` is its Add button
text, per language. It is never required: `min_rows` says how many rows must
be there, and each field's own `--required` holds in every row. A show/hide
rule can show or hide the whole repeater but reads neither it nor a field
inside it, so a field with rules cannot move into one and a field a rule reads
cannot become one (422). Its answer is a list of rows keyed by its fields'
ids: `entries create --data '{"<repeater_id>":[{"<name_id>":"Ada","<email_id>":"ada@example.com"}]}'`;
a refusal names the row (`row 2: Email …`). MCP: `haij_add_field` and
`haij_update_field` take `parent_field_id` (null on update: the top level),
`column_index` and `add_row_label`.

#### `forms pages` — build a form in sections

A form whose display mode is `hybrid` (the Sections layout) shows its sections
one at a time, each with its own fields, title, and Back and Next buttons, and
a "section x of n" line. A long form reads better that way.

```bash
# 1. The Sections layout
haij forms update <form_id> --display-mode hybrid
# 2. One section per step; without --position each goes last
haij forms pages add --form-id <form_id> --title "About you" --json
haij forms pages add --form-id <form_id> --title "Your company" --next-button-label "Almost done" --json
# 3. Fields on a section: new ones with --page-id, existing ones moved
haij forms fields add --form-id <form_id> --type email --label "Work email" --page-id <page_id> --json
haij forms fields update <field_id> --form-id <form_id> --page-id <page_id>
# Check: the sections, and a SECTION column in the field list
haij forms pages list --form-id <form_id>
haij forms fields list --form-id <form_id>
# Translate a section's title; move a section to the front; remove an empty one
haij forms pages update <page_id> --form-id <form_id> --locale sv --title "Om dig"
haij forms pages update <page_id> --form-id <form_id> --position 0
haij forms pages remove <page_id> --form-id <form_id>
```

A section (`data`) is `{id, position, title, translations, show_heading,
next_button_label, back_button_label}`; `position` counts from 0, `title` is
null when the section shows none, and a null button label uses the form's.
`pages add` needs at least one of `--title`, `--position`, `--show-heading
true|false`, `--next-button-label`, `--back-button-label`; a position of 0 or
less appends, so put one first with `update --position 0`. `--title` is
written in `--locale` (default: the language the form's title is read in), and
the button labels are one text for every language. Adding a section never
changes the display mode.

**The trap: a field on no section is never shown.** The first section added
to a `hybrid` form takes in every field that is on none; a later one starts
empty. On a `hybrid` form that has sections, a field added without
`--page-id` (or taken off with `fields update --no-page`) is saved but
visitors never see it: haij answers a `field_not_on_a_page` warning, printed
on stderr and in `data.warnings` (and the summary) with `--json`. An update
that sends `hybrid` (`forms update --display-mode hybrid`, MCP
`haij_update_form`), also on a form that is `hybrid` already, can answer
`warnings` `[{code: fields_not_on_a_page, message, count, field_ids}]` when
the form has sections and fields on none, and `[]` otherwise. With `--json`,
read the fields' ids in `data.warnings[].field_ids`. Put each top-level one on
a section with `fields update --page-id`. `field_ids` can also hold fields
inside a columns or repeater field: such a field is on its container's section
and takes no `--page-id` of its own (422), so move the container, its
`parent_field_id` in `fields list --json`. Each field carries `form_page_id`.

`pages remove` refuses a section that still has fields (`invalid_state`, exit
1): move them first. MCP: `haij_list_pages`, `haij_add_page`,
`haij_update_page`, `haij_remove_page`, and `form_page_id` on
`haij_add_field` / `haij_update_field` (null on update: off its section);
their answers carry `warnings`.

#### Refusals of a form write that are not about the API key

- `confirm_in_app` (403, exit 3): the change could make a running workflow
  send entries to a new address outside the workspace. Nothing was saved. Give
  `error.details.url` to a person, who makes the change there; another scope or
  key does not help. `fields add`, `fields update`, `fields remove`,
  `pages remove` and `update --display-mode` can answer it. A key without the
  `write` scope is `forbidden`, also 403: read `error.code`.
- `payment_required` (402, exit 1): the workspace is at its plan's form limit.
  `create` makes no form, and `restore` and `publish` leave an archived form
  archived. `haij forms list` shows which forms there are.

### `entries` — query and submit entries

```bash
# List one form's entries, or every form's without --form-id. Pages run
# oldest first; --since starts at a date (midnight UTC) or an RFC 3339 time.
haij entries list --form-id <form_id> --since 2026-05-01 --json
haij entries list --since 2026-10-14T08:00:00Z --json

# Fetch one entry (the route is nested under its form)
haij entries get --form-id <form_id> <entry_id> --json

# Submit an entry programmatically. A repeat with the same --form-id,
# --external-id and --data within 24 hours returns the first entry (the
# CLI sends an Idempotency-Key); haij does not store the external id.
# --data is a JSON object keyed by form field id (see `haij forms get`).
haij entries create --form-id <form_id> \
  --data '{"<field_id>": "Acme", "<email_field_id>": "ops@acme.com"}' \
  --external-id ext_001 --json
```

haij checks the answers against the form's fields before it stores
anything, as the public form checks a respondent: every required field the
form's conditions show needs an answer; every key must be an answerable field
of the form (no layout fields, no `<id>_other`: an "other" answer is the text
itself); a `dropdown` or `radio` value is one of its options (or any text when
it allows "other"); `checkbox` and `multiple_choice` take a list of options;
only those two and `consent` take a list; `rating` is 1 to its `max_stars`;
`date` is `YYYY-MM-DD` within its bounds; `number`, `email` and `phone` must
be well formed; `file_upload` cannot be sent (so a form with a required one
takes no entries over the API); `calculated` is ignored. A refusal exits 1
with `validation_failed` and `error.details` mapping each field id (or the
unknown key, or `response_data`) to its messages:
`{"<field_id>": ["is required"], "<email_field_id>": ["is not a valid email address"]}`.
A person sees one `<field id>: <message>` line each. Nothing is stored (no
webhook, email or workflow) and the refusal is not kept under the
Idempotency-Key, so send the corrected `--data` straight away.

### `workflows` — manage automation pipelines

```bash
haij workflows list --json
haij workflows get <workflow_id> --json
# create makes a draft with NO steps: the API can't set steps yet, so
# --definition is refused (exit 2, steps_not_supported). A person adds the
# steps in haij. update renames it.
haij workflows create --name "Lead follow-up" --trigger-type <trigger> \
  --form-id <form_id> --json
haij workflows update <workflow_id> --name "Lead follow-up (EU)" --json
# Workflows go live in the app only: publish exits 3 with error code
# publish_in_app and the page to publish it on (error.details.url).
# Hand that URL to a person; `run` needs a published workflow.
haij workflows publish <workflow_id>
haij workflows unpublish <workflow_id>   # back to draft; idempotent
haij workflows destroy <workflow_id>

# Trigger a manual run; --idempotency-key auto-generated if omitted
haij workflows run <workflow_id> --payload "$(cat payload.json)"
```

Every workflow in `list`, `get`, `create`, `update` and `unpublish --json` has
`edit_url`: its page in haij, where a person adds its steps and publishes it,
since the API does neither. Hand it on after a create; `get` and `create`
print it without `--json` too. Over MCP, `haij_list_workflows`,
`haij_get_workflow` and `haij_create_workflow` answer it as well; renaming and
deleting have no tool.

### `templates` — email templates

```bash
haij templates list --status published --category marketing --json
haij templates get <template_id> --json        # sendable_by_api, use_company_layout, design, generation.status
haij templates preview <template_id> --locale en        # HTML; --text for plain text
# Render the contact.* and company.* tags for one contact, as a campaign would
# (escaped; other tags render their fallback or nothing). Needs the contacts scope.
haij templates preview <template_id> --contact <contact_id> --json

# Create a draft from a brief. The server answers 202 and generates the
# email with AI in the background (uses AI credits; 5 per minute per
# company). The command is keyed, so a retry returns the same draft and
# charges nothing. --wait polls until generation.status is completed.
haij templates create --name "Spring launch" \
  --brief "Announce the spring collection to newsletter subscribers" \
  --category marketing --wait --json
# Link a form and ask for a Rating block built from its Rating field:
haij templates create --name "How did we do?" --brief "Ask for a rating" \
  --form-id <form_id> --rating --json
```

`--form-id` links one of the company's forms (`validation_failed`, 422, when
it is not one) and `--rating` asks for a Rating block linked to it. When haij
cannot build that block it still makes the draft, without it, and the create's
`data.warnings` says why, as `{code, message}` with no `block_id`:
`rating_without_form` (`--rating` without `--form-id`), `rating_not_on_plan`
or `form_without_rating_field` (only the first that applies). haij reports
these with the create only; `templates get` never repeats them, so `--wait`
carries them into its result (and into `error.details.warnings` when it fails).
The MCP tool `haij_create_template` takes `form_id` and `rating` the same way.

`--use-company-layout true|false` chooses whether the company layout wraps
the template. Leave it out for haij's default: `true` when the workspace has a
layout (`haij env pull --json` → `data.email_layout_exists`), otherwise left
unset (an ordinary template then reads `false`). `false` keeps the layout off.
`templates update` changes it later while the template is a draft.
`haij_create_template` takes `use_company_layout` (boolean) the same way.

The API never publishes, sends or deletes a template: a person publishes it
in haij. It edits drafts only (below). `use_company_layout` is the effective value (a template
that never set it takes its kind's default; an ordinary one reads `false`) and
`design` is the template's own style config (colours, font, widths, button,
per-zone styles, UTM tracking); a blank value follows the workspace brand. Once
the workspace has a company layout, a template with `use_company_layout: true`
is wrapped in the layout's header and footer and sent in the layout's design;
until then every template is sent as it is, with its own design. With
`--contact`, a `--locale` the template has no copy for renders in the
template's own language and `data.locale` names it (a person also sees a
`note:` line on stderr). `name` and `subject` are per-locale maps
(`{"en": "...", "sv": "..."}`). Only a template with `sendable_by_api: true`
can be used by a send. Errors: `payment_required` (402, out of AI credits),
`ai_unavailable` (503), `ai_busy` (409, retry after a few seconds),
`rate_limit_exceeded` (429), `validation_failed` (422, `error.details` per field).

`templates get` and `templates create` always carry `data.warnings` (an
array; a person sees `warning:` lines on stderr), and so do the MCP tools
`haij_get_template` and `haij_create_template`. A create's own warnings come
first (above). Once the draft has finished generating (`templates get`,
`--wait`, or a repeat create that returns a finished draft) its blocks are
checked too, each entry `{block_id, block_type, locale?, code, message}`:
`placeholder_url` (a Button whose `url` is empty or `#`, or an Image whose
`link_url` is `#`; `locale` names the slot), `rating_without_form` (a Rating
with no `form_id`: its options link to `#`) and `form_cta_without_form` (a
Form CTA with no `form_id`: it renders nothing). A warning is not a failure
and the exit code stays 0, but fix them before the template is published and
sent: on a draft with `templates blocks update` (below), otherwise in haij.

### Editing a draft template

```bash
haij templates update <id> --subject "God jul" --locale sv --json
haij templates update <id> --design '{"accent_color":"#0e1018","font_family":null}'
haij templates update <id> --use-company-layout false --form-id ""   # "" unlinks the form
haij templates blocks add <id> --zone body --type button --position 2 \
  --content '{"label":"Shop now","url":"https://example.com/shop"}' --json
haij templates blocks add <id> --zone body --type text --body-html '<p>Hi {{contact.first_name|there}}</p>'
haij templates blocks update <id> <block_id> --locale sv --content '{"label":"Handla nu"}'
haij templates blocks move <id> <block_id> --position 0
# Inside a Columns block's second column (it takes the Columns block's zone)
haij templates blocks add <id> --parent-block-id <columns_id> --column-index 1 --type text --body-html '<p>Right</p>'
haij templates blocks move <id> <block_id> --top-level    # back out to its zone, last
haij templates blocks remove <id> <block_id>    # with any blocks inside it
haij templates locales add <id> de --json        # copies the main language into de
```

**Only a draft is edited.** A published, archived or starter template answers
`invalid_state` (422, exit 1): publish, archive and edit those in haij. A
template the AI is still writing (`generation.status` `pending` or `running`)
answers `generation_in_progress` (409, exit 1): retry after the `Retry-After`
seconds (`haij templates create --wait` waits for it). Every other refusal is
`validation_failed` with `error.details` per field (a person sees one line
each), and a refusal changes nothing. Over MCP the same edits are
`haij_update_template`, `haij_add_template_block`, `haij_update_template_block`
(also the move), `haij_remove_template_block` and `haij_add_template_locale`.

- `update` changes only what you pass. `--name` and `--subject` are written
  in `--locale` (default: the template's main language; it must be one of its
  `locales`, so add a language first). A blank name is refused. `--design` is
  merged into `design`: a key sent replaces the stored one, `null` removes it
  (it then follows the workspace brand), and a `design` read with `get` can be
  sent back whole; an unknown key or a value out of range is refused with its
  path, e.g. `design.zones.body.background_color`.
- `blocks add` puts a block in `--zone` (`header`, `body`, `footer`), last or
  at `--position` (0 is first; past the end, last). Its `--type` is one of
  `text`, `heading`, `button`, `image`, `divider`, `spacer`, `columns`,
  `merge_field`, `social_links`, `form_cta`, `rating`, `dynamic_content`
  (Rating and Dynamic content need a plan that includes them: 403). An
  uploaded image is added in haij; over the API an Image takes `content.src`
  or `content.source: "company_logo"`. Two identical adds make two blocks:
  pass the same `--idempotency-key` to make a retry safe.
- **Inside another block.** `--parent-block-id <id>` puts a block inside a
  Columns or Dynamic content block of the same template, and
  `--column-index N` says where: a Columns block's column (from 0, below its
  `content.column_count`) or a Dynamic content block's variant (its place in
  `variants`, Otherwise last); default 0. It takes that block's zone, so
  `--zone` may be left out. Only `heading`, `text`, `image`, `button`,
  `divider`, `spacer` and `merge_field` go inside one. `--position` then
  counts among the blocks in that column. A wrong parent, column or zone is
  `validation_failed` with `error.details.parent_block_id`, `column_index` or
  `zone`. `get` lists a nested block under its parent, by column.
- `blocks update` merges `--content` and `--style` into the block's copy in
  `--locale` (`null` removes a key); `--body-html` replaces a Text block's
  copy. A language with no copy of its own starts from its main language's,
  so translating one key keeps the block's link. `--parent-block-id` and
  `--column-index` move it into another block, `--top-level` out to its
  zone's top level; without `--position` it goes last there. Otherwise zone
  and type never change: remove the block and add another. `blocks move`
  takes only those (`--position`, `--parent-block-id`, `--column-index`,
  `--top-level`).
- Content values are text: a number or `true`/`false` is stored as text, and
  an object or a list is refused, except a Social links block's `links`. A
  Text block's copy is `--body-html` (sanitised as the email is), never
  `content.html`. A Columns block's `column_count` is 1, 2 or 3. A Button's
  `url`, an Image's `src` and `link_url` and each Social links `url` is an
  `http(s)`, `mailto:` or `tel:` link, `#`, or one merge tag (`{{…}}`). A
  Rating or Form CTA block's `form_id` is one of your forms.
- `locales add` copies the main language (name, subject, every block's copy)
  into the new language, then `update` and `blocks update` with that
  `--locale` translate it. A template that has it already is left as it is.
  A template an app manages with no copy for that language is refused. A
  language haij does not write email in (`ar` among them) is
  `validation_failed`, and `error.details.locale` names the ones it does; so
  is `templates create --locale`. Removing a language is done
  in haij.
- None of these sends a derived Idempotency-Key: they change state, and a
  replayed answer would report a change that did not happen.

### `layout` and `brand` — the company email layout and the workspace brand

```bash
haij layout get --json   # {id, design, blocks, created_at, updated_at}
haij brand get --json    # {core, plugins, logo_url}
haij layout create --json                                   # makes it if there is none
haij layout update --design '{"accent_color":"#0f766e","zones":{"footer":{"padding_top":24}}}'
haij layout blocks add --zone footer --type text --body-html '<p>{{company.name}} · Storgatan 1</p>'
haij layout blocks update <block_id> --locale sv --body-html '<p>…</p>'
haij layout blocks move <block_id> --position 0
haij layout blocks remove <block_id>
```

`layout get` shows the company email layout: its `design` (the one sent for
every template that uses the layout) and its `blocks`, the header and footer,
shaped as a template's blocks with a `zone` (the text lists each block's id).
A workspace has at most one. While it has none the command exits 5 with
`not_found`: the read never makes one (`haij env pull --json` →
`data.email_layout_exists`).

- `layout create` makes it as haij's email builder does on first open: the
  workspace logo (or its name as a heading) in the header, its name in the
  footer, a design that follows the brand. A layout that exists is answered
  unchanged ("nothing changed"). From then on each template whose
  `use_company_layout` is true is sent in it; a template made before then
  reads false: `templates update <id> --use-company-layout true`.
- `layout update --design` is merged as `templates update --design` is (a key
  replaces, `null` removes, a `design` read with `get` can be sent back
  whole), but the layout's design is narrower: its `zones` are `header` and
  `footer`, `template_style` stays `styled`, and `tracking` is each
  template's own; changing those is `validation_failed`, every reason at once.
- `layout blocks add|update|move|remove` work as `templates blocks` does,
  without a template id: header and footer only (a `body` block is refused),
  `--parent-block-id` and `--column-index` inside the layout's own Columns and
  Dynamic content blocks, and `--locale` one of the layout's languages (`en`,
  `sv` and `de` for a layout haij made; another is added in haij).
- Every change reaches every email sent in the layout from its next send or
  preview, campaigns already scheduled included; nothing asks first. Over MCP:
  `haij_create_email_layout`, `haij_update_email_layout`,
  `haij_add_email_layout_block`, `haij_update_email_layout_block`,
  `haij_remove_email_layout_block`.

`brand get` shows the workspace brand exactly as the SDK manifest serves it:
`core` holds the design tokens that are set (`accent`, `text_on_accent`,
`text`, `background`, `surface`, `border`, `font`, `radius`, `shadow`,
`spacing`, `logo`) and `components` (`button`, `input`, `card` with resolved,
CSS-ready properties); a token never set is absent, and `inherit` stands for
the host page's own value. `plugins` has one entry per enabled plugin that
draws on the brand, keyed by plugin key. `logo_url` is the logo's permanent
URL or `null`. Both commands only read; set the brand and edit the layout in
haij.

### `webhooks` — manage outbound webhooks

```bash
haij webhooks list --json
haij webhooks get <webhook_id> --json
# --label defaults to the URL's host. The API needs a signing secret and never
# returns it: without --secret one is generated and shown ONCE (data.secret).
haij webhooks create --url https://example.com/hook --events entry.created --json
haij webhooks update <webhook_id> --events entry.created,entry.updated --active true
# Rotate the secret; `--secret -` reads it from stdin, keeping it out of ps
# and shell history
openssl rand -hex 32 | haij webhooks update <webhook_id> --secret -
haij webhooks destroy <webhook_id>

# Delivery records (one webhook, or all), and re-queueing a failed one
haij webhooks deliveries <webhook_id> --status failed --json
haij webhooks retry <delivery_id> --webhook-id <webhook_id>

# Send a test_delivery through the real signing pipeline
haij webhooks test <webhook_id>
```

### `contacts` — contacts and email_marketing consent

Every contacts command needs the API key's `contacts` scope on top of
read/write; without it the API answers 403 (exit 3).

```bash
haij contacts list --email ada@example.com --json     # exact identifier match
haij contacts list --tag VIP --consent granted --json # filters combine with AND
haij contacts count --tag VIP --consent granted       # prints the number; --json: data.count
haij contacts get <contact_id> --json
# Find-or-create by email, external id or phone. A found contact keeps its
# name, locale and traits (first write wins); use update to change them.
haij contacts upsert --email ada@example.com --external-id crm-42 \
  --name "Ada" --locale sv --traits '{"plan":"pro"}' --json
haij contacts update <contact_id> --name "Ada L" --phone ""   # "" clears
# Merge traits: a key sent is set, null removes a key, the rest stay.
haij contacts update <contact_id> --traits '{"plan":"team","trial":null}' --json
haij contacts tag add <contact_id> "VIP customers" --json     # quote a name with spaces
haij contacts tag remove <contact_id> "vip customers"         # any letter case
haij contacts consent withdraw <contact_id>                   # idempotent
```

Every contact carries `tags`: the names of its tags, in name order with
letter case ignored (a person sees a `tags:` line and a `TAGS` column).
`tag add` reuses the company's tag of that name in any letter case and creates
a new one otherwise; the name is 1–50 characters once trimmed (422
`validation_failed` otherwise). It answers with the contact: the summary says
`Tagged contact …`, or `… already had the tag …; nothing changed` when it
carried it (MCP: `haij_tag_contact`, `haij_untag_contact`). `tag remove`
succeeds whether or not the contact carried the tag,
and the tag itself stays (rename or delete tags in haij). Both need the `write`
scope too, and neither starts a workflow or touches consent.

`update --traits` merges a JSON object into the contact's traits: each key
sent is set, a key sent as `null` is removed, a nested object is replaced
whole, and every other key stays. `{}` changes nothing. haij refuses
(422 `validation_failed`, `error.details.traits`) a value that is not an
object, `display_name` or `preferred_locale` inside it (use `--name` and
`--locale`), a NUL byte, and traits over 1 MiB as JSON once merged. The MCP
tool `haij_update_contact` takes `traits` the same way.

`consent.email_marketing` is `granted`, `withdrawn`, `denied` or `unknown`.
`--tag` is a tag's name in any letter case (an unknown name matches nothing);
`--consent` takes `granted`, `withdrawn` or `denied` (`unknown`, no decision on
file, is not a filter: the CLI refuses it with exit 2). **A consent-filtered
page reads at most 2,000 contacts, so it can hold fewer than `--limit`
contacts, none even, while `meta.has_more` is true.** Follow the `next page`
breadcrumb (it repeats the filters with `--cursor`) until `meta.has_more` is false;
a person sees a `more:` line on stderr. `contacts count` takes the same
filters, counts every contact without one, and with `--consent` is exact but
slower on a large company.
A suppressed email creates nothing (422 `contact_suppressed`); identifiers
that belong to two existing contacts answer 409 `identifier_conflict`
(merge them in the app). The API never deletes, merges or exports contacts.

**An attested consent grant is a compliance statement.** haij records
`--basis` and `--statement` word for word as proof that the person gave
permission, with this API key and its owner as the attester. Only grant
when you hold that permission, and pass `--acknowledge` yourself: it is
never assumed, and the command refuses without it (exit 2).

```bash
haij contacts consent grant <contact_id> \
  --basis "Signed up at the Malmö fair" \
  --statement "Yes, send me the monthly newsletter" \
  --obtained-at 2026-09-30T10:00:00Z --acknowledge --json
```

A contact who withdrew or was denied cannot be re-granted over the API
(409 `consent_withdrawn`); the person opts in again themselves.

### `cases` — support cases

```bash
haij cases list --status new --waiting-on team --json   # filters combine with AND
haij cases get <case_id> --json
haij cases create --subject "Invoice is missing" --body "Sent twice, nothing came" \
  --priority p1 --requester-email ada@example.com --json
haij cases update <case_id> --priority p3 --status in_progress --json
haij cases assign <case_id> --email agent@example.com --json  # or --membership-id <id>
haij cases assign <case_id> --nobody                          # leave it to nobody
haij cases close <case_id>                                    # status done; repeating changes nothing
haij cases reopen <case_id>                                   # a closed case back to new
haij cases comment <case_id> --body "Checked the logs" --internal --json
haij cases comments <case_id> --json                          # the thread, oldest first
```

A case carries `id`, `number`, `subject`, `status` (`new`, `in_progress`,
`done`, `not_now`), `priority` (`p1`, `p2`, `p3`; a create defaults to
`p2`), `waiting_on` (`team` or `customer`) and `waiting_since`, `source`
(`{kind, id, path}`; `kind` is `api`, `manual`, `chat`, …), `contact_id`,
`requester_email`, `requester_name`, `locale`, `assignee`
(`{membership_id, email}` or null), `first_response_at`, `resolved_at`,
`created_at` and `updated_at`. `list` and `comments` page oldest first,
with `meta` and a `next page` breadcrumb like every list.

`list` filters on `--status`, `--waiting-on`, `--assigned-membership-id`,
`--contact-id` and `--source`. **`contact_id` needs the API key's
`contacts` scope**: a key without it reads `contact_id` as null, and
filtering on `--contact-id` or sending one to `create` answers 403
(exit 3). `--requester-email` on `create` links the company's contact
with that address and creates none.

`create` without `--locale` leaves the case's language to haij: with a
key that has the `contacts` scope, a linked contact (by `--contact-id`,
or the existing contact `--requester-email` matches) gives the case its
own language; without that scope, or with no such contact, `locale` is
null and haij falls back to the company's default language. Pass
`--locale` (`en`, `es`, `fr`, `de`, `it`, `pt`, `nl`, `pl`, `sv`, `no`,
`da`, `fi`) to set it either way.

`create` derives an Idempotency-Key, so a rerun within 24 hours returns
the first case, marked `"replayed": true`, instead of opening a second
one (`--no-idempotency` or a new `--idempotency-key` opens another).
`update`, `assign`, `close`, `reopen` and `comment` send none: every run
reaches haij, and the same comment twice is two lines in the thread.

A case is closed with `close` (status `done`) and reopened with
`reopen`. `update --status` takes only `new`, `in_progress` and
`not_now`; `--status done` is refused before any request (exit 2,
`validation_failed`) with a breadcrumb to `close`. `assign` takes exactly
one of `--email` (the member's sign-in email), `--membership-id` and
`--nobody`.

`comment` adds a line by the team, or with `--customer` records the
customer's words; `--internal` makes a note only the team sees (not with
`--customer`). **A public team comment is recorded on the case, not sent:
haij does not email it to the customer.** Each comment carries `id`,
`case_id`, `author` (`team` or `customer`), `internal`, `body`,
`membership_id` and `created_at`.

A comment also changes the case, which the answer (the line) does not
show; read it with `get`. A public team reply makes the case wait on the
customer (`waiting_on` `customer`, `waiting_since` now), moves a `new`
case to `in_progress`, and sets `first_response_at` if it is unset. A
`--customer` comment makes the case wait on the team and brings a `done`
or `not_now` case back to `new`. An `--internal` note changes nothing on
the case: status and `waiting_on` stay.

The webhook events `case.created`, `case.assigned` and `case.closed`
subscribe like any other: `haij webhooks create --url
https://example.com/hook --events case.created,case.closed --json`.

MCP: `haij_list_cases`, `haij_get_case`, `haij_create_case`,
`haij_update_case`, `haij_assign_case`, `haij_close_case`,
`haij_reopen_case`, `haij_list_case_comments` and `haij_comment_on_case`
follow these commands; only `haij_create_case` sends an Idempotency-Key.

### `search` — find forms, entries and workflows

```bash
haij search "lead capture" --json
haij search acme --types entry --form-ids <form_id>,<form_id> --json
haij search acme --limit 20 --cursor <meta.next_cursor> --json
```

Newest first across the three types. A form matches on its title or
description, a workflow on its name, an entry on its answers. Entries are
searched within `--form-ids` (up to 100), else within the last 90 days, so
pass the form ids to reach older ones. An entry hit is ids only (`id`,
`form_id`, `submitted_at`): read it with `haij entries get --form-id
<form_id> <id>`. A blank query is a usage error (exit 2). The MCP tool
`haij_search` calls the same endpoint.

### `apikeys` — manage API keys

```bash
haij apikeys list --json             # each key's scopes and owner
# Raw token is printed exactly once on create
haij apikeys create --label "prod-deploy" --scopes read,write --json
haij apikeys revoke <api_key_id>
```

Scopes are `read`, `write`, `contacts` and `send`. A key can only mint
scopes it holds itself (403 otherwise); create a key with more in haij
under Settings → API keys. A key whose `owner` is null predates owners and
cannot send tests or request sends; `haij doctor` warns about it.

### `listen` — local dev-loop event tail

```bash
# Forwards every new event to a local URL, re-signed with HAIJ_LISTEN_DEV_SECRET.
# Resume cursor stored at .haij/listen-cursor.
haij listen --forward-to http://localhost:9999/hook \
  --events entry.created,entry.updated \
  --poll-interval=1s
```

Without `.haij/listen-cursor` it starts from now: the first poll saves the
newest event as the cursor and forwards nothing earlier (`--json` prints
`{"action":"started","cursor":…,"skipped":N}`). A cursor file that is not an
event id stops it with exit 2 and `invalid_cursor`; delete the file to start
from now.

An event `haij trigger` fired reaches the receiver with `Haij-Synthetic: true`
and `Haij-Trigger-Id`, outside the signature, as haij sends them; a real event
has neither.

### `trigger` — fire a fixture event

```bash
# From a saved JSON fixture
haij trigger entry.updated --fixture fixtures/entry-updated.json

# Inline payload
haij trigger entry.updated --inline '{"id":"...","data":{}}'
```

Every active webhook subscribed to the event type gets the payload, signed with
its real secret and marked `Haij-Synthetic: true` with a `Haij-Trigger-Id`. On a
production profile (`app.haij.eu`) with any such webhook, `trigger` stops with
exit 2 and `confirmation_required`, naming how many would get it; pass `--yes`
to send. `haij webhooks deliveries` shows `synthetic` and `trigger_id`, and the
table marks those rows `(trigger)`.

### Add-ons

A command `haij` does not know runs `haij-<name>` from PATH as `haij <name> …`, with
the same arguments; without one it exits 1 with `command_not_implemented`.

### `mcp` — stdio MCP server (Phase 4)

```bash
# Start the MCP server (used by Claude Desktop and other MCP clients)
haij mcp serve

# Read-only: list, get and search tools only; write tools are neither listed nor callable
haij mcp serve --read-only

# Print tool catalogue without starting the server
haij mcp tools --json
```

Tools: forms (`haij_list_forms`, `haij_get_form`, `haij_create_form`,
`haij_update_form`, `haij_publish_form`), form fields (`haij_list_fields`, `haij_add_field`,
`haij_update_field`, `haij_remove_field`), entries (`haij_list_entries`, `haij_get_entry`, `haij_create_entry`),
workflows (`haij_list_workflows`, `haij_get_workflow`, `haij_create_workflow`,
`haij_run_workflow`), `haij_search`, email templates (`haij_list_templates`,
`haij_get_template`, `haij_preview_template`, `haij_create_template`), editing
a draft template (`haij_update_template`, `haij_add_template_block`,
`haij_update_template_block`, `haij_remove_template_block`,
`haij_add_template_locale`), contacts (`haij_list_contacts`,
`haij_count_contacts`, `haij_get_contact`, `haij_upsert_contact`,
`haij_update_contact`, `haij_tag_contact`, `haij_untag_contact`,
`haij_withdraw_consent`), support cases (`haij_list_cases`,
`haij_get_case`, `haij_create_case`, `haij_update_case`,
`haij_assign_case`, `haij_close_case`, `haij_reopen_case`,
`haij_list_case_comments`, `haij_comment_on_case`), and the workspace reads
`haij_get_env`, `haij_get_brand` and `haij_get_email_layout` (the data of
`env pull`, `brand get` and `layout get`). The contacts tools need the
key's `contacts` scope. Unlike `haij forms fields update --config`, the
`haij_update_field` tool MERGES `config` into the field's current one (a key
set to null is removed, except `consent_statement`, where null is refused:
see Consent fields). `haij_remove_field` is destructive: it also deletes
the field's child fields and the conditions that use it. The template-editing
tools follow `templates update|blocks|locales` (drafts only; `position` alone on
`haij_update_template_block` moves a block; `haij_remove_template_block` also
deletes the blocks inside it), and `haij_tag_contact` / `haij_untag_contact`
follow `contacts tag add|remove` (`structuredContent.tagged` is false when the
contact already carried the tag). There is
deliberately no tool for an attested consent
grant: a person makes that statement with `haij contacts consent grant
--acknowledge`.

### `doctor` — preflight diagnostics

```bash
# Verifies profile, token, TLS, clock skew, ping latency. The extra `key`
# row (scopes, owner) is informational and never fails doctor.
haij doctor --json
```

## Conventions

- Exit codes:
  - `0` success;
  - `1` any other failure: network, HTTP 5xx, a missing or
    unauthenticated profile;
  - `2` usage error: unknown flag or subcommand, missing argument;
  - `3` plan gate (`plan_not_entitled`, spec test #12) or HTTP 403;
  - `4` the API key was rejected (HTTP 401);
  - `5` not found (HTTP 404).

  Branch on the envelope's `error.code` for anything finer.
- A `--flag` that `haij commands` does not list for the command is a
  usage error before anything runs: exit `2`, code `invalid_flag`,
  and the message lists the flags the command accepts.
- `--profile <name>` overrides the active profile for one command;
  `HAIJ_PROFILE=<name>` does the same for a shell session.
- `HAIJ_API_KEY=<key>` authenticates without a stored profile, and
  nothing is written to `config.json`. `HAIJ_BASE_URL` sets its server
  (default `https://app.haij.eu`). It outranks `HAIJ_PROFILE`,
  `.haij.yaml` and `default_profile`; only `--profile` beats it.
- `HAIJ_JSON=1` (or `true`) makes the envelope the default for every
  command. `--help` stays text.
- Repository-local `.haij.yaml` overrides `default_profile` when the
  cwd is inside a linked project (spec test #54).
- Creates send an Idempotency-Key derived from the profile, the command
  and the values sent (of a flag given twice, the last one; `entries
  create`'s `--data` as typed, so other spacing or key order is another
  create; never a webhook's `--secret`), so a rerun within 24h returns
  the first resource instead of a second one (spec test #22): `forms
  create`, `workflows create`, `entries create`, `templates create`,
  `cases create` and `webhooks create --secret`. That answer is marked `"replayed": true`,
  and the resource it names may since have been archived or deleted;
  check before relying on it. `--no-idempotency` (`forms create`, `cases create`), a new
  `--idempotency-key`, another `--external-id` (`entries create`) or
  another `--label` (`webhooks create`) makes a new request.
- State changes derive no key, so every run reaches haij: `forms
  publish`, `unpublish`, `archive`, `restore` and `delete`, `workflows update` and `publish`,
  `webhooks retry`, `contacts consent grant`. Before 0.13.2 they did, and
  a repeat within 24h after the state changed in between reported success
  and did nothing. `--no-idempotency` is still accepted there and changes
  nothing. An explicit `--idempotency-key` is still sent, and a reuse of
  it replays the first answer.
- Not every command is safe to rerun: check `idempotent` in `haij
  commands --json`. `workflows run` is not, unless you pass
  `--idempotency-key`; `webhooks test` and `trigger` send again every
  time; `apikeys create`, `contacts consent grant`, `webhooks create`
  without `--secret` and `cases comment` write again every time (a second
  key, another consent decision, a second webhook, another line in the
  thread).
- Every breadcrumb's `cmd` is directly pastable; concrete IDs are
  substituted for placeholders when the value is known. With `--profile`
  on the line, every command haij suggests names that profile too, so it
  reaches the same workspace.

## Plan gate

CLI access is an Advanced-plan feature. `haij auth login` calls
`GET /api/v1/entitlements` after the token is written; if `cli: false`
the login is rolled back with exit code 3 and an "Upgrade to Advanced"
message. The cached entitlement is re-checked on a 24h cadence
(spec tests #12, #14).

The MCP server enforces the same gate at startup (`haij mcp serve`
exits with a JSON-RPC error if `mcp: false`).
