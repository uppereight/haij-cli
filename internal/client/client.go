// Package client is a hand-written HTTP client for the haij Public
// API v1, following the basecamp-cli pattern (no codegen — partners
// who want a typed client run oapi-codegen against /openapi.json
// themselves; haij does not redistribute pre-generated SDKs).
//
// Concerns layered here:
//
//   - Profile-bound authentication (loads ApiKey or OAuth bearer
//     token from ~/.config/haij/config.json — see
//     internal/profile, spec 30 Phase 5).
//   - Idempotency-Key headers derived from a {profile, command, args}
//     hash for creates (spec test #22), never for a state change (#47),
//     and replay detection on the answer (ResponseInfo).
//   - Mapping HTTP-level errors into envelope.Error so the
//     basecamp-style --json output stays faithful to the API error
//     envelope from spec 27 Phase 1 (test #8).
package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/uppereight/haij-cli/internal/envelope"
)

// Config carries the runtime knobs for a single Client instance.
// Most fields are loaded from the active profile; --base-url and
// --insecure flags can override at runtime.
type Config struct {
	BaseURL     string
	Token       string
	CompanyID   string
	UserAgent   string
	HTTPClient  *http.Client
	ProfileName string
}

// Client is the haij-internal API client. It is intentionally narrow —
// just the surfaces the CLI exercises today.
type Client struct {
	cfg    Config
	signIn string // WithSignIn
	envKey bool   // the key is the one in HAIJ_API_KEY
}

// New returns a Client with sane defaults applied to cfg.
func New(cfg Config) *Client {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "haij-cli/0.0.0"
	}
	return &Client{cfg: cfg}
}

// WithSignIn gives the client the sign-in to suggest for its profile
// (authcmd.SignInCmd): in an error when the profile has no address, and as
// the SignIn of the error when haij refuses the key. "" says that the key
// is the one in HAIJ_API_KEY, which no sign-in replaces; that error then
// says where to replace it.
func (c *Client) WithSignIn(cmd string) *Client {
	c.signIn, c.envKey = cmd, cmd == ""
	return c
}

// APIError mirrors the API error envelope from spec 27 Phase 1.
// `Code` is preserved verbatim from the upstream response so the
// basecamp-style envelope's error.code round-trips faithfully
// (spec 30 test #8).
type APIError struct {
	Status  int             `json:"-"`
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
	// RetryAfter is the response's Retry-After header, verbatim (409
	// ai_busy and 429 rate_limit_exceeded send it); empty when absent.
	RetryAfter string `json:"-"`
	// SignIn is the client's WithSignIn when haij refused its key (401).
	SignIn string `json:"-"`
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// IsNotFound is the canonical 404 detector — used by `haij forms get`
// to distinguish "deleted" from "never existed" without parsing
// the message.
func (e *APIError) IsNotFound() bool {
	return e != nil && e.Status == http.StatusNotFound
}

// Form is the public-API shape of a form record. Field tags match the
// JSON keys exactly so the client can decode straight into this
// struct.
type Form struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"`
	DisplayMode string `json:"display_mode"`
	// SaveProgressOnDevice is whether the form shows "Save and continue
	// later", keeping a respondent's answers in their browser for 30 days
	// (haij#2634). Off by default; false from a server older than that.
	SaveProgressOnDevice bool   `json:"save_progress_on_device"`
	PublishedAt          string `json:"published_at"`
	FieldsCount          int    `json:"fields_count"`
	EntriesCount         int    `json:"entries_count"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
	// WidgetURL is the public link of a published form
	// (https://…/w/<embed token>), null for any other status (haij#1372).
	WidgetURL *string `json:"widget_url"`
	// EmbedToken is the form's public widget token, the value of
	// <haij-form token="…"> (haij#1399). Every form has one, drafts
	// included; it is not a secret, since widget_url carries it. Empty
	// from a server older than haij#1399.
	EmbedToken string `json:"embed_token"`
	// Locales are the form's languages (a language is the form's when its
	// title is set in it) and Translations every language's own texts,
	// keyed by locale and then by text ("title", "description",
	// "submit_button_label", …), nothing filled in (haij#2568). Title and
	// Description are read in English when the form has English, else in
	// its own language. Absent on the publication and archival answers.
	Locales      []string                     `json:"locales,omitempty"`
	Translations map[string]map[string]string `json:"translations,omitempty"`
	// WriteLocale is the language a text write without a locale lands in:
	// the one Title is read in (haij#2659). Empty from an older server.
	WriteLocale string `json:"write_locale,omitempty"`
	// Sections come with GetForm only, in position order: the pages a
	// form in the "Sections" layout shows one at a time (haij#2661).
	// ListFormPages answers the same list; the pages calls change them
	// (#80).
	Sections []FormSection `json:"sections,omitempty"`
	// Fields come with GetForm only, in position order.
	Fields []FormField `json:"fields,omitempty"`
}

// FormSection is one section (page) of a form: a form whose
// display_mode is hybrid shows its pages one at a time. Position counts
// from 0. Title is read in the form's write locale, nil when that
// language's page shows none; Translations holds every language's own
// title, nothing filled in. NextButtonLabel and BackButtonLabel are the
// page's own button texts, one for every language, nil for the form's
// (haij#1370). A server older than it sends neither those nor
// ShowHeading.
type FormSection struct {
	ID              string                       `json:"id"`
	Position        int                          `json:"position"`
	Title           *string                      `json:"title"`
	Translations    map[string]map[string]string `json:"translations,omitempty"`
	ShowHeading     *bool                        `json:"show_heading,omitempty"`
	NextButtonLabel *string                      `json:"next_button_label"`
	BackButtonLabel *string                      `json:"back_button_label"`
}

// FormPageInput is the body of a page create or update, sent under
// "page"; only the keys set are sent, and at least one must be. Title is
// written in Locale (default: the language the form's title is read
// in); "" removes that language's heading, and "" for a button label
// uses the form's. Position is an index among the form's pages from 0;
// on create, 0 or less appends the page.
type FormPageInput struct {
	Title           *string `json:"title,omitempty"`
	Locale          string  `json:"locale,omitempty"`
	Position        *int    `json:"position,omitempty"`
	ShowHeading     *bool   `json:"show_heading,omitempty"`
	NextButtonLabel *string `json:"next_button_label,omitempty"`
	BackButtonLabel *string `json:"back_button_label,omitempty"`
}

// ListFormPages returns a form's pages in position order (not paginated).
func (c *Client) ListFormPages(ctx context.Context, formID string) ([]FormSection, error) {
	var wrap struct {
		Data []FormSection `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/forms/"+url.PathEscape(formID)+"/pages", nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return wrap.Data, nil
}

