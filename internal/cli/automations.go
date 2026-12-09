package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func (a *App) runAutomations(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage Open WebUI scheduled automation workflows.

Usage:
  oictl automations <list|create|get|update|toggle|run|delete>
  oictl automations runs list <automation-id>

Payload commands accept --data, --file, or --file - and rely on server-side schedule validation.
Delete requires --yes.
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	format := outputFormat(opts, "table")
	simple := func(method, path string, body io.Reader, envelopeKey string) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, envelopeKey)
	}
	switch action {
	case "list":
		if err := requireArgs(pos, 0, "oictl automations list"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, appendQuery("/api/v1/automations/list", map[string]string{"page": flags.values["page"], "status": flags.values["status"]}), nil, "items")
	case "create":
		if err := requireArgs(pos, 0, "oictl automations create --file automation.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "an automation payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/automations/create", body, "")
	case "get", "toggle", "run":
		if err := requireArgs(pos, 1, "oictl automations "+action+" <automation-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		method, suffix := http.MethodGet, ""
		if action == "toggle" || action == "run" {
			method, suffix = http.MethodPost, "/"+action
		}
		return simple(method, "/api/v1/automations/"+url.PathEscape(pos[0])+suffix, nil, "")
	case "update":
		if err := requireArgs(pos, 1, "oictl automations update <automation-id> --file automation.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "an automation payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/automations/"+url.PathEscape(pos[0])+"/update", body, "")
	case "delete":
		if err := requireArgs(pos, 1, "oictl automations delete <automation-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.executeStructured(ctx, opts, requestSpec{method: http.MethodDelete, path: "/api/v1/automations/" + url.PathEscape(pos[0]) + "/delete", authRequired: true}, outputFormat(opts, "json"), "")
	case "runs":
		if len(pos) != 2 || pos[0] != "list" {
			fmt.Fprintln(a.err, "usage: oictl automations runs list <automation-id>")
			return 1
		}
		return simple(http.MethodGet, appendQuery("/api/v1/automations/"+url.PathEscape(pos[1])+"/runs", map[string]string{"limit": flags.values["limit"], "skip": flags.values["skip"]}), nil, "")
	}
	fmt.Fprintf(a.err, "unknown automations command %q\n", action)
	return 1
}
