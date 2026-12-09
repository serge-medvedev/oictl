package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

func (a *App) runSCIM(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage SCIM 2.0 provisioning resources through Open WebUI.

Usage:
  oictl scim service-provider-config
  oictl scim resource-types
  oictl scim schemas
  oictl scim users <list|get|create|replace|patch|delete>
  oictl scim groups <list|get|create|replace|patch|delete>

Authentication uses --scim-token, OPEN_WEBUI_SCIM_TOKEN, or a profile scim_token. Normal Open WebUI API tokens are not used.
`)
		return 0
	}
	pos := args
	profile, err := a.loadProfile(opts.profile)
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	token := firstNonEmpty(flags.values["scim-token"], a.getenv("OPEN_WEBUI_SCIM_TOKEN"), profile.SCIMToken)
	if token == "" {
		fmt.Fprintln(a.err, "SCIM token is required; set --scim-token, OPEN_WEBUI_SCIM_TOKEN, or profile scim_token")
		return 1
	}
	format := outputFormat(opts, "json")
	base := "/api/v1/scim/v2"
	spec := requestSpec{method: http.MethodGet, authRequired: false, bearerToken: token}
	switch pos[0] {
	case "service-provider-config":
		if err := requireArgs(pos[1:], 0, "oictl scim service-provider-config"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.path = base + "/ServiceProviderConfig"
	case "resource-types":
		if err := requireArgs(pos[1:], 0, "oictl scim resource-types"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.path = base + "/ResourceTypes"
	case "schemas":
		if err := requireArgs(pos[1:], 0, "oictl scim schemas"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.path = base + "/Schemas"
	case "users", "groups":
		return a.runSCIMResource(ctx, opts, flags, pos[0], pos[1:], token, format)
	default:
		fmt.Fprintf(a.err, "unknown scim command %q\n", pos[0])
		return 1
	}
	return a.executeStructured(ctx, opts, spec, format, "")
}

func (a *App) runSCIMResource(ctx context.Context, opts globalOptions, flags commandFlags, resource string, args []string, token string, format string) int {
	if len(args) == 0 {
		fmt.Fprintf(a.err, "usage: oictl scim %s <list|get|create|replace|patch|delete>\n", resource)
		return 1
	}
	name := "Users"
	if resource == "groups" {
		name = "Groups"
	}
	base := "/api/v1/scim/v2/" + name
	spec := requestSpec{authRequired: false, bearerToken: token}
	envelopeKey := ""
	switch args[0] {
	case "list":
		if err := requireArgs(args[1:], 0, "oictl scim "+resource+" list"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodGet
		spec.path = appendQuery(base, map[string]string{"startIndex": flags.values["start-index"], "count": flags.values["count"], "filter": flags.values["filter"]})
		envelopeKey = "Resources"
	case "get":
		if err := requireArgs(args[1:], 1, "oictl scim "+resource+" get <id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodGet
		spec.path = base + "/" + url.PathEscape(args[1])
	case "create", "replace", "patch":
		body, err := requiredBody(flags, "a SCIM payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.body = body
		if args[0] == "create" {
			if err := requireArgs(args[1:], 0, "oictl scim "+resource+" create (--data JSON | --file path | --file -)"); err != nil {
				fmt.Fprintln(a.err, err)
				return 1
			}
			spec.method = http.MethodPost
			spec.path = base
		} else {
			if err := requireArgs(args[1:], 1, "oictl scim "+resource+" "+args[0]+" <id>"); err != nil {
				fmt.Fprintln(a.err, err)
				return 1
			}
			spec.method = http.MethodPut
			if args[0] == "patch" {
				spec.method = http.MethodPatch
			}
			spec.path = base + "/" + url.PathEscape(args[1])
		}
	case "delete":
		if err := requireArgs(args[1:], 1, "oictl scim "+resource+" delete <id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodDelete
		spec.path = base + "/" + url.PathEscape(args[1])
	default:
		fmt.Fprintf(a.err, "unknown scim %s command %q\n", resource, args[0])
		return 1
	}
	return a.executeStructured(ctx, opts, spec, format, envelopeKey)
}