// CreateFormPage adds a page to a form. The first page of a hybrid form
// takes in the fields that have no page; a later one starts empty.
// Creating a page never changes display_mode.
func (c *Client) CreateFormPage(ctx context.Context, formID string, in FormPageInput, idempotencyKey string) (*FormSection, error) {
	expectFresh(ctx, http.StatusCreated)
	var wrap struct {
		Data FormSection `json:"data"`
	}
	if err := c.do(ctx, "POST", "/api/v1/forms/"+url.PathEscape(formID)+"/pages", nil, map[string]any{"page": in}, idempotencyKey, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UpdateFormPage changes the keys set on a page.
func (c *Client) UpdateFormPage(ctx context.Context, formID, pageID string, in FormPageInput) (*FormSection, error) {
	var wrap struct {
		Data FormSection `json:"data"`
	}
	if err := c.do(ctx, "PATCH", "/api/v1/forms/"+url.PathEscape(formID)+"/pages/"+url.PathEscape(pageID), nil, map[string]any{"page": in}, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// DeleteFormPage removes a page that has no fields, with the show/hide
// rules that skip to it; a page with fields is 422 invalid_state.
func (c *Client) DeleteFormPage(ctx context.Context, formID, pageID string) error {
	return c.do(ctx, "DELETE", "/api/v1/forms/"+url.PathEscape(formID)+"/pages/"+url.PathEscape(pageID), nil, nil, "", nil)
}

// SectionTextKeys are the section texts haij keeps per language.
var SectionTextKeys = []string{"title"}

// FormTextKeys are the form texts haij keeps per language (haij#2568),
// in the order the CLI shows them.
var FormTextKeys = []string{"title", "description", "submit_button_label", "success_title", "success_message",
	"back_button_label", "next_button_label", "respondent_confirmation_message", "save_progress_button_label"}

// FieldTextKeys are the field texts haij keeps per language.
var FieldTextKeys = []string{"label", "placeholder", "hint", "prompt", "alt_text", "privacy_policy_label", "body_html", "add_row_label", "consent_statement"}

// FormPage is the cursor-paginated forms.list response.
type FormPage struct {
	Data       []Form `json:"data"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
}

// FormCreateInput is the create-form request body. Sent under a
// top-level `form:` key to match Rails strong-parameters expectations.
type FormCreateInput struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	DisplayMode string `json:"display_mode,omitempty"`
	// SaveProgressOnDevice nil sends nothing (haij's default: off).
	SaveProgressOnDevice *bool `json:"save_progress_on_device,omitempty"`
}

// Whoami is the `/api/v1/whoami` response payload.
type Whoami struct {
	CompanyID   string    `json:"company_id"`
	CompanySlug string    `json:"company_slug"`
	Plan        string    `json:"plan"`
	Scopes      []string  `json:"scopes"`
	Owner       *KeyOwner `json:"owner"`
	BaseURL     string    `json:"base_url"`
}

// KeyOwner is the member who created an API key (haij#1071). Nil for a
// key from before owners existed, or one minted by such a key: it cannot
// send tests or request sends.
type KeyOwner struct {
	MembershipID string `json:"membership_id"`
	Name         string `json:"name"`
}

// Entitlements mirrors the developer-surface entitlement snapshot from
// `/api/v1/entitlements` (spec 27 Phase 1).
type Entitlements struct {
	CLI        bool   `json:"cli"`
	MCP        bool   `json:"mcp"`
	Reason     string `json:"reason,omitempty"`
	UpgradeURL string `json:"upgrade_url,omitempty"`
	CheckedAt  string `json:"-"`
}

// ListFormsOptions controls forms.List pagination + filters.
type ListFormsOptions struct {
	Limit           int
	Cursor          string
	IncludeArchived bool
	IdempotencyKey  string
}

// ListForms returns one page of forms. `data` is decoded; pagination
// metadata is exposed so callers can drive subsequent calls.
func (c *Client) ListForms(ctx context.Context, opts ListFormsOptions) (*FormPage, error) {
	q := url.Values{}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	if opts.IncludeArchived {
		q.Set("include_archived", "true")
	}

	var out FormPage
	err := c.do(ctx, "GET", "/api/v1/forms", q, nil, "", &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetForm fetches a single form by id.
func (c *Client) GetForm(ctx context.Context, id string) (*Form, error) {
	var wrap struct {
		Data Form `json:"data"`
	}
	err := c.do(ctx, "GET", "/api/v1/forms/"+url.PathEscape(id), nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// CreateForm posts a new form.
func (c *Client) CreateForm(ctx context.Context, in FormCreateInput, idempotencyKey string) (*Form, error) {
	expectFresh(ctx, http.StatusCreated)
	body := map[string]any{"form": in}
	var wrap struct {
		Data Form `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/forms", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// PublishForm flips a draft form to published. Idempotent.
//
// The publication response carries widget_url and embed_token since
// haij#1399. A server older than that leaves them out, so when a
// published form comes back without a link PublishForm reads the form
// once more for them. The publish has happened either way: if that read
// fails the form is returned without a link.
func (c *Client) PublishForm(ctx context.Context, id, idempotencyKey string) (*Form, error) {
	var wrap struct {
		Data Form `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/forms/"+url.PathEscape(id)+"/publication", nil, nil, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	form := &wrap.Data
	if form.WidgetURL == nil && form.Status == "published" {
		if got, err := c.GetForm(ctx, id); err == nil {
			form.WidgetURL = got.WidgetURL
			if form.EmbedToken == "" {
				form.EmbedToken = got.EmbedToken
			}
		}
	}
	return form, nil
}

// ArchiveForm moves a form to archived state. Idempotent.
func (c *Client) ArchiveForm(ctx context.Context, id, idempotencyKey string) (*Form, error) {
	var wrap struct {
		Data Form `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/forms/"+url.PathEscape(id)+"/archival", nil, nil, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// FormDeletion is the answer to a form deletion: the id and deleted true.
type FormDeletion struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
}

// DeleteForm deletes a form for good, with its fields, sections, entries
// and their files (POST /forms/:id/deletion, haij#2586). It cannot be
// undone; DELETE /forms/:id only archives, which ArchiveForm does through
// /archival. A form owned by an installed app answers 422 invalid_state;
// an unknown or already deleted one 404.
func (c *Client) DeleteForm(ctx context.Context, id, idempotencyKey string) (*FormDeletion, error) {
	var wrap struct {
		Data FormDeletion `json:"data"`
	}
	if err := c.do(ctx, "POST", "/api/v1/forms/"+url.PathEscape(id)+"/deletion", nil, nil, idempotencyKey, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// RestoreForm moves an archived form back to draft (DELETE on the
// archival resource). Idempotent.
func (c *Client) RestoreForm(ctx context.Context, id, idempotencyKey string) (*Form, error) {
	var wrap struct {
		Data Form `json:"data"`
	}
	err := c.do(ctx, "DELETE", "/api/v1/forms/"+url.PathEscape(id)+"/archival", nil, nil, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UnpublishForm moves a published form back to draft (DELETE on the
// publication resource): its public link stops answering. A form that is
// not published comes back unchanged. No Idempotency-Key: haij never
// caches a DELETE, and an unpublish is a state change (#47, #52).
func (c *Client) UnpublishForm(ctx context.Context, id string) (*Form, error) {
	var wrap struct {
		Data Form `json:"data"`
	}
	err := c.do(ctx, "DELETE", "/api/v1/forms/"+url.PathEscape(id)+"/publication", nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// FormUpdateInput is the PATCH /forms/:id body. A nil field is left
// alone. Status changes go through publish/archive/restore instead.
type FormUpdateInput struct {
	// Locale is the language the texts are written in, one of the form's
	// locales; empty, the language Title is read in (haij#2568). A text
	// set to "" removes that language's own text.
	Locale                        string  `json:"locale,omitempty"`
	Title                         *string `json:"title,omitempty"`
	Description                   *string `json:"description,omitempty"`
	SubmitButtonLabel             *string `json:"submit_button_label,omitempty"`
	SuccessTitle                  *string `json:"success_title,omitempty"`
	SuccessMessage                *string `json:"success_message,omitempty"`
	BackButtonLabel               *string `json:"back_button_label,omitempty"`
	NextButtonLabel               *string `json:"next_button_label,omitempty"`
	RespondentConfirmationMessage *string `json:"respondent_confirmation_message,omitempty"`
	SaveProgressButtonLabel       *string `json:"save_progress_button_label,omitempty"`
	DisplayMode                   *string `json:"display_mode,omitempty"`
	// SaveProgressOnDevice nil keeps the stored value (haij#2634).
	SaveProgressOnDevice *bool `json:"save_progress_on_device,omitempty"`
}

// FormWarning is something haij says about a form it saved, e.g.
// fields_not_on_a_page: the form is hybrid, has pages, and Count fields
// (FieldIDs) are on none, so visitors never see them (haij#2768). A field
// write answers FieldWarning, which has no count and no ids.
type FormWarning struct {
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Count    int      `json:"count"`
	FieldIDs []string `json:"field_ids"`
}

// SavedForm is a form update's answer: the form, and haij's warnings
// about it ([] when there are none or the server sends none).
type SavedForm struct {
	Form
	Warnings []FormWarning `json:"warnings"`
}

// UpdateForm patches a form's title, description or display mode.
func (c *Client) UpdateForm(ctx context.Context, id string, in FormUpdateInput) (*SavedForm, error) {
	body := map[string]any{"form": in}
	var wrap struct {
		Data     Form          `json:"data"`
		Warnings []FormWarning `json:"warnings"`
	}
	if err := c.do(ctx, "PATCH", "/api/v1/forms/"+url.PathEscape(id), nil, body, "", &wrap); err != nil {
		return nil, err
	}
	if wrap.Warnings == nil {
		wrap.Warnings = []FormWarning{}
	}
	for i := range wrap.Warnings {
		if wrap.Warnings[i].FieldIDs == nil {
			wrap.Warnings[i].FieldIDs = []string{}
		}
	}
	return &SavedForm{Form: wrap.Data, Warnings: wrap.Warnings}, nil
}

// FormField is one field of a form.
type FormField struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Label string `json:"label"`
	// Placeholder and Hint are read in the language of the form's title,
	// null when the form's page shows none there; Translations holds every
	// language's own texts (label, placeholder, hint, prompt, alt_text,
	// privacy_policy_label, body_html, add_row_label, consent_statement),
	// nothing filled in (haij#2568).
	Placeholder *string `json:"placeholder"`
	Hint        *string `json:"hint"`
	// ConsentStatement is the sentence beside a consent field's box, as
	// the form's page shows it in the language of the form's title: one
	// somebody wrote, else haij's own for config.consent_kind. nil for
	// every other type. Each language's own is in Translations; Config
	// does not hold it. It is written as FormFieldInput.ConsentStatement
	// (--consent-statement); one somebody wrote stays, in every language,
	// when the kind changes, so the new one is sent with the new kind
	// (haij#197).
	ConsentStatement *string                      `json:"consent_statement,omitempty"`
	Translations     map[string]map[string]string `json:"translations,omitempty"`
	Required         bool                         `json:"required"`
	Position         int                          `json:"position"`
	// ParentFieldID is the columns or repeater field this field sits in,
	// null at the top level; ColumnIndex its column there (always 0 in a
	// repeater), null at the top level (haij#2641). Position counts among
	// its siblings. A repeater's fields answer inside its rows.
	ParentFieldID *string `json:"parent_field_id"`
	ColumnIndex   *int    `json:"column_index"`
	// FormPageID is the page (section) the field is on, nil for none; a
	// field in a container answers its container's page (haij#1370).
	FormPageID *string        `json:"form_page_id"`
	Config     map[string]any `json:"config"`
	CreatedAt  string         `json:"created_at,omitempty"`
}

// FormFieldInput is the create/update body, sent under "field". On
// create FieldType is required; on update every field is optional and
// Config, when set, REPLACES the whole config hash.
type FormFieldInput struct {
	FieldType *string `json:"field_type,omitempty"`
	// Locale is the language the texts are written in, one of the form's
	// locales; empty, the language the form's title is read in
	// (haij#2568). A text set to "" removes that language's own text.
	Locale             string         `json:"locale,omitempty"`
	Label              *string        `json:"label,omitempty"`
	Required           *bool          `json:"required,omitempty"`
	Position           *int           `json:"position,omitempty"`
	Placeholder        *string        `json:"placeholder,omitempty"`
	Hint               *string        `json:"hint,omitempty"`
	Prompt             *string        `json:"prompt,omitempty"`
	AltText            *string        `json:"alt_text,omitempty"`
	PrivacyPolicyLabel *string        `json:"privacy_policy_label,omitempty"`
	BodyHTML           *string        `json:"body_html,omitempty"`
	AddRowLabel        *string        `json:"add_row_label,omitempty"`
	ConsentStatement   *string        `json:"consent_statement,omitempty"`
	Config             map[string]any `json:"config,omitempty"`
	// ParentFieldID puts the field inside a columns or repeater field of
	// the form; TopLevel (update only) sends parent_field_id null, which
	// moves it out to the top level. ColumnIndex is a columns child's
	// column, from 0 (haij#2641).
	ParentFieldID *string `json:"-"`
	TopLevel      bool    `json:"-"`
	ColumnIndex   *int    `json:"column_index,omitempty"`
	// FormPageID puts the field on a page of the form; NoPage (update
	// only) sends form_page_id null, which takes it off its page
	// (haij#1370).
	FormPageID *string `json:"-"`
	NoPage     bool    `json:"-"`
}

// MarshalJSON writes parent_field_id and form_page_id as the id, as null
// (TopLevel, NoPage) or not at all: a pointer alone cannot tell "clear
// it" from "leave it as it is".
func (in FormFieldInput) MarshalJSON() ([]byte, error) {
	type plain FormFieldInput
	b, err := json.Marshal(plain(in))
	if err != nil || (in.ParentFieldID == nil && !in.TopLevel && in.FormPageID == nil && !in.NoPage) {
		return b, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	nullable := func(key string, id *string, clear bool) {
		switch {
		case id != nil:
			m[key], _ = json.Marshal(*id)
		case clear:
			m[key] = json.RawMessage("null")
		}
	}
	nullable("parent_field_id", in.ParentFieldID, in.TopLevel)
	nullable("form_page_id", in.FormPageID, in.NoPage)
	return json.Marshal(m)
}

// FieldWarning is something haij says about a field it saved, e.g.
// field_not_on_a_page: the form is hybrid, has pages, and the field is
// on none, so visitors never see it (haij#1370).
type FieldWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// SavedField is a field create or update answer: the field, and haij's
// warnings about it ([] when there are none; empty from a server older
// than haij#1370).
type SavedField struct {
	FormField
	Warnings []FieldWarning `json:"warnings"`
}

// ListFormFields returns every field of a form, by position (not paginated).
func (c *Client) ListFormFields(ctx context.Context, formID string) ([]FormField, error) {
	var wrap struct {
		Data []FormField `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/forms/"+url.PathEscape(formID)+"/fields", nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return wrap.Data, nil
}

// CreateFormField adds a field to a form; without a position it goes last.
func (c *Client) CreateFormField(ctx context.Context, formID string, in FormFieldInput, idempotencyKey string) (*SavedField, error) {
	expectFresh(ctx, http.StatusCreated)
	body := map[string]any{"field": in}
	var wrap struct {
		Data     FormField      `json:"data"`
		Warnings []FieldWarning `json:"warnings"`
	}
	if err := c.do(ctx, "POST", "/api/v1/forms/"+url.PathEscape(formID)+"/fields", nil, body, idempotencyKey, &wrap); err != nil {
		return nil, err
	}
	return savedField(wrap.Data, wrap.Warnings), nil
}

// UpdateFormField patches a field.
func (c *Client) UpdateFormField(ctx context.Context, formID, fieldID string, in FormFieldInput) (*SavedField, error) {
	body := map[string]any{"field": in}
	var wrap struct {
		Data     FormField      `json:"data"`
		Warnings []FieldWarning `json:"warnings"`
	}
	if err := c.do(ctx, "PATCH", "/api/v1/forms/"+url.PathEscape(formID)+"/fields/"+url.PathEscape(fieldID), nil, body, "", &wrap); err != nil {
		return nil, err
	}
	return savedField(wrap.Data, wrap.Warnings), nil
}

func savedField(f FormField, w []FieldWarning) *SavedField {
	if w == nil {
		w = []FieldWarning{}
	}
	return &SavedField{FormField: f, Warnings: w}
}

// DeleteFormField removes a field for good, with its child fields and
// the conditions that use it. A second call answers 404.
func (c *Client) DeleteFormField(ctx context.Context, formID, fieldID string) error {
	return c.do(ctx, "DELETE", "/api/v1/forms/"+url.PathEscape(formID)+"/fields/"+url.PathEscape(fieldID), nil, nil, "", nil)
}

// Entry is the public-API shape of a single form entry (spec 30 #23).
type Entry struct {
	ID          string `json:"id"`
	FormID      string `json:"form_id"`
	SubmittedAt string `json:"submitted_at"`
	// The server always sends both, `{}` for an entry with no answers;
	// they stay in the output even then.
	ResponseData   map[string]any `json:"response_data"`
	ResponseLabels map[string]any `json:"response_labels"`
	Data           map[string]any `json:"data,omitempty"`
	// Tracking (utm_source, utm_medium, referrer) is only sent by the
	// single-entry endpoint, not by list or create.
	Tracking map[string]any `json:"tracking,omitempty"`
}

// EntryPage is the cursor-paginated entries.list response.
type EntryPage struct {
	Data       []Entry `json:"data"`
	HasMore    bool    `json:"has_more"`
	NextCursor string  `json:"next_cursor"`
}

// ListEntriesOptions controls ListEntries. FormID scopes the list to
// one form; without it the list spans every form of the tenant. Since
// (zero for none) keeps entries created at or after that instant.
type ListEntriesOptions struct {
	FormID string
	Limit  int
	Cursor string
	Since  time.Time
}

// ListEntries returns one page of entries, oldest first: one form's
// (GET /api/v1/forms/:form_id/entries) or every form's
// (GET /api/v1/entries).
//
// The server has no time filter (a `since` parameter is ignored), but it
// pages on `id > cursor` and accepts any well-formed UUID as the
// boundary (haij#1281). Entry ids are UUIDv7, stamped by the database
// at insert (gen_uuid_v7), so Since becomes the cursor that sorts just
// before the first id of that millisecond. A later Cursor wins.
func (c *Client) ListEntries(ctx context.Context, opts ListEntriesOptions) (*EntryPage, error) {
	q := url.Values{}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	cursor := opts.Cursor
	if !opts.Since.IsZero() {
		floor := SinceCursor(opts.Since)
		if cursor == "" || (uuidShape.MatchString(cursor) && strings.ToLower(cursor) < floor) {
			cursor = floor
		}
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	path := "/api/v1/entries"
	if opts.FormID != "" {
		path = "/api/v1/forms/" + url.PathEscape(opts.FormID) + "/entries"
	}
	var out EntryPage
	if err := c.do(ctx, "GET", path, q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

var uuidShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// SinceCursor returns the UUID that sorts just before every UUIDv7 id
// stamped at or after t: t's Unix milliseconds in the first 48 bits and
// zeros after. A real v7 id of that millisecond sorts after it, because
// its version nibble is 7.
func SinceCursor(t time.Time) string {
	ms := t.UnixMilli()
	if ms < 0 {
		ms = 0
	}
	if ms >= 1<<48 {
		ms = 1<<48 - 1
	}
	return fmt.Sprintf("%08x-%04x-0000-0000-000000000000", ms>>16, ms&0xffff)
}

// ParseSince reads a --since value: an RFC 3339 timestamp, or a date
// (YYYY-MM-DD), which means midnight UTC.
func ParseSince(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%q is not a date (2026-05-01) or an RFC 3339 timestamp (2026-05-01T09:30:00Z)", s)
}

// GetEntry fetches one entry. The route is nested under its form
// (GET /api/v1/forms/:form_id/entries/:id), so both ids are required.
func (c *Client) GetEntry(ctx context.Context, formID, id string) (*Entry, error) {
	var wrap struct {
		Data Entry `json:"data"`
	}
	path := "/api/v1/forms/" + url.PathEscape(formID) + "/entries/" + url.PathEscape(id)
	if err := c.do(ctx, "GET", path, nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// EntryCreateInput is the create-entry request body.
// ExternalID is sent along but haij does not store it (form_submissions
// has no such column); callers fold it into the Idempotency-Key.
type EntryCreateInput struct {
	FormID       string         `json:"-"`
	ExternalID   string         `json:"external_id,omitempty"`
	ResponseData map[string]any `json:"response_data"`
}

// CreateEntry posts a new entry to a form and returns the created
// Entry. Pass an Idempotency-Key for retry-safe submission semantics.
func (c *Client) CreateEntry(ctx context.Context, in EntryCreateInput, idempotencyKey string) (*Entry, error) {
	expectFresh(ctx, http.StatusCreated)
	if in.FormID == "" {
		return nil, errors.New("client: CreateEntry requires FormID")
	}
	body := map[string]any{
		"response_data": in.ResponseData,
	}
	if in.ExternalID != "" {
		body["external_id"] = in.ExternalID
	}
	var wrap struct {
		Data Entry `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/forms/"+url.PathEscape(in.FormID)+"/entries", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// Workflow is the public-API shape of a workflow (spec 30 #25-#26).
type Workflow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	TriggerType string `json:"trigger_type,omitempty"`
	FormID      string `json:"form_id,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	// EditURL is the workflow's page in haij, where a person adds its
	// steps and publishes it (haij#2986).
	EditURL string `json:"edit_url,omitempty"`
}

// WorkflowPage is the cursor-paginated workflows.list response.
type WorkflowPage struct {
	Data       []Workflow `json:"data"`
	HasMore    bool       `json:"has_more"`
	NextCursor string     `json:"next_cursor"`
}

// WorkflowInput is shared between create and update: the only fields
// the API takes. A workflow's steps have no API route yet (haij#1064).
type WorkflowInput struct {
	Name        string `json:"name,omitempty"`
	TriggerType string `json:"trigger_type,omitempty"`
	FormID      string `json:"form_id,omitempty"`
}

// WorkflowExecution is the response from `haij workflows run`.
type WorkflowExecution struct {
	ExecutionID string `json:"execution_id"`
	Status      string `json:"status"`
	StartedAt   string `json:"started_at,omitempty"`
}

// ListWorkflows returns one page of workflows.
func (c *Client) ListWorkflows(ctx context.Context, limit int, cursor string) (*WorkflowPage, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out WorkflowPage
	err := c.do(ctx, "GET", "/api/v1/workflows", q, nil, "", &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetWorkflow fetches a single workflow by id.
func (c *Client) GetWorkflow(ctx context.Context, id string) (*Workflow, error) {
	var wrap struct {
		Data Workflow `json:"data"`
	}
	err := c.do(ctx, "GET", "/api/v1/workflows/"+url.PathEscape(id), nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// CreateWorkflow posts a new workflow.
func (c *Client) CreateWorkflow(ctx context.Context, in WorkflowInput, idempotencyKey string) (*Workflow, error) {
	expectFresh(ctx, http.StatusCreated)
	body := map[string]any{"workflow": in}
	var wrap struct {
		Data Workflow `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/workflows", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UpdateWorkflow patches an existing workflow.
func (c *Client) UpdateWorkflow(ctx context.Context, id string, in WorkflowInput, idempotencyKey string) (*Workflow, error) {
	body := map[string]any{"workflow": in}
	var wrap struct {
		Data Workflow `json:"data"`
	}
	err := c.do(ctx, "PATCH", "/api/v1/workflows/"+url.PathEscape(id), nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// PublishWorkflow flips a draft workflow to published.
func (c *Client) PublishWorkflow(ctx context.Context, id, idempotencyKey string) (*Workflow, error) {
	var wrap struct {
		Data Workflow `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/workflows/"+url.PathEscape(id)+"/publication", nil, nil, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UnpublishWorkflow moves a workflow back to draft. Idempotent: a draft
// answers 200 unchanged. published_at keeps the last publication.
func (c *Client) UnpublishWorkflow(ctx context.Context, id string) (*Workflow, error) {
	var wrap struct {
		Data Workflow `json:"data"`
	}
	if err := c.do(ctx, "DELETE", "/api/v1/workflows/"+url.PathEscape(id)+"/publication", nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// DestroyWorkflow deletes a workflow by id. Returns nil on success.
func (c *Client) DestroyWorkflow(ctx context.Context, id, idempotencyKey string) error {
	return c.do(ctx, "DELETE", "/api/v1/workflows/"+url.PathEscape(id), nil, nil, idempotencyKey, nil)
}

// RunWorkflow dispatches a published workflow with a payload.
func (c *Client) RunWorkflow(ctx context.Context, id string, payload map[string]any, idempotencyKey string) (*WorkflowExecution, error) {
	expectFresh(ctx, http.StatusAccepted)
	body := map[string]any{"payload": payload}
	var wrap struct {
		Data WorkflowExecution `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/workflows/"+url.PathEscape(id)+"/runs", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// SearchHit is one hit of GET /api/v1/search (haij#1012). Type is
// "form", "entry" or "workflow" and decides which other fields are set:
// a form has Title, Status, Snippet and UpdatedAt; an entry has FormID
// and SubmittedAt only (no answers: fetch it with GetEntry); a workflow
// has Name, Status and TriggerType. It marshals back to exactly the
// object the server sent, so --json and the MCP tool pass the hit
// through unchanged, a type added later included.
type SearchHit struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Snippet     string `json:"snippet"`
	UpdatedAt   string `json:"updated_at"`
	FormID      string `json:"form_id"`
	SubmittedAt string `json:"submitted_at"`
	Name        string `json:"name"`
	TriggerType string `json:"trigger_type"`

	raw json.RawMessage
}

// searchHitFields is SearchHit without its methods, for decoding.
type searchHitFields SearchHit

// UnmarshalJSON decodes the fields and keeps the server's object.
func (h *SearchHit) UnmarshalJSON(b []byte) error {
	var f searchHitFields
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*h = SearchHit(f)
	h.raw = append(json.RawMessage(nil), b...)
	return nil
}

// MarshalJSON returns the object the server sent.
func (h SearchHit) MarshalJSON() ([]byte, error) {
	if h.raw != nil {
		return h.raw, nil
	}
	return json.Marshal(searchHitFields(h))
}

// SearchPage is the cursor-paginated search response.
type SearchPage struct {
	Data       []SearchHit `json:"data"`
	HasMore    bool        `json:"has_more"`
	NextCursor string      `json:"next_cursor"`
}

// SearchOptions controls Search. Query is required (the server answers
// a blank one with 422). Types narrows the hit types (form, entry,
// workflow; all three when empty). Entries are searched within FormIDs
// (at most 100), else within the last 90 days.
type SearchOptions struct {
	Query   string
	Types   []string
	FormIDs []string
	Limit   int
	Cursor  string
}

// Search returns one page of the tenant's forms, entries and workflows
// matching opts.Query, newest first across the three types.
func (c *Client) Search(ctx context.Context, opts SearchOptions) (*SearchPage, error) {
	q := url.Values{}
	q.Set("q", opts.Query)
	for _, t := range opts.Types {
		q.Add("types[]", t)
	}
	for _, id := range opts.FormIDs {
		q.Add("form_ids[]", id)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	var out SearchPage
	if err := c.do(ctx, "GET", "/api/v1/search", q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Webhook is the public-API shape of a webhook subscription
// (spec 30 #27, #28). The signing secret is NEVER returned over the wire
// after creation — `secret_prefix` is the safe substitute.
type Webhook struct {
	ID              string   `json:"id"`
	URL             string   `json:"url,omitempty"`
	EndpointURL     string   `json:"endpoint_url,omitempty"`
	Label           string   `json:"label,omitempty"`
	Events          []string `json:"events"`
	Active          bool     `json:"active"`
	Enabled         bool     `json:"enabled,omitempty"`
	SecretPrefix    string   `json:"secret_prefix,omitempty"`
	DeliveriesCount int      `json:"deliveries_count,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
}

// WebhookPage is the cursor-paginated webhooks.list response.
type WebhookPage struct {
	Data       []Webhook `json:"data"`
	HasMore    bool      `json:"has_more"`
	NextCursor string    `json:"next_cursor"`
}

// WebhookInput is the create-webhook request body. The API requires
// Label, EndpointURL and a Secret of 16+ characters; the secret signs
// every delivery and is never returned.
type WebhookInput struct {
	Label       string   `json:"label"`
	EndpointURL string   `json:"endpoint_url"`
	Secret      string   `json:"secret"`
	Events      []string `json:"events"`
}

// WebhookUpdateInput is the PATCH body. A nil field is left alone;
// Events, when set, replaces the whole list; a new Secret rotates the
// signing key.
type WebhookUpdateInput struct {
	Label       *string  `json:"label,omitempty"`
	EndpointURL *string  `json:"endpoint_url,omitempty"`
	Secret      *string  `json:"secret,omitempty"`
	Active      *bool    `json:"active,omitempty"`
	Events      []string `json:"events,omitempty"`
}

// WebhookDelivery is one delivery attempt record. Status is pending,
// succeeded, failed or exhausted (in_progress and delivered are legacy).
type WebhookDelivery struct {
	ID             string  `json:"id"`
	WebhookID      string  `json:"webhook_id"`
	EventType      string  `json:"event_type"`
	Status         string  `json:"status"`
	AttemptCount   int     `json:"attempt_count"`
	ResponseStatus *int    `json:"response_status"`
	ResponseBody   *string `json:"response_body"`
	ErrorMessage   *string `json:"error_message"`
	DeliveredAt    *string `json:"delivered_at"`
	CreatedAt      string  `json:"created_at"`
	// Synthetic marks a delivery `haij trigger` fired; TriggerID is that
	// call's event_id, nil on a real delivery (haij#1027).
	Synthetic bool    `json:"synthetic"`
	TriggerID *string `json:"trigger_id"`
}

// WebhookDeliveryPage is the cursor-paginated deliveries list.
type WebhookDeliveryPage struct {
	Data       []WebhookDelivery `json:"data"`
	HasMore    bool              `json:"has_more"`
	NextCursor string            `json:"next_cursor"`
}

// ListWebhookDeliveriesOptions controls the deliveries list. With
// WebhookID it reads that webhook's deliveries, otherwise every
// webhook's. Status and EventType are exact filters.
type ListWebhookDeliveriesOptions struct {
	WebhookID string
	Status    string
	EventType string
	Limit     int
	Cursor    string
}

// WebhookTestResult mirrors the synchronous test_deliveries response.
type WebhookTestResult struct {
	Status         string `json:"status"`
	ResponseStatus int    `json:"response_status"`
	ResponseBody   string `json:"response_body"`
	DurationMs     int    `json:"duration_ms"`
}

// ListWebhooks returns one page of webhook subscriptions.
func (c *Client) ListWebhooks(ctx context.Context, limit int, cursor string) (*WebhookPage, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out WebhookPage
	err := c.do(ctx, "GET", "/api/v1/webhooks", q, nil, "", &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetWebhook fetches a single webhook by id.
func (c *Client) GetWebhook(ctx context.Context, id string) (*Webhook, error) {
	var wrap struct {
		Data Webhook `json:"data"`
	}
	err := c.do(ctx, "GET", "/api/v1/webhooks/"+url.PathEscape(id), nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// CreateWebhook posts a new webhook subscription.
func (c *Client) CreateWebhook(ctx context.Context, in WebhookInput, idempotencyKey string) (*Webhook, error) {
	expectFresh(ctx, http.StatusCreated)
	body := map[string]any{"webhook": in}
	var wrap struct {
		Data Webhook `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/webhooks", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UpdateWebhook patches a webhook subscription.
func (c *Client) UpdateWebhook(ctx context.Context, id string, in WebhookUpdateInput) (*Webhook, error) {
	body := map[string]any{"webhook": in}
	var wrap struct {
		Data Webhook `json:"data"`
	}
	if err := c.do(ctx, "PATCH", "/api/v1/webhooks/"+url.PathEscape(id), nil, body, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// ListWebhookDeliveries returns one page of delivery records.
func (c *Client) ListWebhookDeliveries(ctx context.Context, opts ListWebhookDeliveriesOptions) (*WebhookDeliveryPage, error) {
	q := url.Values{}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	if opts.Status != "" {
		q.Set("status", opts.Status)
	}
	if opts.EventType != "" {
		q.Set("event_type", opts.EventType)
	}
	path := "/api/v1/webhook_deliveries"
	if opts.WebhookID != "" {
		path = "/api/v1/webhooks/" + url.PathEscape(opts.WebhookID) + "/deliveries"
	}
	var out WebhookDeliveryPage
	if err := c.do(ctx, "GET", path, q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RetryWebhookDelivery re-queues a failed delivery (only status failed;
// anything else answers 422 invalid_state). It answers 200 with the
// delivery reset to pending.
func (c *Client) RetryWebhookDelivery(ctx context.Context, webhookID, deliveryID, idempotencyKey string) (*WebhookDelivery, error) {
	var wrap struct {
		Data WebhookDelivery `json:"data"`
	}
	path := "/api/v1/webhooks/" + url.PathEscape(webhookID) + "/deliveries/" + url.PathEscape(deliveryID) + "/retries"
	if err := c.do(ctx, "POST", path, nil, nil, idempotencyKey, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// DestroyWebhook deletes a webhook subscription by id.
func (c *Client) DestroyWebhook(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/api/v1/webhooks/"+url.PathEscape(id), nil, nil, "", nil)
}

// TestWebhook posts a synchronous test delivery and returns the
// receiver's response.
func (c *Client) TestWebhook(ctx context.Context, id string) (*WebhookTestResult, error) {
	var wrap struct {
		Data WebhookTestResult `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/webhooks/"+url.PathEscape(id)+"/test_deliveries", nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// EmailTemplate is the public-API shape of an email template
// (haij#1070). Name and subject are per-locale maps ({"en": "..."}),
// never strings. The list answers the summary; get and create add
// Generation and Blocks. Only a template with SendableByAPI may be
// used by a later send request. UseCompanyLayout is the effective
// value (the template's kind decides when it never set one) and Design is
// the template's own style config; a blank design value follows the
// workspace brand. Both only matter for the sent email once the workspace
// has a company layout (GetEmailLayout, Env.EmailLayoutExists).
type EmailTemplate struct {
	ID             string            `json:"id"`
	Name           map[string]string `json:"name"`
	Subject        map[string]string `json:"subject"`
	Description    string            `json:"description"`
	Status         string            `json:"status"`
	Category       string            `json:"category"`
	Starter        bool              `json:"starter"`
	OwnerPluginKey string            `json:"owner_plugin_key"`
	FormID         string            `json:"form_id"`
	Locales        []string          `json:"locales"`
	SendableByAPI  bool              `json:"sendable_by_api"`
	// UseCompanyLayout and Design arrived with haij#2558.
	UseCompanyLayout bool                     `json:"use_company_layout"`
	Design           map[string]any           `json:"design"`
	CreatedAt        string                   `json:"created_at,omitempty"`
	UpdatedAt        string                   `json:"updated_at,omitempty"`
	Generation       *EmailTemplateGeneration `json:"generation,omitempty"`
	Blocks           []map[string]any         `json:"blocks,omitempty"`
}

// EmailTemplateGeneration is the state of a template's AI generation:
// none, pending, running, completed or failed.
type EmailTemplateGeneration struct {
	Status string `json:"status"`
}

// EmailTemplatePage is the cursor-paginated email_templates.list response.
type EmailTemplatePage struct {
	Data       []EmailTemplate `json:"data"`
	HasMore    bool            `json:"has_more"`
	NextCursor string          `json:"next_cursor"`
}

// ListEmailTemplatesOptions controls email_templates.list. Status and
// Category filter server-side; the server answers 422 for unknown values.
type ListEmailTemplatesOptions struct {
	Limit    int
	Cursor   string
	Status   string
	Category string
}

// EmailTemplateCreateInput is the create-from-a-brief request body. Name
// is authored in Locale (default: the company's default locale). FormID
// links one of the company's forms (422 when it is not one) and Rating
// asks for a Rating block linked to it (haij#2578); when haij cannot
// build that block it makes the draft without it and says why in the
// answer's warnings. UseCompanyLayout chooses whether the company
// layout wraps the template (haij#2581); nil sends nothing, so haij's
// default applies: true when the workspace has a layout, otherwise left
// unset. UpdateEmailTemplate changes it later on a draft (haij#2582).
type EmailTemplateCreateInput struct {
	Name             string `json:"name"`
	Brief            string `json:"brief"`
	Category         string `json:"category,omitempty"`
	Locale           string `json:"locale,omitempty"`
	FormID           string `json:"form_id,omitempty"`
	Rating           bool   `json:"rating,omitempty"`
	UseCompanyLayout *bool  `json:"use_company_layout,omitempty"`
}

// EmailTemplateCreateWarning is one entry of a create's warnings
// (haij#2578): why a requested Rating block will not be built. Code is
// rating_without_form, rating_not_on_plan or form_without_rating_field;
// haij reports only the first that applies.
type EmailTemplateCreateWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// EmailTemplatePreview is one locale of a template compiled in memory:
// merge tags left as written, or, for a contact, its contact.* and
// company.* tags rendered as a campaign send renders them.
type EmailTemplatePreview struct {
	Locale string `json:"locale"`
	HTML   string `json:"html"`
	Text   string `json:"text"`
}

// ListEmailTemplates returns one page of email templates, starters included.
func (c *Client) ListEmailTemplates(ctx context.Context, opts ListEmailTemplatesOptions) (*EmailTemplatePage, error) {
	q := url.Values{}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	if opts.Status != "" {
		q.Set("status", opts.Status)
	}
	if opts.Category != "" {
		q.Set("category", opts.Category)
	}
	var out EmailTemplatePage
	if err := c.do(ctx, "GET", "/api/v1/email_templates", q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetEmailTemplate fetches one email template with its blocks and
// generation state.
func (c *Client) GetEmailTemplate(ctx context.Context, id string) (*EmailTemplate, error) {
	var wrap struct {
		Data EmailTemplate `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/email_templates/"+url.PathEscape(id), nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// PreviewEmailTemplate compiles one locale of a template (empty locale:
// the template's own). With a contactID the contact.* and company.* tags
// render for that contact (needs the contacts scope, haij#2558), and a
// locale the template has no copy for falls back to its own language.
// The server writes nothing.
func (c *Client) PreviewEmailTemplate(ctx context.Context, id, locale, contactID string) (*EmailTemplatePreview, error) {
	q := url.Values{}
	if locale != "" {
		q.Set("locale", locale)
	}
	if contactID != "" {
		q.Set("contact_id", contactID)
	}
	var wrap struct {
		Data EmailTemplatePreview `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/email_templates/"+url.PathEscape(id)+"/preview", q, nil, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// CreateEmailTemplate creates a draft from a brief and queues its AI
// generation; the server answers 202 with the draft (generation pending)
// and its warnings, never nil (empty when nothing stops a requested
// Rating block, or none was asked for). Always send an Idempotency-Key:
// a repeat returns the first answer and charges no credits.
func (c *Client) CreateEmailTemplate(ctx context.Context, in EmailTemplateCreateInput, idempotencyKey string) (*EmailTemplate, []EmailTemplateCreateWarning, error) {
	expectFresh(ctx, http.StatusAccepted)
	body := map[string]any{"email_template": in}
	var wrap struct {
		Data     EmailTemplate                `json:"data"`
		Warnings []EmailTemplateCreateWarning `json:"warnings"`
	}
	if err := c.do(ctx, "POST", "/api/v1/email_templates", nil, body, idempotencyKey, &wrap); err != nil {
		return nil, nil, err
	}
	if wrap.Warnings == nil {
		wrap.Warnings = []EmailTemplateCreateWarning{}
	}
	return &wrap.Data, wrap.Warnings, nil
}

// EmailTemplateUpdateInput is a draft template's PATCH (haij#2582). Only
// the keys set are sent. Name and Subject are written in Locale (default:
// the template's main language, which must be one of its locales).
// Design is merged into the template's design: a key sent replaces the
// stored one and a nil value removes it. FormID set to "" unlinks the
// form (sent as null).
type EmailTemplateUpdateInput struct {
	Locale           string
	Name             *string
	Subject          *string
	Design           map[string]any
	UseCompanyLayout *bool
	FormID           *string
}

// Empty reports whether the input would change nothing.
func (in EmailTemplateUpdateInput) Empty() bool {
	return in.Name == nil && in.Subject == nil && len(in.Design) == 0 && in.UseCompanyLayout == nil && in.FormID == nil
}

func (in EmailTemplateUpdateInput) body() map[string]any {
	b := map[string]any{}
	if in.Locale != "" {
		b["locale"] = in.Locale
	}
	if in.Name != nil {
		b["name"] = *in.Name
	}
	if in.Subject != nil {
		b["subject"] = *in.Subject
	}
	if len(in.Design) > 0 {
		b["design"] = in.Design
	}
	if in.UseCompanyLayout != nil {
		b["use_company_layout"] = *in.UseCompanyLayout
	}
	if in.FormID != nil {
		if *in.FormID == "" {
			b["form_id"] = nil
		} else {
			b["form_id"] = *in.FormID
		}
	}
	return b
}

// EmailTemplateBlock is one block of a template as haij#2582's block
// writes answer it. Content holds the block's settings and copy per
// locale (a legacy block may carry one flat hash); BodyHTML is a Text
// block's copy per locale.
type EmailTemplateBlock struct {
	ID            string            `json:"id"`
	Zone          string            `json:"zone"`
	BlockType     string            `json:"block_type"`
	Position      int               `json:"position"`
	ParentBlockID *string           `json:"parent_block_id"`
	ColumnIndex   *int              `json:"column_index"`
	Content       map[string]any    `json:"content"`
	BodyHTML      map[string]string `json:"body_html"`
	Style         map[string]any    `json:"style"`
}

// EmailTemplateBlockInput is a block create or update (haij#2582), for a
// template's blocks and the company layout's alike. Zone and BlockType
// are for create only (they never change; a block put inside another
// takes that block's zone, so Zone may be left out then). Content and
// Style merge into the block's copy in Locale (a nil value removes a
// key); BodyHTML replaces a Text block's copy in Locale; Position is a
// place among the block's siblings, from 0. ParentBlockID puts the block
// inside a Columns or Dynamic content block, in ColumnIndex (a column
// from 0, or a variant's place; default 0); TopLevel (update only) sends
// parent_block_id null, which moves it out to its zone (haij#2773).
type EmailTemplateBlockInput struct {
	Zone          string         `json:"zone,omitempty"`
	BlockType     string         `json:"block_type,omitempty"`
	Position      *int           `json:"position,omitempty"`
	Locale        string         `json:"locale,omitempty"`
	Content       map[string]any `json:"content,omitempty"`
	BodyHTML      *string        `json:"body_html,omitempty"`
	Style         map[string]any `json:"style,omitempty"`
	ParentBlockID *string        `json:"-"`
	TopLevel      bool           `json:"-"`
	ColumnIndex   *int           `json:"column_index,omitempty"`
}

// MarshalJSON writes parent_block_id as the id, as null with TopLevel,
// or not at all.
func (in EmailTemplateBlockInput) MarshalJSON() ([]byte, error) {
	type plain EmailTemplateBlockInput
	b, err := json.Marshal(plain(in))
	if err != nil || (in.ParentBlockID == nil && !in.TopLevel) {
		return b, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m["parent_block_id"] = json.RawMessage("null")
	if in.ParentBlockID != nil {
		m["parent_block_id"], _ = json.Marshal(*in.ParentBlockID)
	}
	return json.Marshal(m)
}

// Moves reports whether the input moves the block: a position, a parent,
// the top level or a column.
func (in EmailTemplateBlockInput) Moves() bool {
	return in.Position != nil || in.ParentBlockID != nil || in.TopLevel || in.ColumnIndex != nil
}

// UpdateEmailTemplate changes a draft template (haij#2582): 200 with the
// template as GetEmailTemplate answers it. A template that is not a
// draft, or a starter, is 422 invalid_state; one the AI is writing is
// 409 generation_in_progress with Retry-After. No Idempotency-Key: it is
// a state change, and a replay would report a change that did not happen.
func (c *Client) UpdateEmailTemplate(ctx context.Context, id string, in EmailTemplateUpdateInput) (*EmailTemplate, error) {
	var wrap struct {
		Data EmailTemplate `json:"data"`
	}
	body := map[string]any{"email_template": in.body()}
	if err := c.do(ctx, "PATCH", "/api/v1/email_templates/"+url.PathEscape(id), nil, body, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// CreateEmailTemplateBlock adds a block to a draft template's zone, or
// inside one of its Columns or Dynamic content blocks (201). The key is the caller's own (--idempotency-key) or empty:
// two identical blocks are a reasonable request, so none is derived.
func (c *Client) CreateEmailTemplateBlock(ctx context.Context, templateID string, in EmailTemplateBlockInput, idempotencyKey string) (*EmailTemplateBlock, error) {
	expectFresh(ctx, http.StatusCreated)
	var wrap struct {
		Data EmailTemplateBlock `json:"data"`
	}
	body := map[string]any{"block": in}
	if err := c.do(ctx, "POST", "/api/v1/email_templates/"+url.PathEscape(templateID)+"/blocks", nil, body, idempotencyKey, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UpdateEmailTemplateBlock changes or moves a block of a draft template
// (200 with the block).
func (c *Client) UpdateEmailTemplateBlock(ctx context.Context, templateID, blockID string, in EmailTemplateBlockInput) (*EmailTemplateBlock, error) {
	var wrap struct {
		Data EmailTemplateBlock `json:"data"`
	}
	body := map[string]any{"block": in}
	path := "/api/v1/email_templates/" + url.PathEscape(templateID) + "/blocks/" + url.PathEscape(blockID)
	if err := c.do(ctx, "PATCH", path, nil, body, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// DeleteEmailTemplateBlock deletes a block of a draft template, with the
// blocks inside it when it is a Columns or Dynamic content block (204).
func (c *Client) DeleteEmailTemplateBlock(ctx context.Context, templateID, blockID string) error {
	path := "/api/v1/email_templates/" + url.PathEscape(templateID) + "/blocks/" + url.PathEscape(blockID)
	return c.do(ctx, "DELETE", path, nil, nil, "", nil)
}

// AddEmailTemplateLocale copies a draft template's main language into
// locale (haij#2582). added is true on 201, false on 200 (the template
// had it already; nothing changed). A template an app manages with no
// copy to fill the language from is 422.
func (c *Client) AddEmailTemplateLocale(ctx context.Context, templateID, locale string) (t *EmailTemplate, added bool, err error) {
	var wrap struct {
		Data EmailTemplate `json:"data"`
	}
	status, err := c.doStatus(ctx, "POST", "/api/v1/email_templates/"+url.PathEscape(templateID)+"/locales", nil, map[string]string{"locale": locale}, "", &wrap)
	if err != nil {
		return nil, false, err
	}
	return &wrap.Data, status == http.StatusCreated, nil
}

// Contact is the public-API shape of a contact (haij#1071). Nullable
// fields stay pointers so --json prints null, not "". Consent carries
// the email_marketing state as the send gate reads it: granted,
// withdrawn, denied or unknown.
type Contact struct {
	ID              string         `json:"id"`
	Email           *string        `json:"email"`
	Phone           *string        `json:"phone"`
	DisplayName     *string        `json:"display_name"`
	PreferredLocale *string        `json:"preferred_locale"`
	Traits          map[string]any `json:"traits"`
	// Tags are the names of the contact's tags in name order, letter case
	// aside (haij#2605).
	Tags          []string            `json:"tags"`
	Identifiers   []ContactIdentifier `json:"identifiers"`
	FirstSeenAt   string              `json:"first_seen_at,omitempty"`
	LastSeenAt    string              `json:"last_seen_at,omitempty"`
	LastEngagedAt *string             `json:"last_engaged_at"`
	Consent       ContactConsent      `json:"consent"`
	CreatedAt     string              `json:"created_at,omitempty"`
	UpdatedAt     string              `json:"updated_at,omitempty"`
}

// ContactIdentifier is one email, external_id or phone a contact is
// known by.
type ContactIdentifier struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// ContactConsent is the contact's consent state per purpose.
type ContactConsent struct {
	EmailMarketing string `json:"email_marketing"`
}

// ContactPage is the cursor-paginated contacts.list response.
type ContactPage struct {
	Data       []Contact `json:"data"`
	HasMore    bool      `json:"has_more"`
	NextCursor string    `json:"next_cursor"`
}

// ContactConsentStates are the values the consent filter takes: the
// email_marketing states a decision can leave. "unknown" (no decision on
// file) is a state a contact reports, not one the API filters on.
var ContactConsentStates = []string{"granted", "withdrawn", "denied"}

// ContactFilter is what contacts.list and contacts.count match, combined
// with AND. Email and ExternalID are exact identifier matches (the email
// case-folded server-side), Tag a tag's name in any letter case (an
// unknown name matches nothing) and Consent the email_marketing state
// (one of ContactConsentStates; anything else is 422).
type ContactFilter struct {
	Email      string
	ExternalID string
	Tag        string
	Consent    string
}

func (f ContactFilter) query(q url.Values) {
	if f.Email != "" {
		q.Set("email", f.Email)
	}
	if f.ExternalID != "" {
		q.Set("external_id", f.ExternalID)
	}
	if f.Tag != "" {
		q.Set("tag", f.Tag)
	}
	if f.Consent != "" {
		q.Set("consent", f.Consent)
	}
}

// ListContactsOptions controls contacts.list. A consent-filtered page
// reads at most 2,000 contacts, so it can hold fewer than Limit (none,
// even) while HasMore is true: follow NextCursor, with the same filter,
// until HasMore is false.
type ListContactsOptions struct {
	ContactFilter
	Limit  int
	Cursor string
}

// ContactUpsertInput is the find-or-create body. At least one of Email,
// ExternalID or Phone is required. On a found contact the server keeps
// its name, locale and traits (first write wins) and attaches any new
// identifier.
type ContactUpsertInput struct {
	Email           string         `json:"email,omitempty"`
	ExternalID      string         `json:"external_id,omitempty"`
	Phone           string         `json:"phone,omitempty"`
	DisplayName     string         `json:"display_name,omitempty"`
	PreferredLocale string         `json:"preferred_locale,omitempty"`
	Traits          map[string]any `json:"traits,omitempty"`
}

// ContactUpdateInput is the PATCH body. A nil field is left alone; a
// pointer to "" clears it. Traits merge into the contact's traits
// (haij#2605): each key sent is set, a key sent as null is removed, a
// nested object is replaced whole, and every other key stays.
type ContactUpdateInput struct {
	DisplayName     *string        `json:"display_name,omitempty"`
	Phone           *string        `json:"phone,omitempty"`
	PreferredLocale *string        `json:"preferred_locale,omitempty"`
	Traits          map[string]any `json:"traits,omitempty"`
}

// ConsentGrantInput is an attested email_marketing grant. Acknowledged
// must be true: the caller has read what attesting means. Basis and
// Statement are recorded verbatim; IP and UserAgent are recorded as the
// caller's word.
type ConsentGrantInput struct {
	Purpose      string `json:"purpose"`
	Basis        string `json:"basis"`
	Statement    string `json:"statement"`
	ObtainedAt   string `json:"obtained_at"`
	Acknowledged bool   `json:"acknowledged"`
	IP           string `json:"ip,omitempty"`
	UserAgent    string `json:"user_agent,omitempty"`
}

// ConsentDecision is the recorded grant.
type ConsentDecision struct {
	ContactID  string `json:"contact_id"`
	Purpose    string `json:"purpose"`
	State      string `json:"state"`
	Basis      string `json:"basis"`
	Source     string `json:"source"`
	OccurredAt string `json:"occurred_at"`
	RecordedAt string `json:"recorded_at"`
}

// ListContacts returns one page of contacts. Needs the contacts scope.
func (c *Client) ListContacts(ctx context.Context, opts ListContactsOptions) (*ContactPage, error) {
	q := url.Values{}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	opts.ContactFilter.query(q)
	var out ContactPage
	if err := c.do(ctx, "GET", "/api/v1/contacts", q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CountContacts counts the contacts the filter matches (every contact
// without one). Needs the contacts scope. With Consent the server reads
// every matching contact, so the count is exact but slower.
func (c *Client) CountContacts(ctx context.Context, f ContactFilter) (int, error) {
	q := url.Values{}
	f.query(q)
	var wrap struct {
		Data struct {
			Count int `json:"count"`
		} `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/contacts/count", q, nil, "", &wrap); err != nil {
		return 0, err
	}
	return wrap.Data.Count, nil
}

// GetContact fetches one contact.
func (c *Client) GetContact(ctx context.Context, id string) (*Contact, error) {
	var wrap struct {
		Data Contact `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/contacts/"+url.PathEscape(id), nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UpsertContact finds or creates a contact by its identifiers. created
// is true when the server answered 201 (new), false on 200 (found).
func (c *Client) UpsertContact(ctx context.Context, in ContactUpsertInput) (contact *Contact, created bool, err error) {
	body := map[string]any{"contact": in}
	var wrap struct {
		Data Contact `json:"data"`
	}
	status, err := c.doStatus(ctx, "POST", "/api/v1/contacts", nil, body, "", &wrap)
	if err != nil {
		return nil, false, err
	}
	return &wrap.Data, status == http.StatusCreated, nil
}

// AddContactTag puts the company's tag of that name, in any letter case,
// on a contact; a new name creates the tag (haij#2605). created is true
// on 201 (the contact did not carry it), false on 200 (it did, and
// nothing was written). A name haij cannot take is 422.
func (c *Client) AddContactTag(ctx context.Context, contactID, name string) (contact *Contact, created bool, err error) {
	body := map[string]any{"tag": map[string]string{"name": name}}
	var wrap struct {
		Data Contact `json:"data"`
	}
	status, err := c.doStatus(ctx, "POST", "/api/v1/contacts/"+url.PathEscape(contactID)+"/tags", nil, body, "", &wrap)
	if err != nil {
		return nil, false, err
	}
	return &wrap.Data, status == http.StatusCreated, nil
}

// RemoveContactTag takes the tag of that name, in any letter case, off a
// contact. haij answers 204 whether or not the contact carried it, and
// the tag itself stays (haij#2605).
func (c *Client) RemoveContactTag(ctx context.Context, contactID, name string) error {
	return c.do(ctx, "DELETE", "/api/v1/contacts/"+url.PathEscape(contactID)+"/tags/"+url.PathEscape(name), nil, nil, "", nil)
}

// UpdateContact patches a contact's display name, phone, locale or
// traits.
func (c *Client) UpdateContact(ctx context.Context, id string, in ContactUpdateInput) (*Contact, error) {
	body := map[string]any{"contact": in}
	var wrap struct {
		Data Contact `json:"data"`
	}
	if err := c.do(ctx, "PATCH", "/api/v1/contacts/"+url.PathEscape(id), nil, body, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// GrantConsent records an attested email_marketing grant for a contact.
func (c *Client) GrantConsent(ctx context.Context, contactID string, in ConsentGrantInput, idempotencyKey string) (*ConsentDecision, error) {
	expectFresh(ctx, http.StatusCreated)
	body := map[string]any{"consent": in}
	var wrap struct {
		Data ConsentDecision `json:"data"`
	}
	if err := c.do(ctx, "POST", "/api/v1/contacts/"+url.PathEscape(contactID)+"/consents", nil, body, idempotencyKey, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// WithdrawConsent withdraws a contact's email_marketing consent.
// Idempotent: an already-withdrawn contact answers 204 too.
func (c *Client) WithdrawConsent(ctx context.Context, contactID string) error {
	return c.do(ctx, "DELETE", "/api/v1/contacts/"+url.PathEscape(contactID)+"/consents/email_marketing", nil, nil, "", nil)
}

// APIKey is the public-API shape of a tenant API key (spec 30 #29).
// `RawToken` is populated ONLY on the create response — server-side
// it is never persisted, so the operator must capture it once.
type APIKey struct {
	ID          string    `json:"id"`
	Label       string    `json:"label"`
	Scopes      []string  `json:"scopes"`
	Owner       *KeyOwner `json:"owner"`
	Prefix      string    `json:"prefix,omitempty"`
	TokenPrefix string    `json:"token_prefix,omitempty"`
	RawToken    string    `json:"raw_token,omitempty"`
	RevokedAt   string    `json:"revoked_at,omitempty"`
	LastUsedAt  string    `json:"last_used_at,omitempty"`
	CreatedAt   string    `json:"created_at,omitempty"`
}

// APIKeyPage is the apikeys.list response.
type APIKeyPage struct {
	Data []APIKey `json:"data"`
}

// APIKeyInput is the create-apikey request body.
type APIKeyInput struct {
	Label  string   `json:"label"`
	Scopes []string `json:"scopes"`
}

// ListAPIKeys returns the active+revoked api keys for the tenant.
func (c *Client) ListAPIKeys(ctx context.Context) (*APIKeyPage, error) {
	var out APIKeyPage
	err := c.do(ctx, "GET", "/api/v1/api_keys", nil, nil, "", &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateAPIKey provisions a new API key. The response includes the
// raw_token exactly once — callers MUST surface it to the operator
// because it cannot be retrieved later.
func (c *Client) CreateAPIKey(ctx context.Context, in APIKeyInput, idempotencyKey string) (*APIKey, error) {
	expectFresh(ctx, http.StatusCreated)
	body := map[string]any{"api_key": in}
	var wrap struct {
		Data APIKey `json:"data"`
	}
	err := c.do(ctx, "POST", "/api/v1/api_keys", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// RevokeAPIKey marks an api key revoked. Server records revoked_at.
func (c *Client) RevokeAPIKey(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/api/v1/api_keys/"+url.PathEscape(id), nil, nil, "", nil)
}

// Event is the public-API shape of a behavioral / webhook event row
// surfaced by `GET /api/v1/events?since_cursor=<uuidv7>` (spec 30 #30).
// Only the fields the CLI needs to forward are typed — `Payload` is the
// canonical webhook body the haij `listen` forwarder re-signs with the
// local dev secret before POSTing to --forward-to.
type Event struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	OccurredAt string         `json:"occurred_at,omitempty"`
	ReceivedAt string         `json:"received_at,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
	// Synthetic is true on a delivery `haij trigger` fired
	// (POST /api/v1/triggers), whose TriggerID is that call's event_id;
	// a real event has false and nil (haij#1027).
	Synthetic bool    `json:"synthetic,omitempty"`
	TriggerID *string `json:"trigger_id,omitempty"`
}

// EventPage is the cursor-paginated events.list response. The
// `next_cursor` is always set to the last event's UUIDv7 id so the CLI
// can resume polling from there.
type EventPage struct {
	Data       []Event `json:"data"`
	HasMore    bool    `json:"has_more"`
	NextCursor string  `json:"next_cursor"`
}

// ListEventsOptions controls events.List filters.
type ListEventsOptions struct {
	SinceCursor string
	Names       []string
	Limit       int
}

// ListEvents tails /api/v1/events: events strictly newer than
// `since_cursor` (UUIDv7 sort order). Without a cursor the server
// returns up to the last hour; `haij listen` forwards none of those and
// starts from the newest (haij-cli#4). A cursor that is not a UUID is
// 422 validation_failed (haij#1030).
func (c *Client) ListEvents(ctx context.Context, opts ListEventsOptions) (*EventPage, error) {
	q := url.Values{}
	if opts.SinceCursor != "" {
		q.Set("since_cursor", opts.SinceCursor)
	}
	if len(opts.Names) > 0 {
		q.Set("names", strings.Join(opts.Names, ","))
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	var out EventPage
	err := c.do(ctx, "GET", "/api/v1/events", q, nil, "", &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// EnvAPIKey is the sanitized api_keys[] entry from /api/v1/env.
// Spec test #17: ONLY label + prefix — never the raw bearer token.
type EnvAPIKey struct {
	Label  string `json:"label"`
	Prefix string `json:"prefix"`
}

// EnvWebhook is the sanitized webhooks[] entry from /api/v1/env.
// Spec test #17: id + url + events + enabled — never the signing secret.
type EnvWebhook struct {
	ID      string   `json:"id"`
	URL     string   `json:"url"`
	Events  []string `json:"events"`
	Enabled bool     `json:"enabled"`
}

// EnvPlugin is the sanitized plugins[] entry from /api/v1/env. Settings
// JSONB is intentionally omitted — it can carry third-party OAuth
// refresh tokens. SettingsURL and SetupURL are pages in haij, for Owners
// and Admins. A nil SetupComplete means haij does not judge this app's
// setup, never "not done"; SetupURL is nil with it (haij#2986).
// NewVersionWaiting is true while an update of the app waits for an Owner
// or Admin, who installs or approves it at NewVersionURL; the app keeps
// working as before until then. NewVersionURL is nil when none waits
// (haij#3193). A server older than these keys sends none of them.
type EnvPlugin struct {
	Key               string  `json:"key"`
	Name              string  `json:"name"`
	Version           int     `json:"version"`
	InstalledAt       string  `json:"installed_at"`
	SettingsURL       *string `json:"settings_url"`
	SetupComplete     *bool   `json:"setup_complete"`
	SetupURL          *string `json:"setup_url"`
	NewVersionWaiting *bool   `json:"new_version_waiting"`
	NewVersionURL     *string `json:"new_version_url"`
}

// EnvSendingDomain is the workspace's own sending domain (haij#2558).
// Status is none, pending, blocked or verified; Blocker names what holds
// verification up (e.g. dmarc_missing) when one is known; Campaigns is
// sendable, needs_plan_upgrade or needs_verified_domain.
type EnvSendingDomain struct {
	Domain    *string `json:"domain"`
	Status    string  `json:"status"`
	Blocker   *string `json:"blocker"`
	Campaigns string  `json:"campaigns"`
}

// EnvReviews is the Reviews plugin's settings, present only while the
// plugin is installed and enabled (haij#2558). ReviewURL is nil while no
// location is enabled.
type EnvReviews struct {
	ReviewURL *string         `json:"review_url"`
	Badge     EnvReviewsBadge `json:"badge"`
}

// EnvReviewsBadge is the rating badge's display settings. Corner is
// bottom_left or bottom_right; Placement corner or action_button.
type EnvReviewsBadge struct {
	Enabled     bool   `json:"enabled"`
	Corner      string `json:"corner"`
	Placement   string `json:"placement"`
	Dismissible bool   `json:"dismissible"`
}

// Env is the full /api/v1/env payload — the tenant's developer-facing
// configuration with all credentials redacted. No mail-config secret
// reaches it: SendingDomain is the domain and its state only.
type Env struct {
	Plan              string            `json:"plan"`
	APIKeys           []EnvAPIKey       `json:"api_keys"`
	Webhooks          []EnvWebhook      `json:"webhooks"`
	Plugins           []EnvPlugin       `json:"plugins"`
	SendingDomain     *EnvSendingDomain `json:"sending_domain"`
	Reviews           *EnvReviews       `json:"reviews"`
	EmailLayoutExists bool              `json:"email_layout_exists"`
	// The site setup (haij#2569, #24). CompanyKey is the loader's
	// data-company-key, public by design; AllowedDomains the sites forms
	// may be framed on (empty: none outside haij); Consent the cookie
	// banner app; Tags the tracking tags the site loads. A server older
	// than haij#2569 sends none of them, and --json then shows null,
	// which an empty list never is.
	CompanyKey     *string     `json:"company_key"`
	AllowedDomains []string    `json:"allowed_domains"`
	Consent        *EnvConsent `json:"consent"`
	Tags           []EnvTag    `json:"tags"`
	// Loader is nil without the Consent app and from a server older than
	// the key. Warnings comes from the answer's top level, beside data;
	// EnvPull makes it [] when there are none or the server sends none.
	Loader   *EnvLoader   `json:"loader"`
	Warnings []EnvWarning `json:"warnings"`
}

// EnvLoader is which loader script haij's install pages show, why, and
// the finished cookie scan that rests on (haij#2986). Async true: the
// plain async loader.js is enough; false: the consent loader, first in
// <head>. ScannedAt, PreConsent and ManagedInHTML are nil without a scan.
type EnvLoader struct {
	Async         bool    `json:"async"`
	Reason        string  `json:"reason"`
	ScannedAt     *string `json:"scanned_at"`
	PreConsent    *int    `json:"pre_consent"`
	ManagedInHTML *int    `json:"managed_in_html"`
}

// EnvWarning is haij's advice about the setup, e.g. script_loaded_twice.
// Message is one line that ends with URL: show it as it is, and do not
// print URL again. Count is a number of hosts, not of trackers. An empty
// list is no all-clear (haij#2986).
type EnvWarning struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Count     int    `json:"count"`
	ScannedAt string `json:"scanned_at"`
	URL       string `json:"url"`
}

// EnvConsent is the Consent app: Installed whether it is installed at
// all, Enabled whether it is switched on, so the site shows its banner.
type EnvConsent struct {
	Installed bool `json:"installed"`
	Enabled   bool `json:"enabled"`
}

// EnvTag is one tracking tag the site loads; a disabled one is not
// listed. MeasurementID is the GA4 ID of a ga4 tag, nil for any other
// kind; Source is "tenant" for a tag set up on the Tracking page, else
// the key of the app that adds it.
type EnvTag struct {
	Kind          string  `json:"kind"`
	MeasurementID *string `json:"measurement_id"`
	Category      string  `json:"category"`
	Source        string  `json:"source"`
	// Src is the address of the script a custom_script tag loads, nil for
	// any other kind and for one that only fires a pixel (haij#2941).
	Src *string `json:"src"`
	// EditURL is where the tag is changed in haij and RulesURL the page
	// that adds an event rule to it, both for Owners and Admins. RulesCount
	// is how many event rules it has; it and RulesURL are nil for a tag an
	// app adds and for a kind that sends no events (haij#2986).
	EditURL    *string `json:"edit_url"`
	RulesCount *int    `json:"rules_count"`
	RulesURL   *string `json:"rules_url"`
}

// EnvPull fetches the sanitized tenant config snapshot — the network
// half of `haij env pull`. Spec 30 test #17.
func (c *Client) EnvPull(ctx context.Context) (*Env, error) {
	var wrap struct {
		Data     Env          `json:"data"`
		Warnings []EnvWarning `json:"warnings"`
	}
	err := c.do(ctx, "GET", "/api/v1/env", nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	wrap.Data.Warnings = wrap.Warnings
	if wrap.Data.Warnings == nil {
		wrap.Data.Warnings = []EnvWarning{}
	}
	return &wrap.Data, nil
}

// AllowedDomainResult answers an allowed-domain add (haij#2762): the
// host as stored and the whole list after it. Added is true on 201,
// false on 200 (the list held it already; nothing changed).
type AllowedDomainResult struct {
	Domain         string   `json:"domain"`
	AllowedDomains []string `json:"allowed_domains"`
	Added          bool     `json:"added"`
}

// AddAllowedDomain lets the forms be framed on domain (and its
// subdomains). A URL is stored as its bare host. A list as long as the
// plan allows answers 422 domain_limit_reached, with details.limit and
// details.count. No Idempotency-Key is derived: haij answers a repeat 200
// on its own, and a derived key would replay "added" after a removal.
func (c *Client) AddAllowedDomain(ctx context.Context, domain, idempotencyKey string) (*AllowedDomainResult, error) {
	var wrap struct {
		Data AllowedDomainResult `json:"data"`
	}
	body := map[string]any{"allowed_domain": map[string]string{"domain": domain}}
	status, err := c.doStatus(ctx, "POST", "/api/v1/allowed_domains", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	wrap.Data.Added = status == http.StatusCreated
	return &wrap.Data, nil
}

// RemoveAllowedDomain takes domain off the list; a domain the list does
// not hold answers 204 too.
func (c *Client) RemoveAllowedDomain(ctx context.Context, domain string) error {
	return c.do(ctx, "DELETE", "/api/v1/allowed_domains/"+url.PathEscape(domain), nil, nil, "", nil)
}

// ConsentActivation answers a consent activation: the state env reads as
// consent. InstalledNow is true on 201 (this call installed the Cookie
// Consent app), false on 200 (it was installed; now it is on).
type ConsentActivation struct {
	EnvConsent
	InstalledNow bool `json:"installed_now"`
}

// EnableConsent installs the Cookie Consent app when the workspace lacks
// it and switches it on. It never starts a charge: a plan without the app
// is 403, an install that would be billed 402 payment_required. Switching
// it off is done in haij.
func (c *Client) EnableConsent(ctx context.Context, idempotencyKey string) (*ConsentActivation, error) {
	var wrap struct {
		Data EnvConsent `json:"data"`
	}
	status, err := c.doStatus(ctx, "POST", "/api/v1/consent/activation", nil, nil, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &ConsentActivation{EnvConsent: wrap.Data, InstalledNow: status == http.StatusCreated}, nil
}

// TrackingTagResult answers a tag add: the tag as env lists it. Added
// is true on 201, false on 200 (the workspace had a GA4 tag of its own
// with that ID; one switched off is on again).
type TrackingTagResult struct {
	EnvTag
	Added bool `json:"added"`
}

// AddGA4Tag makes the site load Google Analytics 4 with measurementID,
// under the analytics consent category. Another ID adds a second tag;
// changing or removing one is done in haij.
func (c *Client) AddGA4Tag(ctx context.Context, measurementID, idempotencyKey string) (*TrackingTagResult, error) {
	var wrap struct {
		Data EnvTag `json:"data"`
	}
	body := map[string]any{"tracking_tag": map[string]string{"kind": "ga4", "measurement_id": measurementID}}
	status, err := c.doStatus(ctx, "POST", "/api/v1/tracking_tags", nil, body, idempotencyKey, &wrap)
	if err != nil {
		return nil, err
	}
	return &TrackingTagResult{EnvTag: wrap.Data, Added: status == http.StatusCreated}, nil
}

// Brand is the workspace brand as the SDK manifest serves it
// (haij#2558): Core holds the design tokens that are set and the resolved
// properties of the parts every surface draws (core.components), Plugins
// the same per enabled plugin that draws on the brand, keyed by plugin
// key. LogoURL is nil while the workspace has no logo. A workspace that
// never set a brand answers the blank brand.
type Brand struct {
	Core    map[string]any `json:"core"`
	Plugins map[string]any `json:"plugins"`
	LogoURL *string        `json:"logo_url"`
}

// GetBrand reads the workspace brand. The server stores nothing.
func (c *Client) GetBrand(ctx context.Context) (*Brand, error) {
	var wrap struct {
		Data Brand `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/brand", nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// EmailLayout is the company email layout (haij#2558): the design and
// the header and footer blocks that wrap every template with
// use_company_layout. Blocks are shaped as a template's are.
type EmailLayout struct {
	ID        string           `json:"id"`
	Design    map[string]any   `json:"design"`
	Blocks    []map[string]any `json:"blocks"`
	CreatedAt string           `json:"created_at,omitempty"`
	UpdatedAt string           `json:"updated_at,omitempty"`
}

// CreateEmailLayout makes the company email layout as the app's email
// builder does on first open (haij#2774): the workspace logo or name in
// the header, its name in the footer, a design that follows the brand.
// made is true on 201, false on 200 (the workspace had one; unchanged).
func (c *Client) CreateEmailLayout(ctx context.Context, idempotencyKey string) (l *EmailLayout, made bool, err error) {
	var wrap struct {
		Data EmailLayout `json:"data"`
	}
	status, err := c.doStatus(ctx, "POST", "/api/v1/email_layout", nil, nil, idempotencyKey, &wrap)
	if err != nil {
		return nil, false, err
	}
	return &wrap.Data, status == http.StatusCreated, nil
}

// UpdateEmailLayout merges design into the layout's design: a key sent
// replaces the stored one, null removes it. Its zones are header and
// footer only, template_style stays styled and tracking is each
// template's own (422 otherwise). 404 while the workspace has none. The
// change reaches every email sent in the layout from its next send.
func (c *Client) UpdateEmailLayout(ctx context.Context, design map[string]any) (*EmailLayout, error) {
	var wrap struct {
		Data EmailLayout `json:"data"`
	}
	body := map[string]any{"email_layout": map[string]any{"design": design}}
	if err := c.do(ctx, "PATCH", "/api/v1/email_layout", nil, body, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// CreateEmailLayoutBlock adds a block to the layout's header or footer,
// with the rules and answers of CreateEmailTemplateBlock; a body block is
// 422. Locale is one of the layout's languages.
func (c *Client) CreateEmailLayoutBlock(ctx context.Context, in EmailTemplateBlockInput, idempotencyKey string) (*EmailTemplateBlock, error) {
	expectFresh(ctx, http.StatusCreated)
	var wrap struct {
		Data EmailTemplateBlock `json:"data"`
	}
	if err := c.do(ctx, "POST", "/api/v1/email_layout/blocks", nil, map[string]any{"block": in}, idempotencyKey, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// UpdateEmailLayoutBlock changes or moves a block of the layout.
func (c *Client) UpdateEmailLayoutBlock(ctx context.Context, blockID string, in EmailTemplateBlockInput) (*EmailTemplateBlock, error) {
	var wrap struct {
		Data EmailTemplateBlock `json:"data"`
	}
	if err := c.do(ctx, "PATCH", "/api/v1/email_layout/blocks/"+url.PathEscape(blockID), nil, map[string]any{"block": in}, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// DeleteEmailLayoutBlock deletes a block of the layout, with the blocks
// inside it (204).
func (c *Client) DeleteEmailLayoutBlock(ctx context.Context, blockID string) error {
	return c.do(ctx, "DELETE", "/api/v1/email_layout/blocks/"+url.PathEscape(blockID), nil, nil, "", nil)
}

// GetEmailLayout reads the company email layout. A workspace without one
// answers 404 not_found: the read never makes one.
func (c *Client) GetEmailLayout(ctx context.Context) (*EmailLayout, error) {
	var wrap struct {
		Data EmailLayout `json:"data"`
	}
	if err := c.do(ctx, "GET", "/api/v1/email_layout", nil, nil, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// RevokeLoginKey revokes the client's own key on the server (DELETE
// /oauth/device/token with the key as Bearer, RFC 7009). haij revokes
// only a key that a browser sign-in made: 204. A key pasted from Settings
// answers 400 unsupported_token_type and keeps working; an unknown or
// revoked key 401; a server without browser sign-in 404. The caller reads
// the status from the *APIError.
func (c *Client) RevokeLoginKey(ctx context.Context) error {
	return c.do(ctx, "DELETE", "/oauth/device/token", nil, nil, "", nil)
}

// Whoami fetches the active profile's identity from `/api/v1/whoami`.
func (c *Client) Whoami(ctx context.Context) (*Whoami, error) {
	var wrap struct {
		Data Whoami `json:"data"`
	}
	err := c.do(ctx, "GET", "/api/v1/whoami", nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// Entitlements fetches the developer-surface entitlement snapshot.
func (c *Client) Entitlements(ctx context.Context) (*Entitlements, error) {
	var wrap struct {
		Data Entitlements `json:"data"`
	}
	err := c.do(ctx, "GET", "/api/v1/entitlements", nil, nil, "", &wrap)
	if err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// Ping is a placeholder used by `haij doctor` (spec test #36) until
// the generated SDK lands.
func (c *Client) Ping(ctx context.Context) error {
	if c.cfg.BaseURL == "" {
		return c.noAddress()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/health", nil)
	if err != nil {
		return err
	}
	c.applyHeaders(req, "")
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return errors.New("client: ping failed with status " + resp.Status)
	}
	return nil
}

// PostJSON is a thin exported wrapper around `do` for ad-hoc REST
// surfaces that don't yet have a typed client method (e.g.
// /api/v1/triggers used by `haij trigger`). Use the typed methods
// (CreateForm, RunWorkflow, …) for endpoints that warrant a real
// model.
func (c *Client) PostJSON(ctx context.Context, path string, body any, idempotencyKey string, out any) error {
	return c.do(ctx, "POST", path, nil, body, idempotencyKey, out)
}

// do is the shared request helper. It serializes body, applies the
// auth + idempotency headers, decodes JSON into `out`, and maps non-2xx
// responses into typed *APIError values.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, idempotencyKey string, out any) error {
	_, err := c.doStatus(ctx, method, path, query, body, idempotencyKey, out)
	return err
}

// doStatus is do that also returns the HTTP status of a 2xx answer, for
// the endpoints whose 200 and 201 mean different things.
func (c *Client) doStatus(ctx context.Context, method, path string, query url.Values, body any, idempotencyKey string, out any) (int, error) {
	if c.cfg.BaseURL == "" {
		return 0, c.noAddress()
	}
	endpoint, err := url.Parse(c.cfg.BaseURL)
	if err != nil {
		return 0, fmt.Errorf("client: invalid base_url: %w", err)
	}
	// path arrives escaped (each segment through url.PathEscape). Set as
	// Path alone it would be escaped again on the wire: a tag named
	// "VIP customers" would reach haij as "VIP%20customers" (#64).
	// url.PathEscape leaves "." and ".." as they are, and a proxy or the
	// server may resolve such a segment: a tag or id of ".." in
	// DELETE …/contacts/X/tags/.. would name …/contacts/X. An id or name
	// from a caller (an MCP agent included) never gets to move the request.
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			// validation_failed, refused before a request: the CLI exits 1
			// with that code and MCP answers it, never network_error.
			return 0, &APIError{Code: "validation_failed",
				Message: fmt.Sprintf("an id or name may not be %q: it would change which path %s %s reaches", seg, method, path)}
		}
	}
	rawPath := strings.TrimRight(endpoint.EscapedPath(), "/") + path
	unescaped, err := url.PathUnescape(rawPath)
	if err != nil {
		return 0, fmt.Errorf("client: invalid path %q: %w", path, err)
	}
	endpoint.Path, endpoint.RawPath = unescaped, rawPath
	if query != nil {
		endpoint.RawQuery = query.Encode()
	}

	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("client: marshal body: %w", err)
		}
		reader = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), reader)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.applyHeaders(req, idempotencyKey)

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("client: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	noteResponse(ctx, method, idempotencyKey != "", resp)

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("client: read body: %w", err)
	}

	if resp.StatusCode/100 != 2 {
		apiErr := parseAPIError(resp, respBody)
		if apiErr.Status == http.StatusUnauthorized {
			apiErr.SignIn = c.signIn
			if c.envKey {
				apiErr.Message = "the key in HAIJ_API_KEY was refused: " + strings.TrimRight(apiErr.Error(), ". ") +
					". Replace it there with a new one, made in haij under Settings → API keys, or check HAIJ_BASE_URL"
			}
		}
		return resp.StatusCode, apiErr
	}
	if out == nil || len(respBody) == 0 {
		return resp.StatusCode, nil
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return resp.StatusCode, fmt.Errorf("client: decode %s: %w", path, err)
	}
	return resp.StatusCode, nil
}

// noAddress is the error of a client whose profile has no address. A
// sign-in writes one.
func (c *Client) noAddress() error {
	signIn := c.signIn
	if signIn == "" {
		signIn = envelope.NextCmd("haij auth login")
	}
	return errors.New("client: base_url not configured (run `" + signIn + "`)")
}

func (c *Client) applyHeaders(req *http.Request, idempotencyKey string) {
	req.Header.Set("User-Agent", c.cfg.UserAgent)
	req.Header.Set("Accept", "application/json")
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
}

// parseAPIError decodes a non-2xx body. Server error envelopes from
// spec 27 Phase 1 wrap the error under `error:` — we honour both that
// shape and a plain {code,message} envelope so unauthenticated 401s
// (which short-circuit before the version concern runs) still
// round-trip.
func parseAPIError(resp *http.Response, body []byte) *APIError {
	status := resp.StatusCode
	apiErr := &APIError{Status: status, RetryAfter: resp.Header.Get("Retry-After")}

	// Try the canonical {error: {code, message, details}} shape first.
	var wrap struct {
		Error *struct {
			Code    string          `json:"code"`
			Message string          `json:"message"`
			Details json.RawMessage `json:"details,omitempty"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &wrap); err == nil && wrap.Error != nil {
		apiErr.Code = wrap.Error.Code
		apiErr.Message = wrap.Error.Message
		apiErr.Details = wrap.Error.Details
		return apiErr
	}

	// Fall back to a flat {code, message} envelope.
	var flat struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Details json.RawMessage `json:"details,omitempty"`
	}
	if err := json.Unmarshal(body, &flat); err == nil && (flat.Code != "" || flat.Message != "") {
		apiErr.Code = flat.Code
		apiErr.Message = flat.Message
		apiErr.Details = flat.Details
		return apiErr
	}

	// Last resort: synthesize a code from the HTTP status so the
	// envelope still has a non-empty code field.
	apiErr.Code = fmt.Sprintf("http_%d", status)
	apiErr.Message = nonJSONErrorMessage(resp, body)
	return apiErr
}

// nonJSONErrorMessage summarises an error response that is not the
// API's JSON envelope — typically a Rails HTML 404 page for a route
// this server does not have, or a proxy's 502 page. Printing such a
// body verbatim buried the status under a screenful of markup (#4), so
// the message keeps the method, path and status and drops the body,
// unless the body is one short line of plain text (a rate limiter's
// "Retry later"), which is worth showing.
func nonJSONErrorMessage(resp *http.Response, body []byte) string {
	msg := fmt.Sprintf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	if resp.Request != nil {
		msg = fmt.Sprintf("%s %s: %s", resp.Request.Method, resp.Request.URL.Path, msg)
	}
	text := strings.TrimSpace(string(body))
	markup := strings.Contains(resp.Header.Get("Content-Type"), "html") || strings.HasPrefix(text, "<")
	switch {
	case text == "":
		return msg
	case !markup && len(text) <= 200 && !strings.Contains(text, "\n"):
		return msg + ": " + text
	case resp.StatusCode == http.StatusNotFound && resp.Request != nil:
		return fmt.Sprintf("%s (non-JSON response; %s may not have this route)", msg, resp.Request.URL.Host)
	}
	return msg + " (non-JSON response)"
}

// IdempotencyKey derives a deterministic key from the inputs that
// should produce the same server-side resource. Use it for creates only:
// haij answers the same key with its stored answer for 24 hours, so a
// key derived for a state change (publish, archive, rename, a retry)
// replays an outdated answer after the state changed in between and the
// command does nothing (#47). Spec 30 test #22:
// running `haij forms create --title foo --description bar` twice in
// the same shell must auto-generate the SAME `Idempotency-Key`
// header so the server returns the same form id.
//
// The hash inputs are: profile name, subcommand path, sorted args. args
// are the values the request sends, one flag=value each, not the flags as
// typed (`entries create` does pass its --data as typed): haij refuses a
// key it knows with another request (409), so two different creates must
// not share one (#105).
// Token is intentionally NOT mixed in — two callers with the same
// profile but different tokens (e.g. mid-rotation) still want the
// idempotent guard.
func IdempotencyKey(profile, command string, args []string) string {
	h := sha256.New()
	fmt.Fprintf(h, "profile:%s\n", profile)
	fmt.Fprintf(h, "command:%s\n", command)
	sorted := make([]string, len(args))
	copy(sorted, args)
	sort.Strings(sorted)
	for _, a := range sorted {
		// A line in a value that starts like the next arg gets a second
		// colon, so it cannot pass for one. Any other value is hashed as it
		// is, and keeps its key across an update.
		fmt.Fprintf(h, "arg:%s\n", strings.ReplaceAll(a, "\narg:", "\narg::"))
	}
	sum := h.Sum(nil)
	return "haij-cli-" + hex.EncodeToString(sum[:16])
}
