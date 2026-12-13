package mcpcmd

import (
	"context"
	"errors"
	"strings"

	"github.com/uppereight/haij-cli/internal/client"
)

// The workspace reads (#49): what haij env pull, haij brand get and haij
// layout get show, as MCP tools. Each answers the same data as the CLI's
// --json.

func handleGetEnv(ctx context.Context, c *client.Client) (any, error) {
	env, err := c.EnvPull(ctx)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(env), nil
}

func handleGetBrand(ctx context.Context, c *client.Client) (any, error) {
	b, err := c.GetBrand(ctx)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(b), nil
}

func handleGetEmailLayout(ctx context.Context, c *client.Client) (any, error) {
	l, err := c.GetEmailLayout(ctx)
	if err != nil {
		// No layout yet: say what makes one, as haij layout get does.
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			e := *apiErr
			e.Message = strings.TrimSpace(apiErr.Message) +
				" haij makes it when the email builder first opens the company layout; until then every template is sent as it is."
			return nil, wrapAPIError(&e)
		}
		return nil, wrapAPIError(err)
	}
	return successResult(l), nil
}

// The site setup writes (#24, haij#2762), as haij env domains, consent
// and tags do them.

func handleAddAllowedDomain(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	domain, _ := args["domain"].(string)
	if strings.TrimSpace(domain) == "" {
		return nil, requiredArg("domain")
	}
	key, _ := args["idempotency_key"].(string)
	var info client.ResponseInfo
	res, err := c.AddAllowedDomain(client.WithResponseInfo(ctx, &info), domain, key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(res, &info), nil
}

func handleRemoveAllowedDomain(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	domain, _ := args["domain"].(string)
	if strings.TrimSpace(domain) == "" {
		return nil, requiredArg("domain")
	}
	if err := c.RemoveAllowedDomain(ctx, domain); err != nil {
		return nil, wrapAPIError(err)
	}
	return successResult(map[string]any{"domain": domain, "removed": true}), nil
}

func handleEnableConsent(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	key, _ := args["idempotency_key"].(string)
	var info client.ResponseInfo
	res, err := c.EnableConsent(client.WithResponseInfo(ctx, &info), key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(res, &info), nil
}

func handleAddGA4Tag(ctx context.Context, c *client.Client, args map[string]any) (any, error) {
	id, _ := args["measurement_id"].(string)
	if strings.TrimSpace(id) == "" {
		return nil, requiredArg("measurement_id")
	}
	key, _ := args["idempotency_key"].(string)
	var info client.ResponseInfo
	res, err := c.AddGA4Tag(client.WithResponseInfo(ctx, &info), id, key)
	if err != nil {
		return nil, wrapAPIError(err)
	}
	return writeResult(res, &info), nil
}
