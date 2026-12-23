package mcpcmd

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
)

// Handlers for the workflow tools (#111) over /api/v1/workflows. They
// mirror `haij workflows list|get|create`: only haij_create_workflow
// sends an Idempotency-Key (#47). The server checks no argument against
// the tool's schema, so one the schema excludes is refused here, before
// any request.

// workflowCreateArgs are the arguments haij_create_workflow takes.
var workflowCreateArgs = map[string]bool{
	"name": true, "trigger_type": true, "form_id": true, "idempotency_key": true,
}

func handleListWorkflows(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	cursor, err := optionalString(args, "cursor")
	if err != nil {
		return nil, err
	}
	limit, err := optionalLimit(args)
	if err != nil {
		return nil, err
	}
	page, err := c.ListWorkflows(ctx, limit, cursor)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(page), nil
}

func handleGetWorkflow(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := nonBlankString(args, "workflow_id")
	if err != nil {
		return nil, err
	}
	wf, err := c.GetWorkflow(ctx, id)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(wf), nil
}

// handleCreateWorkflow derives its Idempotency-Key from the arguments
// unless idempotency_key is given: a retried call returns the first
// workflow.
func handleCreateWorkflow(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	if err := checkWorkflowCreateArgs(args); err != nil {
		return nil, err
	}
	in := client.WorkflowInput{}
	var err error
	if in.Name, err = nonBlankString(args, "name"); err != nil {
		return nil, err
	}
	if in.TriggerType, err = nonBlankString(args, "trigger_type"); err != nil {
		return nil, err
	}
	if in.FormID, err = optionalString(args, "form_id"); err != nil {
		return nil, err
	}
	key, err := optionalString(args, "idempotency_key")
	if err != nil {
		return nil, err
	}
	if key == "" {
		keyArgs := []string{"--name=" + in.Name, "--trigger-type=" + in.TriggerType}
		if in.FormID != "" {
			keyArgs = append(keyArgs, "--form-id="+in.FormID)
		}
		key = client.IdempotencyKey("mcp", "workflows.create", keyArgs)
	}
	var info client.ResponseInfo
	wf, err := c.CreateWorkflow(client.WithResponseInfo(ctx, &info), in, key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(wf, &info), nil
}

// checkWorkflowCreateArgs refuses an argument haij_create_workflow does
// not take: dropped, it would leave a draft without what was asked for.
// definition gets the answer `haij workflows create --definition` gives.
func checkWorkflowCreateArgs(args map[string]any) error {
	if _, ok := args["definition"]; ok {
		return &codedError{code: "steps_not_supported", status: 422,
			message: "haij's API can't set a workflow's steps yet, so definition would be dropped and the workflow left without steps. " +
				"Call haij_create_workflow without definition and add the steps in haij."}
	}
	var unknown []string
	for name := range args {
		if !workflowCreateArgs[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return &codedError{code: "validation_failed", status: 422,
		message: "haij_create_workflow does not take " + strings.Join(unknown, ", ") + ": it takes name, trigger_type, form_id and idempotency_key"}
}

// optionalLimit reads a page size, a whole number from 1 to 100; missing
// or null is 0, the server's default. Anything else is refused, never
// rounded or dropped.
func optionalLimit(args map[string]any) (int, error) {
	raw, ok := args["limit"]
	if !ok || raw == nil {
		return 0, nil
	}
	v, ok := raw.(float64)
	if !ok || v != math.Trunc(v) || v < 1 || v > 100 {
		return 0, &codedError{code: "validation_failed", status: 422,
			message: fmt.Sprintf("limit must be a whole number from 1 to 100, got %v", raw)}
	}
	return int(v), nil
}

// nonBlankString reads a required string argument: a missing or blank
// one is refused, and so is any other JSON type.
func nonBlankString(args map[string]any, name string) (string, error) {
	v, err := optionalString(args, name)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(v) == "" {
		return "", requiredArg(name)
	}
	return v, nil
}
