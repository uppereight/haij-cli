package mcpcmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
)

// Handlers for the case tools (#100) over /api/v1/cases (haij PR
// #2821). They mirror `haij cases`: only haij_create_case sends an
// Idempotency-Key (#47), and the calls the API would refuse are refused
// here first, before any request.

// The enums haij_list_cases filters on. haij ignores a value it does not
// know and answers every case, so one outside them is refused here.
var (
	caseStatuses  = []string{"new", "in_progress", "done", "not_now"}
	caseWaitingOn = []string{"team", "customer"}
)

func handleListCases(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	opts := client.ListCasesOptions{}
	var err error
	if opts.Status, err = optionalEnum(args, "status", caseStatuses); err != nil {
		return nil, err
	}
	if opts.WaitingOn, err = optionalEnum(args, "waiting_on", caseWaitingOn); err != nil {
		return nil, err
	}
	opts.AssignedMembershipID, _ = args["assigned_membership_id"].(string)
	opts.ContactID, _ = args["contact_id"].(string)
	opts.Source, _ = args["source"].(string)
	opts.Cursor, _ = args["cursor"].(string)
	if v, ok := args["limit"].(float64); ok {
		opts.Limit = int(v)
	}
	page, err := c.ListCases(ctx, opts)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(page), nil
}

func handleGetCase(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := caseID(args)
	if err != nil {
		return nil, err
	}
	k, err := c.GetCase(ctx, id)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(k), nil
}

