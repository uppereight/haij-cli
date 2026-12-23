package mcpcmd

import (
	"context"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
)

// Handlers for the workflow tools (#111) over /api/v1/workflows. They
// mirror `haij workflows list|get|create`: only haij_create_workflow
// sends an Idempotency-Key (#47). A string argument of another type is
// refused here, before any request.

func handleListWorkflows(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	cursor, err := optionalString(args, "cursor")
	if err != nil {
		return nil, err
	}
	limit := 0
	if v, ok := args["limit"].(float64); ok {
		limit = int(v)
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
