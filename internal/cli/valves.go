package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func (a *App) runValves(ctx context.Context, opts globalOptions, flags commandFlags, resource string, idName string, args []string) int {
	if len(args) == 0 {
		a.printValvesHelp(resource, idName)
		return 0
	}
	pos := args
	scope := ""
	action := pos[0]
	if action == "user" {
		scope = "/user"
		if len(pos) < 2 {
			fmt.Fprintf(a.err, "usage: oictl %s valves user <get|spec|update> <%s>\n", resource, idName)
			return 1
		}
		action = pos[1]
		pos = pos[2:]
	} else {
		pos = pos[1:]
	}
	if action != "get" && action != "spec" && action != "update" {
		fmt.Fprintf(a.err, "unknown %s valves command %q\n", resource, action)
		return 1
	}
	usage := "oictl " + resource + " valves"
	if scope == "/user" {
		usage += " user"
	}
	usage += " " + action + " <" + idName + ">"
	if action == "update" {
		usage += " (--data JSON | --file path | --file -)"
	}
	if err := requireArgs(pos, 1, usage); err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	var body io.Reader
	method := http.MethodGet
	suffix := "/valves" + scope
	if action == "spec" {
		suffix += "/spec"
	} else if action == "update" {
		method = http.MethodPost
		suffix += "/update"
		var err error
		body, err = requiredBody(flags, "a valve payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
	}
	path := "/api/v1/" + resource + "/id/" + url.PathEscape(pos[0]) + suffix
	format := outputFormat(opts, "json")
	return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, "")
}

func (a *App) printValvesHelp(resource string, idName string) {
	fmt.Fprintf(a.out, `Manage Open WebUI %s valves.

Usage:
  oictl %s valves get <%s>
  oictl %s valves spec <%s>
  oictl %s valves update <%s> (--data JSON | --file path | --file -)
  oictl %s valves user get <%s>
  oictl %s valves user spec <%s>
  oictl %s valves user update <%s> (--data JSON | --file path | --file -)

Commands:
  get          Get global valve values
  spec         Get the global valve JSON schema
  update       Update global valve values from JSON
  user get     Get user-scoped valve values
  user spec    Get the user-scoped valve JSON schema
  user update  Update user-scoped valve values from JSON
`, resource, resource, idName, resource, idName, resource, idName, resource, idName, resource, idName, resource, idName)
}
