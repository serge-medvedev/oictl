package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func (a *App) runChats(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage Open WebUI chats and chat workflows.

Usage:
  oictl chats <list|search|get|export|import|share|tags|archive|pin|delete|compact>

Commands:
  list       List chats with pagination and one scope: --user-id, --folder-id, or --archived (scope flags cannot be combined)
  search     Search chats with --query and pagination filters
  get        Get one chat by ID
  export     Export own chats as NDJSON to stdout or --out; --all-users explicitly selects admin database-wide JSON export, --chat-id selects one chat
  import     Import chat records from --data, --file, or --file -
  share      Share a chat
  tags       Get, set, or delete chat tags
  archive    Archive or unarchive a chat
  pin        Pin or unpin a chat
  delete     Delete a chat; requires --yes
  compact    Compact a chat using an optional JSON payload
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	format := outputFormat(opts, "table")
	simple := func(method, path string, body io.Reader) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, "")
	}
	switch action {
	case "list":
		scopes := 0
		for _, key := range []string{"user-id", "archived", "folder-id"} {
			if _, supplied := flags.values[key]; supplied {
				scopes++
			}
		}
		if scopes > 1 {
			fmt.Fprintln(a.err, "chat scope filters --user-id, --archived, and --folder-id cannot be combined")
			return 1
		}
		path := "/api/v1/chats/list"
		if flags.values["user-id"] != "" {
			path = "/api/v1/chats/list/user/" + url.PathEscape(flags.values["user-id"])
		} else if flags.values["archived"] == "true" {
			path = "/api/v1/chats/archived"
		} else if flags.values["folder-id"] != "" {
			path = "/api/v1/chats/folder/" + url.PathEscape(flags.values["folder-id"]) + "/list"
		}
		return simple(http.MethodGet, appendQuery(path, map[string]string{"page": flags.values["page"]}), nil)
	case "search":
		query := firstNonEmpty(flags.values["query"])
		if query == "" {
			fmt.Fprintln(a.err, "a chat search query is required; use --query")
			return 1
		}
		return simple(http.MethodGet, appendQuery("/api/v1/chats/search", map[string]string{"text": query, "page": flags.values["page"]}), nil)
	case "get":
		if err := requireArgs(pos, 1, "oictl chats get <chat-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, "/api/v1/chats/"+url.PathEscape(pos[0]), nil)
	case "export":
		if flags.bools["all-users"] && flags.values["chat-id"] != "" {
			fmt.Fprintln(a.err, "--all-users and --chat-id cannot be combined")
			return 1
		}
		path := "/api/v1/chats/all"
		if flags.bools["all-users"] {
			path = "/api/v1/chats/all/db"
		}
		if flags.values["chat-id"] != "" {
			path = "/api/v1/chats/" + url.PathEscape(flags.values["chat-id"])
		}
		// Own-user exports are NDJSON, including the single-record case.
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: path, authRequired: true})
	case "import":
		body, err := requiredBody(flags, "an import payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/chats/import", body)
	case "tags":
		return a.runChatTags(ctx, opts, flags, pos, format)
	case "share", "archive", "pin":
		if err := requireArgs(pos, 1, "oictl chats "+action+" <chat-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/chats/"+url.PathEscape(pos[0])+"/"+action, nil)
	case "compact":
		if err := requireArgs(pos, 1, "oictl chats compact <chat-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/chats/"+url.PathEscape(pos[0])+"/compact", body)
	case "delete":
		if err := requireArgs(pos, 1, "oictl chats delete <chat-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.executeStructured(ctx, opts, requestSpec{method: http.MethodDelete, path: "/api/v1/chats/" + url.PathEscape(pos[0]), authRequired: true}, outputFormat(opts, "json"), "")
	}
	fmt.Fprintf(a.err, "unknown chats command %q\n", action)
	return 1
}

func (a *App) runChatTags(ctx context.Context, opts globalOptions, flags commandFlags, args []string, format string) int {
	if len(args) != 2 {
		fmt.Fprintln(a.err, "usage: oictl chats tags <get|set|delete> <chat-id>")
		return 1
	}
	action, id := args[0], url.PathEscape(args[1])
	path := "/api/v1/chats/" + id + "/tags"
	spec := requestSpec{path: path, authRequired: true}
	switch action {
	case "get":
		spec.method = http.MethodGet
	case "set", "delete":
		spec.method = http.MethodPost
		if action == "delete" {
			spec.method = http.MethodDelete
		}
		body, err := requiredBody(flags, "a chat tag payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.body = body
	default:
		fmt.Fprintln(a.err, "unknown chats tags command")
		return 1
	}
	return a.executeStructured(ctx, opts, spec, format, "")
}
