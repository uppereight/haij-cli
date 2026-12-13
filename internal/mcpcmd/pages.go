package mcpcmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
)

// Handlers for the form-section tools (#80, haij#1370). They mirror
// `haij forms pages`.

func handleListPages(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	formID, _ := args["form_id"].(string)
	if formID == "" {
		return nil, requiredArg("form_id")
	}
	pages, err := c.ListFormPages(ctx, formID)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	if pages == nil {
		pages = []client.FormSection{}
	}
	return successResult(map[string]any{"data": pages}), nil
}

func handleAddPage(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	formID, _ := args["form_id"].(string)
	if formID == "" {
		return nil, requiredArg("form_id")
	}
	in, err := pageInput(args, true)
	if err != nil {
		return nil, err
	}
	key, _ := args["idempotency_key"].(string)
	var info client.ResponseInfo
	page, err := c.CreateFormPage(client.WithResponseInfo(ctx, &info), formID, in, key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(page, &info), nil
}

func handleUpdatePage(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	formID, _ := args["form_id"].(string)
	pageID, _ := args["page_id"].(string)
	if formID == "" {
		return nil, requiredArg("form_id")
	}
	if pageID == "" {
		return nil, requiredArg("page_id")
	}
	in, err := pageInput(args, false)
	if err != nil {
		return nil, err
	}
	page, err := c.UpdateFormPage(ctx, formID, pageID, in)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(page), nil
}

func handleRemovePage(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	formID, _ := args["form_id"].(string)
	pageID, _ := args["page_id"].(string)
	if formID == "" {
		return nil, requiredArg("form_id")
	}
	if pageID == "" {
		return nil, requiredArg("page_id")
	}
	if err := c.DeleteFormPage(ctx, formID, pageID); err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(map[string]any{"id": pageID, "form_id": formID, "removed": true}), nil
}

// pageInput maps tool arguments onto the page body. haij refuses an
// empty page object, so one with nothing to set is refused here.
func pageInput(args map[string]any, create bool) (client.FormPageInput, error) {
	var in client.FormPageInput
	str := func(key string) *string {
		if v, ok := args[key].(string); ok {
			return &v
		}
		return nil
	}
	in.Title = str("title")
	in.NextButtonLabel = str("next_button_label")
	in.BackButtonLabel = str("back_button_label")
	if v, ok := args["locale"].(string); ok {
		if strings.TrimSpace(v) == "" {
			return in, &codedError{code: "validation_failed", status: 422, message: "locale must be one of the form's languages (haij_get_form lists them in locales)"}
		}
		in.Locale = v
	}
	if v, ok := args["show_heading"].(bool); ok {
		in.ShowHeading = &v
	}
	if v, ok := args["position"].(float64); ok {
		if v != float64(int(v)) || (!create && v < 0) {
			return in, &codedError{code: "validation_failed", status: 422, message: fmt.Sprintf("position must be a whole number from 0, got %v", v)}
		}
		n := int(v)
		in.Position = &n
	}
	if in.Title == nil && in.Position == nil && in.ShowHeading == nil && in.NextButtonLabel == nil && in.BackButtonLabel == nil {
		return in, &codedError{code: "validation_failed", status: 422,
			message: "give at least one of title, position, show_heading, next_button_label or back_button_label"}
	}
	return in, nil
}
