package mcpcmd

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
	"github.com/uppereight/haij-cli/internal/templatecheck"
)

// Handlers for the contact tag tools (haij#2605) and the draft-template
// editing tools (haij#2582). They mirror `haij contacts tag` and `haij
// templates update|blocks|locales`. None derives an Idempotency-Key:
// they change state, and a replayed answer would report a change that
// did not happen (#47). haij_add_template_block sends a key only when the
// caller gives idempotency_key, since two identical blocks are a fair
// request.

// stringArg is a required string argument.
func stringArg(args map[string]any, name string) (string, error) {
	v, _ := args[name].(string)
	if strings.TrimSpace(v) == "" {
		return "", requiredArg(name)
	}
	return v, nil
}

// objectArg is an optional object argument; its nulls are kept (they
// remove a key). An empty object is none.
func objectArg(args map[string]any, name string) (map[string]any, error) {
	raw, ok := args[name]
	if !ok || raw == nil {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, &codedError{code: "validation_failed", status: 422, message: name + " must be an object"}
	}
	if len(m) == 0 {
		return nil, nil
	}
	return m, nil
}

// positionArg is an optional position: a whole number of 0 or more.
func positionArg(args map[string]any) (*int, error) {
	raw, ok := args["position"]
	if !ok || raw == nil {
		return nil, nil
	}
	f, ok := raw.(float64)
	if !ok || f < 0 || f != math.Trunc(f) {
		return nil, &codedError{code: "validation_failed", status: 422,
			message: fmt.Sprintf("position must be a whole number of 0 or more, got %v", raw)}
	}
	n := int(f)
	return &n, nil
}

func handleTagContact(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := stringArg(args, "contact_id")
	if err != nil {
		return nil, err
	}
	name, err := stringArg(args, "name")
	if err != nil {
		return nil, err
	}
	ct, created, err := c.AddContactTag(ctx, id, name)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(map[string]any{"tagged": created, "contact": ct}), nil
}

func handleUntagContact(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := stringArg(args, "contact_id")
	if err != nil {
		return nil, err
	}
	name, err := stringArg(args, "name")
	if err != nil {
		return nil, err
	}
	if err := c.RemoveContactTag(ctx, id, name); err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(map[string]any{"contact_id": id, "tag": name}), nil
}

func handleUpdateTemplate(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, err := stringArg(args, "template_id")
	if err != nil {
		return nil, err
	}
	in := client.EmailTemplateUpdateInput{}
	in.Locale, _ = args["locale"].(string)
	if v, ok := args["name"].(string); ok {
		in.Name = &v
	}
	if v, ok := args["subject"].(string); ok {
		in.Subject = &v
	}
	if v, ok := args["use_company_layout"].(bool); ok {
		in.UseCompanyLayout = &v
	}
	// form_id null or "" unlinks the form.
	if raw, ok := args["form_id"]; ok {
		v, _ := raw.(string)
		in.FormID = &v
	}
	if in.Design, err = objectArg(args, "design"); err != nil {
		return nil, err
	}
	if in.Empty() {
		return nil, &codedError{code: "validation_failed", status: 422,
			message: "nothing to update: give name, subject, design, use_company_layout or form_id"}
	}
	t, err := c.UpdateEmailTemplate(ctx, id, in)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(templatecheck.ViewOf(t)), nil
}

// blockArgs reads what adding and updating a block share.
func blockArgs(args map[string]any) (client.EmailTemplateBlockInput, error) {
	in := client.EmailTemplateBlockInput{}
	in.Locale, _ = args["locale"].(string)
	var err error
	if in.Position, err = positionArg(args); err != nil {
		return in, err
	}
	if in.Content, err = objectArg(args, "content"); err != nil {
		return in, err
	}
	if in.Style, err = objectArg(args, "style"); err != nil {
		return in, err
	}
	if v, ok := args["body_html"].(string); ok {
		in.BodyHTML = &v
	}
	// parent_block_id: an id puts the block inside a Columns or Dynamic
	// content block, null moves it out to its zone (haij#2773).
	if raw, ok := args["parent_block_id"]; ok {
		switch p := raw.(type) {
		case nil:
			in.TopLevel = true
		case string:
			if strings.TrimSpace(p) == "" {
				return in, &codedError{code: "validation_failed", status: 422, message: "parent_block_id must be the id of a Columns or Dynamic content block, or null for the zone's top level"}
			}
			in.ParentBlockID = &p
		default:
			return in, &codedError{code: "validation_failed", status: 422, message: "parent_block_id must be a string or null"}
		}
	}
	if raw, ok := args["column_index"]; ok && raw != nil {
		f, ok := raw.(float64)
		if !ok || f < 0 || f != math.Trunc(f) {
			return in, &codedError{code: "validation_failed", status: 422, message: fmt.Sprintf("column_index must be a whole number of 0 or more, got %v", raw)}
		}
		n := int(f)
		in.ColumnIndex = &n
	}
	return in, nil
}

// addBlockArgs reads a new block's zone and type. A block put inside
// another takes that block's zone, so zone may be left out then; null
// for parent_block_id is the zone's top level, the default.
func addBlockArgs(args map[string]any, in *client.EmailTemplateBlockInput) error {
	in.TopLevel = false
	in.Zone, _ = args["zone"].(string)
	if in.Zone == "" && in.ParentBlockID == nil {
		return requiredArg("zone")
	}
	var err error
	in.BlockType, err = stringArg(args, "block_type")
	return err
}

// updateBlockArgs refuses an update with nothing to change.
func updateBlockArgs(in client.EmailTemplateBlockInput) error {
	if !in.Moves() && in.Content == nil && in.Style == nil && in.BodyHTML == nil {
		return &codedError{code: "validation_failed", status: 422,
			message: "nothing to update: give content, body_html, style, position, parent_block_id or column_index"}
	}
	return nil
}

func handleAddTemplateBlock(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	tplID, err := stringArg(args, "template_id")
	if err != nil {
		return nil, err
	}
	in, err := blockArgs(args)
	if err != nil {
		return nil, err
	}
	if err := addBlockArgs(args, &in); err != nil {
		return nil, err
	}
	key, _ := args["idempotency_key"].(string)
	var info client.ResponseInfo
	b, err := c.CreateEmailTemplateBlock(client.WithResponseInfo(ctx, &info), tplID, in, key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(b, &info), nil
}

func handleUpdateTemplateBlock(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	tplID, err := stringArg(args, "template_id")
	if err != nil {
		return nil, err
	}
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
	b, err := c.UpdateEmailTemplateBlock(ctx, tplID, blockID, in)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(b), nil
}

func handleRemoveTemplateBlock(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	tplID, err := stringArg(args, "template_id")
	if err != nil {
		return nil, err
	}
	blockID, err := stringArg(args, "block_id")
	if err != nil {
		return nil, err
	}
	if err := c.DeleteEmailTemplateBlock(ctx, tplID, blockID); err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(map[string]any{"template_id": tplID, "block_id": blockID}), nil
}

func handleAddTemplateLocale(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	tplID, err := stringArg(args, "template_id")
	if err != nil {
		return nil, err
	}
	locale, err := stringArg(args, "locale")
	if err != nil {
		return nil, err
	}
	t, added, err := c.AddEmailTemplateLocale(ctx, tplID, locale)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(map[string]any{"added": added, "template": templatecheck.ViewOf(t)}), nil
}
