package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

func (a *App) runKnowledge(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Usage: oictl knowledge <list|search|search-files|create|get|update|access-update|reset|delete|export|files|dirs|reindex|metadata-reindex|sync>

Examples:
  oictl knowledge export <knowledge-id> --out knowledge.zip
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	switch action {
	case "list":
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: appendQuery("/api/v1/knowledge/", map[string]string{"page": flags.values["page"]}), authRequired: true})
	case "search":
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: appendQuery("/api/v1/knowledge/search", map[string]string{"query": flags.values["query"], "view_option": flags.values["view-option"], "source": flags.values["source"], "page": flags.values["page"]}), authRequired: true})
	case "search-files":
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: appendQuery("/api/v1/knowledge/search/files", map[string]string{"query": flags.values["query"], "include_content": flags.values["include-content"], "page": flags.values["page"]}), authRequired: true})
	case "create":
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/knowledge/create", body: body, authRequired: true})
	case "reindex", "metadata-reindex":
		path := "/api/v1/knowledge/reindex"
		if action == "metadata-reindex" {
			path = "/api/v1/knowledge/metadata/reindex"
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: path, authRequired: true})
	case "get", "export", "delete", "reset":
		if err := requireArgs(pos, 1, "oictl knowledge "+action+" <knowledge-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		id := url.PathEscape(pos[0])
		paths := map[string]string{"get": "/api/v1/knowledge/" + id, "export": "/api/v1/knowledge/" + id + "/export", "delete": "/api/v1/knowledge/" + id + "/delete", "reset": "/api/v1/knowledge/" + id + "/reset"}
		method := http.MethodGet
		if action == "delete" {
			method = http.MethodDelete
		} else if action == "reset" {
			method = http.MethodPost
		}
		return a.execute(ctx, opts, requestSpec{method: method, path: paths[action], authRequired: true})
	case "update", "access-update":
		if err := requireArgs(pos, 1, "oictl knowledge "+action+" <knowledge-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		id := url.PathEscape(pos[0])
		path := "/api/v1/knowledge/" + id + "/update"
		if action == "access-update" {
			path = "/api/v1/knowledge/" + id + "/access/update"
		}
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: path, body: body, authRequired: true})
	case "files":
		return a.runKnowledgeFiles(ctx, opts, pos, flags)
	case "dirs":
		return a.runKnowledgeDirs(ctx, opts, pos, flags)
	case "sync":
		return a.runKnowledgeSync(ctx, opts, pos, flags)
	}
	fmt.Fprintf(a.err, "unknown knowledge command %q\n", action)
	return 1
}

func (a *App) runKnowledgeFiles(ctx context.Context, opts globalOptions, args []string, flags commandFlags) int {
	if len(args) < 2 {
		fmt.Fprintln(a.err, "usage: oictl knowledge files <list|pending|add|update|remove|batch-add|move> <knowledge-id> [file-id]")
		return 1
	}
	action, id := args[0], url.PathEscape(args[1])
	switch action {
	case "list", "pending":
		suffix := "/files"
		if action == "pending" {
			suffix = "/files/pending"
		}
		path := "/api/v1/knowledge/" + id + suffix
		if action == "list" {
			path = appendQuery(path, map[string]string{"page": flags.values["page"], "query": flags.values["query"], "view_option": flags.values["view-option"], "order_by": flags.values["order-by"], "direction": flags.values["direction"], "include_content": flags.values["include-content"], "limit": flags.values["limit"]})
			if directory, present := flags.values["directory-id"]; present {
				parsed, _ := url.Parse(path)
				query := parsed.Query()
				query.Set("directory_id", directory)
				parsed.RawQuery = query.Encode()
				path = parsed.String()
			}
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: path, authRequired: true})
	case "add":
		if len(args) != 3 {
			fmt.Fprintln(a.err, "usage: oictl knowledge files add <knowledge-id> <file-id>")
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/knowledge/" + id + "/file/add", body: jsonBody(map[string]string{"file_id": args[2]}), authRequired: true})
	case "update", "remove", "move":
		paths := map[string]string{"update": "/file/update", "remove": "/file/remove", "move": "/file/move"}
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/knowledge/" + id + paths[action], body: body, authRequired: true})
	case "batch-add":
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/knowledge/" + id + "/files/batch/add", body: body, authRequired: true})
	}
	fmt.Fprintln(a.err, "unknown knowledge files command")
	return 1
}

func (a *App) runKnowledgeDirs(ctx context.Context, opts globalOptions, args []string, flags commandFlags) int {
	if len(args) < 2 {
		fmt.Fprintln(a.err, "usage: oictl knowledge dirs <create|update|delete> <knowledge-id> [dir-id]")
		return 1
	}
	action, id := args[0], url.PathEscape(args[1])
	switch action {
	case "create":
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/knowledge/" + id + "/dirs/create", body: body, authRequired: true})
	case "update":
		if len(args) != 3 {
			fmt.Fprintln(a.err, "directory id is required")
			return 1
		}
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/knowledge/" + id + "/dirs/" + url.PathEscape(args[2]) + "/update", body: body, authRequired: true})
	case "delete":
		if len(args) != 3 {
			fmt.Fprintln(a.err, "directory id is required")
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodDelete, path: "/api/v1/knowledge/" + id + "/dirs/" + url.PathEscape(args[2]) + "/delete", authRequired: true})
	}
	fmt.Fprintln(a.err, "unknown knowledge dirs command")
	return 1
}

func (a *App) runKnowledgeSync(ctx context.Context, opts globalOptions, args []string, flags commandFlags) int {
	if len(args) != 2 {
		fmt.Fprintln(a.err, "usage: oictl knowledge sync <diff|cleanup> <knowledge-id>")
		return 1
	}
	action := args[0]
	if action != "diff" && action != "cleanup" {
		fmt.Fprintf(a.err, "unknown knowledge sync command %q\n", action)
		return 1
	}
	body, err := requestBody(flags)
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/knowledge/" + url.PathEscape(args[1]) + "/sync/" + action, body: body, authRequired: true})
}
