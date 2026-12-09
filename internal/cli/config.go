package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

func (a *App) runConfig(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Usage: oictl config <import|export|namespace|connections|tool-servers|terminal-servers|code-execution|models|suggestions|banners|oauth-client>

Terminal server access grants:
  oictl config terminal-servers access-grants get <connection-id>
  oictl config terminal-servers access-grants diff <connection-id> --file grants.json
  oictl config terminal-servers access-grants set <connection-id> --file grants.json
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	switch action {
	case "import":
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/configs/import", body: body, authRequired: true})
	case "export":
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/configs/export", authRequired: true})
	case "namespace":
		if err := requireArgs(pos, 1, "oictl config namespace <namespace>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/configs/namespace/" + url.PathEscape(pos[0]), authRequired: true})
	case "connections":
		return a.getSet(ctx, opts, "/api/v1/configs/connections", pos, flags)
	case "tool-servers":
		return a.configSubcommand(ctx, opts, "/api/v1/configs/tool_servers", pos, flags, map[string]string{"verify": "/api/v1/configs/tool_servers/verify"})
	case "terminal-servers":
		if len(pos) > 0 && pos[0] == "access-grants" {
			return a.runTerminalServerAccessGrants(ctx, opts, pos[1:], flags)
		}
		return a.configSubcommand(ctx, opts, terminalServersConfigPath, pos, flags, map[string]string{"verify": "/api/v1/configs/terminal_servers/verify", "policy": "/api/v1/configs/terminal_servers/policy", "lifecycle": "/api/v1/configs/terminal_servers/lifecycle", "refresh": "/api/v1/configs/terminal_servers/refresh"})
	case "code-execution":
		return a.getSet(ctx, opts, "/api/v1/configs/code_execution", pos, flags)
	case "models":
		if len(pos) == 1 && pos[0] == "defaults" {
			return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/configs/models/defaults", authRequired: true})
		}
		return a.getSet(ctx, opts, "/api/v1/configs/models", pos, flags)
	case "suggestions":
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/configs/suggestions", body: body, authRequired: true})
	case "banners":
		return a.getSet(ctx, opts, "/api/v1/configs/banners", pos, flags)
	case "oauth-client":
		if len(pos) == 1 && pos[0] == "register" {
			body, err := requestBody(flags)
			if err != nil {
				fmt.Fprintln(a.err, err)
				return 1
			}
			return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: appendQuery("/api/v1/configs/oauth/clients/register", map[string]string{"type": flags.values["type"]}), body: body, authRequired: true})
		}
	}
	fmt.Fprintf(a.err, "unknown config command %q\n", action)
	return 1
}

func (a *App) configSubcommand(ctx context.Context, opts globalOptions, basePath string, args []string, flags commandFlags, posts map[string]string) int {
	if err := requireArgs(args, 1, "<get|set|operation>"); err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	if args[0] == "get" {
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: basePath, authRequired: true})
	}
	path := basePath
	if args[0] != "set" {
		var ok bool
		path, ok = posts[args[0]]
		if !ok {
			fmt.Fprintln(a.err, "unknown config operation")
			return 1
		}
	}
	body, err := requestBody(flags)
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: path, body: body, authRequired: true})
}
