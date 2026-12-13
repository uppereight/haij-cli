package mcpcmd

import (
	"context"

	"github.com/uppereight/haij-cli/internal/client"
)

// The company email layout writes (haij#2774), as haij layout create,
// update and blocks do them. The block tools take haij_add_template_block's
// arguments without template_id.

func handleCreateEmailLayout(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	key, _ := args["idempotency_key"].(string)
	var info client.ResponseInfo
	l, made, err := c.CreateEmailLayout(client.WithResponseInfo(ctx, &info), key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(map[string]any{"made": made, "layout": l}, &info), nil
}

func handleUpdateEmailLayout(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	design, err := objectArg(args, "design")
	if err != nil {
		return nil, err
	}
	if design == nil {
		return nil, requiredArg("design")
	}
	l, err := c.UpdateEmailLayout(ctx, design)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(l), nil
}

func handleAddEmailLayoutBlock(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	in, err := blockArgs(args)
	if err != nil {
		return nil, err
	}
	if err := addBlockArgs(args, &in); err != nil {
		return nil, err
	}
	key, _ := args["idempotency_key"].(string)
	var info client.ResponseInfo
	b, err := c.CreateEmailLayoutBlock(client.WithResponseInfo(ctx, &info), in, key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(b, &info), nil
}

func handleUpdateEmailLayoutBlock(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	blockID, err := stringArg(args, "block_id")
	if err != nil {
		return nil, err
	}
	in, err := blockArgs(args)
	if err != nil {
		return nil, err
	}
	if err := updateBlockArgs(in); err != nil {
		return nil, err
	}
	b, err := c.UpdateEmailLayoutBlock(ctx, blockID, in)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(b), nil
}

func handleRemoveEmailLayoutBlock(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	blockID, err := stringArg(args, "block_id")
	if err != nil {
		return nil, err
	}
	if err := c.DeleteEmailLayoutBlock(ctx, blockID); err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(map[string]any{"block_id": blockID, "removed": true}), nil
}