// handleCreateCase derives its Idempotency-Key from the arguments unless
// idempotency_key is given: a retried call returns the first case.
func handleCreateCase(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	in := client.CaseCreateInput{}
	in.Subject, _ = args["subject"].(string)
	in.Body, _ = args["body"].(string)
	in.Priority, _ = args["priority"].(string)
	in.ContactID, _ = args["contact_id"].(string)
	in.RequesterEmail, _ = args["requester_email"].(string)
	in.RequesterName, _ = args["requester_name"].(string)
	in.Locale, _ = args["locale"].(string)
	if in.Subject == "" {
		return nil, requiredArg("subject")
	}
	if err := checkPriority(in.Priority); err != nil {
		return nil, err
	}
	key, _ := args["idempotency_key"].(string)
	if key == "" {
		var keyArgs []string
		for _, kv := range [][2]string{
			{"subject", in.Subject}, {"body", in.Body}, {"priority", in.Priority}, {"contact-id", in.ContactID},
			{"requester-email", in.RequesterEmail}, {"requester-name", in.RequesterName}, {"locale", in.Locale},
		} {
			if kv[1] != "" {
				keyArgs = append(keyArgs, "--"+kv[0]+"="+kv[1])
			}
		}
		key = client.IdempotencyKey("mcp", "cases.create", keyArgs)
	}
	var info client.ResponseInfo
	k, err := c.CreateCase(client.WithResponseInfo(ctx, &info), in, key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(k, &info), nil
}

func handleUpdateCase(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := caseID(args)
	if err != nil {
		return nil, err
	}
	in := client.CaseUpdateInput{}
	if v, ok := args["subject"].(string); ok {
		in.Subject = &v
	}
	if v, ok := args["priority"].(string); ok {
		if err := checkPriority(v); err != nil {
			return nil, err
		}
		in.Priority = &v
	}
	if v, ok := args["status"].(string); ok {
		if v == "done" {
			return nil, &codedError{code: "validation_failed", status: 422,
				message: "status done is not set by an update: close the case with haij_close_case"}
		}
		in.Status = &v
	}
	if in.Subject == nil && in.Priority == nil && in.Status == nil {
		return nil, &codedError{code: "validation_failed", status: 422, message: "one of subject, priority or status required"}
	}
	k, err := c.UpdateCase(ctx, id, in)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(k), nil
}

// handleAssignCase takes exactly one of email, membership_id and
// nobody: true (which unassigns).
func handleAssignCase(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := caseID(args)
	if err != nil {
		return nil, err
	}
	email, _ := args["email"].(string)
	membershipID, _ := args["membership_id"].(string)
	nobody, _ := args["nobody"].(bool)
	given := 0
	for _, set := range []bool{email != "", membershipID != "", nobody} {
		if set {
			given++
		}
	}
	if given != 1 {
		return nil, &codedError{code: "validation_failed", status: 422, message: "exactly one of email, membership_id or nobody: true required"}
	}
	var k *client.Case
	if nobody {
		k, err = c.UnassignCase(ctx, id)
	} else {
		k, err = c.AssignCase(ctx, id, email, membershipID)
	}
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(k), nil
}

func handleCloseCase(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := caseID(args)
	if err != nil {
		return nil, err
	}
	k, err := c.CloseCase(ctx, id)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(k), nil
}

func handleReopenCase(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := caseID(args)
	if err != nil {
		return nil, err
	}
	k, err := c.ReopenCase(ctx, id)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(k), nil
}

func handleListCaseComments(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := caseID(args)
	if err != nil {
		return nil, err
	}
	cursor, _ := args["cursor"].(string)
	limit := 0
	if v, ok := args["limit"].(float64); ok {
		limit = int(v)
	}
	page, err := c.ListCaseComments(ctx, id, limit, cursor)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(page), nil
}

// handleCommentOnCase adds a line to a case's thread. Only the team
// writes an internal note; a public team reply is recorded, not sent.
func handleCommentOnCase(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := caseID(args)
	if err != nil {
		return nil, err
	}
	// Each argument is read with its type checked: the server checks none
	// against the schema, and an internal of "true" or 1 read as false
	// would record a public team reply that haij never edits or deletes.
	in := client.CaseCommentInput{}
	if in.Body, err = optionalString(args, "body"); err != nil {
		return nil, err
	}
	if in.Author, err = optionalString(args, "author"); err != nil {
		return nil, err
	}
	if in.Internal, err = optionalBool(args, "internal"); err != nil {
		return nil, err
	}
	if in.Body == "" {
		return nil, requiredArg("body")
	}
	if in.Author != "" && in.Author != "team" && in.Author != "customer" {
		return nil, &codedError{code: "validation_failed", status: 422, message: "author is team or customer"}
	}
	if in.Internal && in.Author == "customer" {
		return nil, &codedError{code: "validation_failed", status: 422, message: "only the team writes an internal note: drop internal or author customer"}
	}
	cm, err := c.CommentOnCase(ctx, id, in)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(cm), nil
}

func caseID(args map[string]any) (string, error) {
	id, _ := args["case_id"].(string)
	if id == "" {
		return "", requiredArg("case_id")
	}
	return id, nil
}

func checkPriority(p string) error {
	switch p {
	case "", "p1", "p2", "p3":
		return nil
	}
	return &codedError{code: "validation_failed", status: 422, message: "priority is p1, p2 or p3"}
}

// optionalString reads an argument that, when given, is a string; null
// is none. Any other JSON type is refused, never read as "".
func optionalString(args map[string]any, name string) (string, error) {
	raw, ok := args[name]
	if !ok || raw == nil {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", &codedError{code: "validation_failed", status: 422,
			message: fmt.Sprintf("%s must be a string, got %v", name, raw)}
	}
	return s, nil
}

// optionalBool reads an argument that, when given, is a JSON boolean;
// null is false. "true", 1 and the like are refused, never read as false.
func optionalBool(args map[string]any, name string) (bool, error) {
	raw, ok := args[name]
	if !ok || raw == nil {
		return false, nil
	}
	b, ok := raw.(bool)
	if !ok {
		return false, &codedError{code: "validation_failed", status: 422,
			message: fmt.Sprintf("%s must be true or false, got %v", name, raw)}
	}
	return b, nil
}

// optionalEnum reads an optional string argument that must be one of
// allowed; "" is none.
func optionalEnum(args map[string]any, name string, allowed []string) (string, error) {
	v, err := optionalString(args, name)
	if err != nil || v == "" {
		return v, err
	}
	for _, a := range allowed {
		if v == a {
			return v, nil
		}
	}
	return "", &codedError{code: "validation_failed", status: 422,
		message: fmt.Sprintf("%s %q is not one of %s", name, v, strings.Join(allowed, ", "))}
}
