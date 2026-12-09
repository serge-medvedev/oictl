package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func (a *App) runGroups(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage native Open WebUI groups.

Usage:
  oictl groups <list|create|get|info|export|update|delete|preview|users>
  oictl groups users <list|add|remove> <group-id>

Commands:
  list          List native groups; supports --share true|false
  create        Create a native group from --data, --file, or --file - JSON
  get           Get one native group by ID
  info          Get native group info
  export        Export a native group to stdout or --out
  update        Update a native group from --data, --file, or --file - JSON
  delete        Delete a native group; requires --yes
  preview       Preview access controlled by a native group
  users list    List users in a native group
  users add     Add users to a native group from --data, --file, or --file - JSON
  users remove  Remove users from a native group from --data, --file, or --file - JSON

Native groups use normal Open WebUI API authentication. SCIM provisioning groups remain under oictl scim groups.
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	format := outputFormat(opts, "table")
	simple := func(method, path string, body io.Reader) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, "")
	}
	groupPath := func(id string, suffix string) string {
		return "/api/v1/groups/id/" + url.PathEscape(id) + suffix
	}
	switch action {
	case "list":
		return simple(http.MethodGet, appendQuery("/api/v1/groups/", map[string]string{"share": flags.values["share"]}), nil)
	case "create":
		body, err := requiredBody(flags, "a group payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/groups/create", body)
	case "get", "info", "preview":
		if err := requireArgs(pos, 1, "oictl groups "+action+" <group-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		suffix := ""
		if action != "get" {
			suffix = "/" + action
		}
		return simple(http.MethodGet, groupPath(pos[0], suffix), nil)
	case "export":
		if err := requireArgs(pos, 1, "oictl groups export <group-id> [--out path]"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: groupPath(pos[0], "/export"), authRequired: true})
	case "update":
		if err := requireArgs(pos, 1, "oictl groups update <group-id> --file group.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a group payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, groupPath(pos[0], "/update"), body)
	case "delete":
		if err := requireArgs(pos, 1, "oictl groups delete <group-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.executeStructured(ctx, opts, requestSpec{method: http.MethodDelete, path: groupPath(pos[0], "/delete"), authRequired: true}, outputFormat(opts, "json"), "")
	case "users":
		return a.runGroupUsers(ctx, opts, flags, pos, format)
	}
	fmt.Fprintf(a.err, "unknown groups command %q\n", action)
	return 1
}

func (a *App) runGroupUsers(ctx context.Context, opts globalOptions, flags commandFlags, args []string, format string) int {
	if len(args) != 2 {
		fmt.Fprintln(a.err, "usage: oictl groups users <list|add|remove> <group-id>")
		return 1
	}
	action := args[0]
	groupID := args[1]
	path := "/api/v1/groups/id/" + url.PathEscape(groupID) + "/users"
	if action == "add" || action == "remove" {
		path += "/" + action
	}
	spec := requestSpec{method: http.MethodPost, path: path, authRequired: true}
	switch action {
	case "list":
	case "add", "remove":
		body, err := requiredBody(flags, "a group member payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.body = body
	default:
		fmt.Fprintf(a.err, "unknown groups users command %q\n", action)
		return 1
	}
	return a.executeStructured(ctx, opts, spec, format, "")
}
