package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// Case is one case as /api/v1/cases answers it (haij PR #2821). A key
// without the contacts scope reads ContactID as nil.
type Case struct {
	ID              string        `json:"id"`
	Number          int           `json:"number"`
	Subject         string        `json:"subject"`
	Status          string        `json:"status"`
	Priority        string        `json:"priority"`
	WaitingOn       string        `json:"waiting_on"`
	WaitingSince    string        `json:"waiting_since"`
	Source          CaseSource    `json:"source"`
	ContactID       *string       `json:"contact_id"`
	RequesterEmail  *string       `json:"requester_email"`
	RequesterName   *string       `json:"requester_name"`
	Locale          *string       `json:"locale"`
	Assignee        *CaseAssignee `json:"assignee"`
	FirstResponseAt *string       `json:"first_response_at"`
	ResolvedAt      *string       `json:"resolved_at"`
	CreatedAt       string        `json:"created_at"`
	UpdatedAt       string        `json:"updated_at"`
}

// CaseSource is where a case came from: Kind (api, manual, chat, …)
// and, when there is one, the record and a path back to it.
type CaseSource struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
	Path *string `json:"path"`
}

// CaseAssignee is the member who holds a case.
type CaseAssignee struct {
	MembershipID string `json:"membership_id"`
	Email        string `json:"email"`
}

// CasePage is one page of cases, oldest first.
type CasePage struct {
	Data       []Case `json:"data"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
}

// CaseFilter narrows a case list; the filters combine with AND. ContactID
// needs the contacts scope (403 without it).
type CaseFilter struct {
	Status               string
	WaitingOn            string
	AssignedMembershipID string
	ContactID            string
	Source               string
}

// ListCasesOptions is a case list's filter and paging.
type ListCasesOptions struct {
	CaseFilter
	Limit  int
	Cursor string
}

// ListCases returns one page of cases.
func (c *Client) ListCases(ctx context.Context, opts ListCasesOptions) (*CasePage, error) {
	q := url.Values{}
	for k, v := range map[string]string{
		"status": opts.Status, "waiting_on": opts.WaitingOn, "assigned_membership_id": opts.AssignedMembershipID,
		"contact_id": opts.ContactID, "source": opts.Source, "cursor": opts.Cursor,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	var out CasePage
	if err := c.do(ctx, "GET", "/api/v1/cases", q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetCase reads one case.
func (c *Client) GetCase(ctx context.Context, id string) (*Case, error) {
	return c.caseCall(ctx, "GET", "/api/v1/cases/"+url.PathEscape(id), nil, "")
}

// CaseCreateInput opens a case; Subject is required. ContactID needs the
// contacts scope; RequesterEmail links the company's contact with that
// address and creates none.
type CaseCreateInput struct {
	Subject        string `json:"subject"`
	Body           string `json:"body,omitempty"`
	Priority       string `json:"priority,omitempty"`
	ContactID      string `json:"contact_id,omitempty"`
	RequesterEmail string `json:"requester_email,omitempty"`
	RequesterName  string `json:"requester_name,omitempty"`
	Locale         string `json:"locale,omitempty"`
}

// CreateCase opens a case (201). The key is a create's (#47).
func (c *Client) CreateCase(ctx context.Context, in CaseCreateInput, idempotencyKey string) (*Case, error) {
	expectFresh(ctx, http.StatusCreated)
	return c.caseCall(ctx, "POST", "/api/v1/cases", map[string]any{"case": in}, idempotencyKey)
}

// CaseUpdateInput changes a case; a nil field is left alone. Status is
// new, in_progress or not_now: a case is closed with CloseCase.
type CaseUpdateInput struct {
	Subject  *string `json:"subject,omitempty"`
	Priority *string `json:"priority,omitempty"`
	Status   *string `json:"status,omitempty"`
}

// UpdateCase patches a case. No Idempotency-Key: a state change.
func (c *Client) UpdateCase(ctx context.Context, id string, in CaseUpdateInput) (*Case, error) {
	return c.caseCall(ctx, "PATCH", "/api/v1/cases/"+url.PathEscape(id), map[string]any{"case": in}, "")
}

// AssignCase hands a case to the member with that sign-in email or
// membership id (give one).
func (c *Client) AssignCase(ctx context.Context, id, email, membershipID string) (*Case, error) {
	a := map[string]string{}
	if email != "" {
		a["email"] = email
	}
	if membershipID != "" {
		a["membership_id"] = membershipID
	}
	return c.caseCall(ctx, "POST", "/api/v1/cases/"+url.PathEscape(id)+"/assignment", map[string]any{"assignment": a}, "")
}

// UnassignCase leaves a case to nobody.
func (c *Client) UnassignCase(ctx context.Context, id string) (*Case, error) {
	return c.caseCall(ctx, "DELETE", "/api/v1/cases/"+url.PathEscape(id)+"/assignment", nil, "")
}

// CloseCase closes a case (status done); repeating it changes nothing.
func (c *Client) CloseCase(ctx context.Context, id string) (*Case, error) {
	return c.caseCall(ctx, "POST", "/api/v1/cases/"+url.PathEscape(id)+"/closure", nil, "")
}

// ReopenCase reopens a closed case into new.
func (c *Client) ReopenCase(ctx context.Context, id string) (*Case, error) {
	return c.caseCall(ctx, "DELETE", "/api/v1/cases/"+url.PathEscape(id)+"/closure", nil, "")
}

func (c *Client) caseCall(ctx context.Context, method, path string, body any, key string) (*Case, error) {
	var wrap struct {
		Data Case `json:"data"`
	}
	if err := c.do(ctx, method, path, nil, body, key, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}

// CaseComment is one line of a case's thread.
type CaseComment struct {
	ID           string  `json:"id"`
	CaseID       string  `json:"case_id"`
	Author       string  `json:"author"`
	Internal     bool    `json:"internal"`
	Body         string  `json:"body"`
	MembershipID *string `json:"membership_id"`
	CreatedAt    string  `json:"created_at"`
}

// CaseCommentPage is one page of a case's thread, oldest first.
type CaseCommentPage struct {
	Data       []CaseComment `json:"data"`
	HasMore    bool          `json:"has_more"`
	NextCursor string        `json:"next_cursor"`
}

// ListCaseComments returns one page of a case's thread.
func (c *Client) ListCaseComments(ctx context.Context, caseID string, limit int, cursor string) (*CaseCommentPage, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out CaseCommentPage
	if err := c.do(ctx, "GET", "/api/v1/cases/"+url.PathEscape(caseID)+"/comments", q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CaseCommentInput is a new line: Author team (default) or customer;
// Internal makes a note only the team sees, and only the team writes one.
type CaseCommentInput struct {
	Body     string `json:"body"`
	Author   string `json:"author,omitempty"`
	Internal bool   `json:"internal,omitempty"`
}

// CommentOnCase adds a line to a case's thread (201). A public team reply
// is recorded on the case, not sent. No Idempotency-Key.
func (c *Client) CommentOnCase(ctx context.Context, caseID string, in CaseCommentInput) (*CaseComment, error) {
	var wrap struct {
		Data CaseComment `json:"data"`
	}
	if err := c.do(ctx, "POST", "/api/v1/cases/"+url.PathEscape(caseID)+"/comments", nil, map[string]any{"comment": in}, "", &wrap); err != nil {
		return nil, err
	}
	return &wrap.Data, nil
}
