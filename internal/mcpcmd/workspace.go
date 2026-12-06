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
