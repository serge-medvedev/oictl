package cli

import (
	"context"
	"errors"
	"strings"
)

func (a *App) runAPI(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if err := requireArgs(args, 1, "oictl api <endpoint> [--method METHOD]"); err != nil {
		return a.failRequest(err)
	}
	body, err := requestBody(flags)
	if err != nil {
		return a.failRequest(err)
	}
	method, supplied := flags.values["method"]
	if !supplied {
		method = "GET"
	} else if method == "" {
		return a.failRequest(errors.New("--method requires a nonempty HTTP method"))
	}
	apiKeyHeader := strings.TrimSpace(flags.values["api-key-header"])
	if value, present := flags.values["api-key-header"]; present && strings.TrimSpace(value) == "" {
		return a.failRequest(errors.New("custom API key header name cannot be empty"))
	}
	return a.execute(ctx, opts, requestSpec{
		method:       method,
		path:         args[0],
		body:         body,
		headers:      flags.headers,
		authRequired: true,
		apiKeyHeader: apiKeyHeader,
	})
}
