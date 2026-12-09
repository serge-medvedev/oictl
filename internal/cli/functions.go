package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (a *App) runFunctions(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage Open WebUI functions and filters.

Usage:
  oictl functions <list|get|create|update|delete|export|load-url|sync|toggle|toggle-global|valves>

Commands:
  list          List functions; use --type filter to show filters only
  get           Get one function by ID as JSON, preserving source and metadata
  create        Create a function from --data, --file, or --file - JSON
  update        Update a function from --data, --file, or --file - JSON
  delete        Delete a function; requires --yes
  export        Export functions to stdout or --out; --include-valves requests valve values
  load-url      Ask Open WebUI to fetch Python source from a URL
  sync          Reconcile functions from JSON; requires --yes and can remove omitted remote functions
  toggle        Toggle a function active state
  toggle-global Toggle a function global state
  valves        Get, inspect, and update global or user-scoped valves

Filters are managed as function records whose server-returned type is "filter"; no separate filters command is used.
Function source is arbitrary Python loaded by Open WebUI.
Sync requires a JSON object containing an explicit functions array; an empty array with --yes intentionally removes the remote inventory.

Examples:
  oictl functions list --type filter
  oictl functions create --file function.json
  oictl functions sync --file functions.json --yes
  oictl functions valves get my_function
`)
		return 0
	}
	action := args[0]
	if action == "valves" {
		return a.runValves(ctx, opts, flags, "functions", "function-id", args[1:])
	}
	pos := args[1:]
	jsonFormat := outputFormat(opts, "json")
	simple := func(method, path string, body io.Reader) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, jsonFormat, "")
	}
	functionPath := func(id string, suffix string) string {
		return "/api/v1/functions/id/" + url.PathEscape(id) + suffix
	}
	switch action {
	case "list":
		return a.listFunctions(ctx, opts, flags, outputFormat(opts, "table"))
	case "get":
		if err := requireArgs(pos, 1, "oictl functions get <function-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, functionPath(pos[0], ""), nil)
	case "create":
		body, err := requiredBody(flags, "a function payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/functions/create", body)
	case "update":
		if err := requireArgs(pos, 1, "oictl functions update <function-id> --file function.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a function payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, functionPath(pos[0], "/update"), body)
	case "delete":
		if err := requireArgs(pos, 1, "oictl functions delete <function-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodDelete, functionPath(pos[0], "/delete"), nil)
	case "export":
		path := "/api/v1/functions/export"
		if flags.bools["include-valves"] {
			path = appendQuery(path, map[string]string{"include_valves": "true"})
		}
		return simple(http.MethodGet, path, nil)
	case "load-url":
		if err := requireArgs(pos, 1, "oictl functions load-url <url>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/functions/load/url", jsonBody(map[string]string{"url": pos[0]}))
	case "sync":
		if !flags.bools["yes"] {
			fmt.Fprintln(a.err, "destructive function sync can remove remote functions omitted from the input; use --yes")
			return 1
		}
		rawBody, err := requiredBody(flags, "a function sync payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := inventoryBody(rawBody, "functions", true)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/functions/sync", body)
	case "toggle", "toggle-global":
		if err := requireArgs(pos, 1, "oictl functions "+action+" <function-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		suffix := "/toggle"
		if action == "toggle-global" {
			suffix = "/toggle/global"
		}
		return simple(http.MethodPost, functionPath(pos[0], suffix), nil)
	}
	fmt.Fprintf(a.err, "unknown functions command %q\n", action)
	return 1
}

func (a *App) listFunctions(ctx context.Context, opts globalOptions, flags commandFlags, format string) int {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/functions/list", authRequired: true})
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	functionType := flags.values["type"]
	tableMode := strings.TrimSpace(opts.outPath) == "" && format == "table"
	if functionType == "" && !tableMode {
		return a.writeOutput(opts.outPath, body)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		fmt.Fprintln(a.err, "decode function list: expected JSON array")
		return 1
	}
	var rows []map[string]any
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		fmt.Fprintf(a.err, "decode function list: %v\n", err)
		return 1
	}
	for _, row := range rows {
		if row == nil {
			fmt.Fprintln(a.err, "decode function list: entries must be JSON objects")
			return 1
		}
	}
	if functionType != "" {
		filtered := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if stringValue(row["type"]) == functionType {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	if tableMode {
		return a.writeOutput("", renderFunctionTable(rows))
	}
	encoded, err := json.Marshal(rows)
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	return a.writeOutput(opts.outPath, encoded)
}

func renderFunctionTable(rows []map[string]any) []byte {
	if len(rows) == 0 {
		return []byte("No results\n")
	}
	columns := []string{"id", "name", "type", "active", "global", "updated_at", "created_at"}
	normalized := make([]map[string]any, len(rows))
	for i, row := range rows {
		normalized[i] = map[string]any{
			"id":         row["id"],
			"name":       row["name"],
			"type":       row["type"],
			"active":     row["is_active"],
			"global":     row["is_global"],
			"updated_at": row["updated_at"],
			"created_at": row["created_at"],
		}
	}
	return formatTable(columns, normalized)
}
