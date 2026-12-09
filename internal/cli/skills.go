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

func (a *App) runSkills(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage Open WebUI skills.

Usage:
  oictl skills <list|get|create|update|access-update|toggle|delete|export>

Commands:
  list          List skills with --query, --view-option, and --page filters
  get           Get one skill by ID
  create        Create a skill from --data, --file, or --file - JSON
  update        Update a skill from --data, --file, or --file - JSON
  access-update Replace access grants from --data or --file JSON
  toggle        Toggle a skill active state
  delete        Delete a skill; requires --yes
  export        Export all skills as JSON, one skill as JSON, or one skill as --format manifest --out path

Export with --format manifest writes Markdown frontmatter for id, name, description, is_active, and simple tags. Use JSON for complete fields such as access_grants.
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	format := outputFormat(opts, "table")
	simple := func(method, path string, body io.Reader, envelopeKey string) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, envelopeKey)
	}
	skillPath := func(id string, suffix string) string {
		return "/api/v1/skills/id/" + url.PathEscape(id) + suffix
	}
	switch action {
	case "list":
		return simple(http.MethodGet, appendQuery("/api/v1/skills/list", map[string]string{"query": flags.values["query"], "view_option": flags.values["view-option"], "page": flags.values["page"]}), nil, "items")
	case "get":
		if err := requireArgs(pos, 1, "oictl skills get <skill-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, skillPath(pos[0], ""), nil, "")
	case "create":
		body, err := requiredBody(flags, "a skill payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/skills/create", body, "")
	case "update":
		if err := requireArgs(pos, 1, "oictl skills update <skill-id> --file skill.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a skill payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, skillPath(pos[0], "/update"), body, "")
	case "access-update":
		if err := requireArgs(pos, 1, "oictl skills access-update <skill-id> --file access.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "an access-grants payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, skillPath(pos[0], "/access/update"), body, "")
	case "toggle":
		if err := requireArgs(pos, 1, "oictl skills toggle <skill-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, skillPath(pos[0], "/toggle"), nil, "")
	case "delete":
		if err := requireArgs(pos, 1, "oictl skills delete <skill-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.executeStructured(ctx, opts, requestSpec{method: http.MethodDelete, path: skillPath(pos[0], "/delete"), authRequired: true}, outputFormat(opts, "json"), "")
	case "export":
		format = outputFormat(opts, "json")
		if exportFormat, supplied := flags.values["format"]; supplied {
			switch exportFormat {
			case "json":
			case "manifest":
				return a.exportSkillManifest(ctx, opts, pos)
			default:
				fmt.Fprintf(a.err, "unsupported skills export format %q\n", exportFormat)
				return 1
			}
		}
		if len(pos) == 0 {
			return simple(http.MethodGet, "/api/v1/skills/export", nil, "")
		}
		if err := requireArgs(pos, 1, "oictl skills export [skill-id]"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, appendQuery("/api/v1/skills/export", map[string]string{"ids": pos[0]}), nil, "")
	}
	fmt.Fprintf(a.err, "unknown skills command %q\n", action)
	return 1
}

func (a *App) exportSkillManifest(ctx context.Context, opts globalOptions, args []string) int {
	if err := requireArgs(args, 1, "oictl skills export <skill-id> --format manifest --out skill.md"); err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	outPath := strings.TrimSpace(opts.outPath)
	if outPath == "" {
		fmt.Fprintln(a.err, "--out is required for manifest export")
		return 1
	}
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/skills/id/" + url.PathEscape(args[0]), authRequired: true})
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	manifest, err := skillManifestFromJSON(body)
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	return a.writeOutput(opts.outPath, manifest)
}

func skillManifestFromJSON(body []byte) ([]byte, error) {
	var skill map[string]any
	if err := json.Unmarshal(body, &skill); err != nil {
		return nil, fmt.Errorf("decode skill response: %w", err)
	}
	var out bytes.Buffer
	out.WriteString("---\n")
	for _, key := range []string{"id", "name", "description"} {
		if value, ok := skill[key].(string); ok && value != "" {
			fmt.Fprintf(&out, "%s: %s\n", key, manifestQuoted(value))
		}
	}
	if value, ok := skill["is_active"].(bool); ok {
		fmt.Fprintf(&out, "is_active: %t\n", value)
	}
	if meta, ok := skill["meta"].(map[string]any); ok {
		if values, ok := meta["tags"].([]any); ok && len(values) > 0 {
			out.WriteString("tags:\n")
			for _, value := range values {
				if tag, ok := value.(string); ok {
					fmt.Fprintf(&out, "  - %s\n", manifestQuoted(tag))
				}
			}
		}
	}
	out.WriteString("---\n")
	if content, ok := skill["content"].(string); ok {
		out.WriteString(content)
	}
	return out.Bytes(), nil
}

func manifestQuoted(value string) string {
	body, _ := json.Marshal(value)
	return string(body)
}
