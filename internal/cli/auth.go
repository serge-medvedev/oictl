package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

func (a *App) runAuth(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Usage: oictl auth <me|login|logout|profile|timezone|password|api-key|admin-config|ldap-server-config|ldap-config|oauth-config>
`)
		return 0
	}
	action := args[0]
	positionals := args[1:]
	simple := func(method, path string, auth bool, body io.Reader) int {
		return a.execute(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: auth})
	}
	switch action {
	case "me":
		return simple(http.MethodGet, "/api/v1/auths/", true, nil)
	case "login":
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		resp, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/auths/signin", body: body})
		if err != nil {
			return a.failRequest(err, opts.token)
		}
		if flags.bools["save"] || opts.profile != "" {
			var session struct {
				Token string `json:"token"`
			}
			if err := json.Unmarshal(resp, &session); err != nil || session.Token == "" {
				fmt.Fprintln(a.err, "authentication succeeded but session response has no valid token to save")
				return 1
			}
			profile, err := a.loadProfile(opts.profile)
			if err == nil {
				profile.BaseURL = firstNonEmpty(opts.baseURL, a.getenv("OPEN_WEBUI_URL"), profile.BaseURL)
				profile.Token = session.Token
				err = a.saveProfile(opts.profile, profile)
			}
			if err != nil {
				fmt.Fprintf(a.err, "authentication succeeded but saving profile failed: %v\n", err)
				return 1
			}
		}
		return a.writeOutput(opts.outPath, resp)
	case "logout":
		response, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/auths/signout", authRequired: true})
		if err != nil {
			return a.failRequest(err, opts.token)
		}
		profile, err := a.loadProfile(opts.profile)
		if err == nil {
			profile.Token = ""
			err = a.saveProfile(opts.profile, profile)
		}
		if err != nil {
			fmt.Fprintf(a.err, "remote logout succeeded but local token removal failed: %v\n", err)
			return 1
		}
		return a.writeOutput(opts.outPath, response)
	case "profile":
		if len(positionals) == 1 && positionals[0] == "update" {
			body, err := requestBody(flags)
			if err != nil {
				fmt.Fprintln(a.err, err)
				return 1
			}
			return simple(http.MethodPost, "/api/v1/auths/update/profile", true, body)
		}
	case "timezone":
		if len(positionals) == 2 && positionals[0] == "set" {
			return simple(http.MethodPost, "/api/v1/auths/update/timezone", true, jsonBody(map[string]string{"timezone": positionals[1]}))
		}
	case "password":
		if len(positionals) == 1 && positionals[0] == "update" {
			body, err := requestBody(flags)
			if err != nil {
				fmt.Fprintln(a.err, err)
				return 1
			}
			return simple(http.MethodPost, "/api/v1/auths/update/password", true, body)
		}
	case "api-key":
		if err := requireArgs(positionals, 1, "oictl auth api-key <get|create|delete>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		switch positionals[0] {
		case "get":
			return simple(http.MethodGet, "/api/v1/auths/api_key", true, nil)
		case "create":
			return simple(http.MethodPost, "/api/v1/auths/api_key", true, nil)
		case "delete":
			return simple(http.MethodDelete, "/api/v1/auths/api_key", true, nil)
		}
	case "admin-config", "ldap-server-config", "ldap-config", "oauth-config":
		paths := map[string]string{
			"admin-config":       "/api/v1/auths/admin/config",
			"ldap-server-config": "/api/v1/auths/admin/config/ldap/server",
			"ldap-config":        "/api/v1/auths/admin/config/ldap",
			"oauth-config":       "/api/v1/auths/admin/config/oauth",
		}
		return a.getSet(ctx, opts, paths[action], positionals, flags)
	}
	fmt.Fprintln(a.err, "invalid auth command")
	return 1
}

func (a *App) getSet(ctx context.Context, opts globalOptions, path string, args []string, flags commandFlags) int {
	if err := requireArgs(args, 1, "<get|set>"); err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	if args[0] == "get" {
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: path, authRequired: true})
	}
	if args[0] == "set" {
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: path, body: body, authRequired: true})
	}
	fmt.Fprintln(a.err, "expected get or set")
	return 1
}
