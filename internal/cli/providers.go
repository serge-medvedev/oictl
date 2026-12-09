package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (a *App) runProviders(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Send guarded OpenAI-compatible and Ollama-compatible requests through Open WebUI.

Usage:
  oictl providers openai <config|verify|models|request>
  oictl providers ollama <config|verify|tags|version|ps|models|request>

Raw request paths are relative passthrough paths routed through Open WebUI; external provider URLs and Authorization header overrides are rejected.
`)
		return 0
	}
	if args[0] != "openai" && args[0] != "ollama" {
		fmt.Fprintln(a.err, "usage: oictl providers <openai|ollama> <command>")
		return 1
	}
	family := args[0]
	pos := args[1:]
	if len(pos) == 0 {
		fmt.Fprintf(a.err, "usage: oictl providers %s <config|verify|models|request>\n", family)
		return 1
	}
	format := outputFormat(opts, "json")
	prefix := "/" + family
	simple := func(method, path string, body io.Reader, envelopeKey string) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, envelopeKey)
	}
	switch pos[0] {
	case "config":
		if len(pos) != 2 || (pos[1] != "get" && pos[1] != "update") {
			fmt.Fprintf(a.err, "usage: oictl providers %s config <get|update>\n", family)
			return 1
		}
		if pos[1] == "get" {
			return simple(http.MethodGet, prefix+"/config", nil, "")
		}
		body, err := requiredBody(flags, "a provider config payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, prefix+"/config/update", body, "")
	case "verify":
		if err := requireArgs(pos[1:], 0, "oictl providers "+family+" verify"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, prefix+"/verify", body, "")
	case "models":
		if err := requireArgs(pos[1:], 0, "oictl providers "+family+" models"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		path := prefix + "/models"
		if family == "ollama" {
			path = prefix + "/v1/models"
		}
		return simple(http.MethodGet, path, nil, "data")
	case "tags", "version", "ps":
		if family != "ollama" {
			fmt.Fprintf(a.err, "%s is only available for ollama\n", pos[0])
			return 1
		}
		if err := requireArgs(pos[1:], 0, "oictl providers ollama "+pos[0]); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		envelopeKey := ""
		if pos[0] == "tags" || pos[0] == "ps" {
			envelopeKey = "models"
		}
		return simple(http.MethodGet, prefix+"/api/"+pos[0], nil, envelopeKey)
	case "request":
		return a.runProviderRequest(ctx, opts, flags, family, pos[1:])
	}
	fmt.Fprintf(a.err, "unknown providers %s command %q\n", family, pos[0])
	return 1
}

func (a *App) runProviderRequest(ctx context.Context, opts globalOptions, flags commandFlags, family string, args []string) int {
	for _, header := range flags.headers {
		if strings.EqualFold(header.name, "Authorization") {
			fmt.Fprintln(a.err, "Authorization header overrides are not allowed for provider passthrough commands")
			return 1
		}
	}
	if len(args) != 1 {
		fmt.Fprintf(a.err, "usage: oictl providers %s request [--method METHOD] <path>\n", family)
		return 1
	}
	rawPath := args[0]
	parsed, err := url.Parse(rawPath)
	if err != nil {
		fmt.Fprintln(a.err, "invalid provider passthrough path")
		return 1
	}
	if parsed.IsAbs() || parsed.Host != "" || strings.HasPrefix(rawPath, "//") {
		fmt.Fprintln(a.err, "provider passthrough paths must be relative and are routed through Open WebUI")
		return 1
	}
	if !strings.HasPrefix(rawPath, "/") {
		rawPath = "/" + rawPath
	}
	path := "/" + family + rawPath
	body, err := requestBody(flags)
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	method := http.MethodGet
	if suppliedMethod, supplied := flags.values["method"]; supplied {
		method = suppliedMethod
	}
	if !isHTTPMethod(method) {
		fmt.Fprintf(a.err, "unsupported HTTP method %q\n", method)
		return 1
	}
	spec := requestSpec{method: method, path: path, body: body, headers: flags.headers, authRequired: true}
	if flags.bools["stream"] {
		return a.executeStream(ctx, opts, spec)
	}
	return a.execute(ctx, opts, spec)
}
