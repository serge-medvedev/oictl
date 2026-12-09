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
)

func (a *App) runUsers(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage Open WebUI users and user settings.

Usage:
  oictl users list [--query text] [--page n] [--order-by field] [--direction asc|desc]
  oictl users search --query text [--page n] [--order-by field] [--direction asc|desc]
  oictl users get <user-id>
  oictl users create (--data JSON | --file path | --file -)
  oictl users update <user-id> (--data JSON | --file path | --file -)
  oictl users delete <user-id> --yes
  oictl users settings get
  oictl users settings update (--data JSON | --file path | --file -) [--allow-sensitive-ui-keys]

Commands:
  list             List users with query, pagination, and ordering filters
  search           Search users with query, pagination, and ordering filters
  get              Get one user by ID
  create           Create a user from pass-through JSON
  update           Update a user from pass-through JSON
  delete           Delete a user; requires --yes
  settings get     Fetch the authenticated user's settings
  settings update  Update the authenticated user's settings from JSON

Sensitive UI keys such as toolServers require --allow-sensitive-ui-keys.
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	raw := func(method, path string, body io.Reader) int {
		return a.execute(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true})
	}
	structured := func(method, path string, body io.Reader, envelopeKey string) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, outputFormat(opts, "json"), envelopeKey)
	}
	switch action {
	case "list", "search":
		if len(pos) != 0 {
			fmt.Fprintf(a.err, "usage: oictl users %s [--query text] [--page n] [--order-by field] [--direction asc|desc]\n", action)
			return 1
		}
		path := "/api/v1/users/"
		if action == "search" {
			path = "/api/v1/users/search"
		}
		return structured(http.MethodGet, appendQuery(path, map[string]string{"query": flags.values["query"], "page": flags.values["page"], "order_by": flags.values["order-by"], "direction": flags.values["direction"]}), nil, "users")
	case "get":
		if err := requireArgs(pos, 1, "oictl users get <user-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return structured(http.MethodGet, "/api/v1/users/"+url.PathEscape(pos[0]), nil, "")
	case "create":
		if err := requireArgs(pos, 0, "oictl users create (--data JSON | --file path | --file -)"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a user payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return structured(http.MethodPost, "/api/v1/auths/add", body, "")
	case "update":
		if err := requireArgs(pos, 1, "oictl users update <user-id> (--data JSON | --file path | --file -)"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a user payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return structured(http.MethodPost, "/api/v1/users/"+url.PathEscape(pos[0])+"/update", body, "")
	case "delete":
		if err := requireArgs(pos, 1, "oictl users delete <user-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return structured(http.MethodDelete, "/api/v1/users/"+url.PathEscape(pos[0]), nil, "")
	case "settings":
		if len(pos) != 1 {
			fmt.Fprintln(a.err, "usage: oictl users settings <get|update>")
			return 1
		}
		switch pos[0] {
		case "get":
			return raw(http.MethodGet, "/api/v1/users/user/settings", nil)
		case "update":
			payload, err := userSettingsMutationBody(flags, "a settings payload is required")
			if err != nil {
				fmt.Fprintln(a.err, err)
				return 1
			}
			return raw(http.MethodPost, "/api/v1/users/user/settings/update", bytes.NewReader(payload))
		default:
			fmt.Fprintf(a.err, "unknown users settings command %q\n", pos[0])
			return 1
		}
	}
	fmt.Fprintf(a.err, "unknown users command %q\n", action)
	return 1
}

func userSettingsMutationBody(flags commandFlags, requiredMessage string) ([]byte, error) {
	body, err := requiredBody(flags, requiredMessage)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New(requiredMessage)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, errors.New("settings payload must be a JSON object")
	}
	raw, ok := object["ui"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return data, nil
	}
	if err := json.Unmarshal(raw, &object); err != nil {
		return data, nil
	}
	if _, ok := object["toolServers"]; ok && !flags.bools["allow-sensitive-ui-keys"] {
		return nil, errors.New("sensitive UI setting key toolServers requires --allow-sensitive-ui-keys")
	}
	return data, nil
}
