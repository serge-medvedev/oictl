package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (a *App) runTools(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage Open WebUI tools.

Usage:
  oictl tools <list|get|create|update|delete|export|load-url|access-update|valves>

Commands:
  list          List tools
  get           Get one tool by ID
  create        Create a tool from --data or --file JSON
  update        Update a tool from --data or --file JSON
  delete        Delete a tool by ID
  export        Export raw server records, or JSON Tool manifests with --manifest
  load-url      Ask Open WebUI to fetch tool source from a URL payload
  access-update Replace access grants from --data or --file JSON
  valves        Get, inspect, and update global or user-scoped valves

Examples:
  oictl tools list
  oictl tools create --file tool.json
  oictl tools update weather_tool --data '{"name":"Weather","content":"..."}'
  oictl tools valves spec weather_tool
  oictl tools export --out tools.json
  oictl tools export weather_tool --manifest --out weather-tool.json
  oictl tools export --manifest --directory manifests/tools
`)
		return 0
	}
	action := args[0]
	if action == "valves" {
		return a.runValves(ctx, opts, flags, "tools", "tool-id", args[1:])
	}
	pos := args[1:]
	format := outputFormat(opts, "table")
	simple := func(method, path string, body io.Reader) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, "")
	}
	toolPath := func(id string, suffix string) string {
		return "/api/v1/tools/id/" + url.PathEscape(id) + suffix
	}
	switch action {
	case "list":
		return simple(http.MethodGet, "/api/v1/tools/list", nil)
	case "get":
		id, err := requireToolID(pos, "oictl tools get <tool-id>")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, toolPath(id, ""), nil)
	case "create":
		body, err := requiredBody(flags, "a JSON payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/tools/create", body)
	case "update":
		id, err := requireToolID(pos, "oictl tools update <tool-id> --file tool.json")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a JSON payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, toolPath(id, "/update"), body)
	case "delete":
		id, err := requireToolID(pos, "oictl tools delete <tool-id>")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.executeStructured(ctx, opts, requestSpec{method: http.MethodDelete, path: toolPath(id, "/delete"), authRequired: true}, outputFormat(opts, "json"), "")
	case "access-update":
		id, err := requireToolID(pos, "oictl tools access-update <tool-id> --file access.json")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a JSON payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, toolPath(id, "/access/update"), body)
	case "load-url":
		body, err := requiredBody(flags, "a JSON payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/tools/load/url", body)
	case "export":
		if flags.bools["manifest"] {
			return a.exportToolManifests(ctx, opts, flags, pos)
		}
		if len(pos) != 0 {
			fmt.Fprintln(a.err, "usage: oictl tools export [--out path] or oictl tools export [tool-id] --manifest")
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/tools/export", authRequired: true})
	}
	fmt.Fprintf(a.err, "unknown tools command %q\n", action)
	return 1
}

func requireToolID(args []string, usage string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("tool id is required")
	}
	if len(args) != 1 {
		return "", fmt.Errorf("usage: %s", usage)
	}
	return args[0], nil
}

type exportedToolManifest struct {
	APIVersion   string           `json:"apiVersion"`
	Kind         string           `json:"kind"`
	Metadata     manifestMetadata `json:"metadata"`
	Spec         map[string]any   `json:"spec"`
	AccessGrants *[]accessGrant   `json:"access_grants,omitempty"`
}

func (a *App) exportToolManifests(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) > 1 {
		fmt.Fprintln(a.err, "usage: oictl tools export [tool-id] --manifest [--out path]")
		return 1
	}
	if len(args) == 1 {
		body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/tools/id/" + url.PathEscape(args[0]), authRequired: true})
		if err != nil {
			return a.failRequest(err, opts.token)
		}
		var tool map[string]any
		if err := json.Unmarshal(body, &tool); err != nil {
			fmt.Fprintf(a.err, "decode tool response: %v\n", err)
			return 1
		}
		manifest, _, err := toolManifestFromObject(tool)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.writeOutput(opts.outPath, manifest)
	}

	dir := strings.TrimSpace(flags.values["directory"])
	if dir == "" {
		fmt.Fprintln(a.err, "--directory is required for multi-tool manifest export")
		return 1
	}
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/tools/export", authRequired: true})
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	tools, err := decodeToolExport(body)
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	sort.SliceStable(tools, func(i, j int) bool {
		return stringValue(tools[i]["id"]) < stringValue(tools[j]["id"])
	})
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(a.err, "create manifest directory: %v\n", err)
		return 1
	}
	seen := map[string]string{}
	for _, tool := range tools {
		manifest, id, err := toolManifestFromObject(tool)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		name := toolManifestFileName(id)
		if previous, ok := seen[name]; ok {
			fmt.Fprintf(a.err, "tool ids %q and %q map to the same manifest file %q\n", previous, id, name)
			return 1
		}
		seen[name] = id
		if err := writeSecureFile(filepath.Join(dir, name), manifest); err != nil {
			fmt.Fprintf(a.err, "write manifest: %v\n", err)
			return 1
		}
	}
	return 0
}

func toolManifestFromObject(tool map[string]any) ([]byte, string, error) {
	id := strings.TrimSpace(stringValue(tool["id"]))
	if id == "" {
		return nil, "", errors.New("tool export is missing id")
	}
	spec := map[string]any{"id": id}
	for _, field := range []string{"name", "content", "meta"} {
		if value, ok := tool[field]; ok {
			spec[field] = value
		}
	}
	manifest := exportedToolManifest{
		APIVersion: manifestAPIVersion,
		Kind:       "Tool",
		Metadata:   manifestMetadata{Name: id},
		Spec:       spec,
	}
	if value, ok := tool["access_grants"]; ok {
		grants, err := decodeAccessGrants(value)
		if err != nil {
			return nil, "", fmt.Errorf("decode tool access_grants: %w", err)
		}
		grants = normalizeAccessGrants(grants)
		manifest.AccessGrants = &grants
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, "", err
	}
	body = append(body, '\n')
	return body, id, nil
}

func decodeToolExport(body []byte) ([]map[string]any, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		var probe any
		if err := json.Unmarshal(trimmed, &probe); err != nil {
			return nil, fmt.Errorf("decode tools export: %w", err)
		}
		return nil, errors.New("tools export response must be a JSON array")
	}
	var tools []map[string]any
	if err := json.Unmarshal(trimmed, &tools); err != nil {
		return nil, fmt.Errorf("decode tools export: %w", err)
	}
	for _, tool := range tools {
		if tool == nil {
			return nil, errors.New("tools export entries must be JSON objects")
		}
	}
	return tools, nil
}

func toolManifestFileName(id string) string {
	var name strings.Builder
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			name.WriteRune(r)
		} else {
			name.WriteByte('_')
		}
	}
	base := name.String()
	if base == "" || base == "." || base == ".." {
		base = "tool"
	}
	return base + ".json"
}
