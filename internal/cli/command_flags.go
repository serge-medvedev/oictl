package cli

import (
	"errors"
	"fmt"
	"strings"
)

type globalOptions struct {
	profile string
	baseURL string
	token   string
	output  string
	timeout string
	outPath string
}

type commandFlags struct {
	values  map[string]string
	bools   map[string]bool
	headers []headerValue
}

type parsedInvocation struct {
	global globalOptions
	flags  commandFlags
	args   []string
	help   bool
}

func parseInvocation(args []string) (parsedInvocation, error) {
	pos, help := scanCommandArgs(args)
	inv := parsedInvocation{args: pos, help: help}
	if help {
		return inv, nil
	}
	inv.flags = commandFlags{values: map[string]string{}, bools: map[string]bool{}}
	globals := map[string]*string{
		"profile":  &inv.global.profile,
		"base-url": &inv.global.baseURL,
		"token":    &inv.global.token,
		"output":   &inv.global.output,
		"timeout":  &inv.global.timeout,
		"out":      &inv.global.outPath,
	}
	family := ""
	if len(pos) > 0 {
		family = pos[0]
	}
	path := ""
	if family != "--version" {
		var err error
		path, err = contextualHelpPath(pos)
		if err != nil {
			return inv, err
		}
	}
	known := map[string]bool{}
	for _, names := range commandFlagAllowlist {
		for _, name := range strings.Fields(names) {
			known[name] = true
		}
	}
	allowed := map[string]bool{}
	for _, name := range strings.Fields(allowedCommandFlags(pos)) {
		allowed[name] = true
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--version" && family == "--version" {
			continue
		}
		name, value, hasValue := splitFlag(arg)
		if name == "" {
			continue
		}
		if target, global := globals[name]; global {
			if !hasValue {
				if i+1 >= len(args) {
					return inv, fmt.Errorf("--%s requires a value", name)
				}
				i++
				value = args[i]
			}
			*target = value
			continue
		}
		if !known[name] {
			return inv, fmt.Errorf("unknown option --%s", name)
		}
		if !allowed[name] {
			return inv, fmt.Errorf("--%s is not supported by %s", name, path)
		}
		if isBooleanCommandFlag(name) {
			if !hasValue {
				inv.flags.bools[name] = true
				continue
			}
			if value != "true" && value != "false" {
				return inv, fmt.Errorf("--%s requires true or false", name)
			}
			inv.flags.bools[name] = value == "true"
			continue
		}
		if !hasValue {
			if i+1 >= len(args) {
				return inv, fmt.Errorf("--%s requires a value", name)
			}
			i++
			value = args[i]
		}
		switch name {
		case "share", "content", "process", "process-in-background", "include-content", "archived":
			if value != "true" && value != "false" {
				return inv, fmt.Errorf("--%s requires true or false", name)
			}
		}
		if name == "header" {
			header, err := parseHeader(value)
			if err != nil {
				return inv, err
			}
			inv.flags.headers = append(inv.flags.headers, header)
			continue
		}
		inv.flags.values[name] = value
	}
	if family == "--version" && len(pos) != 1 {
		return inv, errors.New("--version does not accept arguments")
	}
	if inv.global.output != "" && inv.global.output != "json" && inv.global.output != "table" {
		return inv, errors.New("--output must be json or table")
	}
	return inv, nil
}

func splitFlag(arg string) (name string, value string, hasValue bool) {
	if !strings.HasPrefix(arg, "--") || arg == "--" {
		return "", "", false
	}
	name = strings.TrimPrefix(arg, "--")
	if before, after, ok := strings.Cut(name, "="); ok {
		return before, after, true
	}
	return name, "", false
}

func parseHeader(input string) (headerValue, error) {
	name, value, ok := strings.Cut(input, ":")
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return headerValue{}, errors.New("malformed header; expected name:value")
	}
	return headerValue{name: name, value: strings.TrimSpace(value)}, nil
}

func requireArgs(args []string, count int, usage string) error {
	if len(args) != count {
		return fmt.Errorf("usage: %s", usage)
	}
	return nil
}

func requireConfirmation(flags commandFlags) error {
	if flags.bools["yes"] {
		return nil
	}
	return errors.New("destructive operation requires --yes")
}

// Scan syntax without reading input, configuration, or credentials.
// Scalar values are opaque, including values that look like options.
func scanCommandArgs(args []string) ([]string, bool) {
	var pos []string
	help := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--help" {
			help = true
			continue
		}
		if arg == "--version" {
			pos = append(pos, arg)
			continue
		}
		name, _, hasValue := splitFlag(arg)
		if name == "" {
			pos = append(pos, arg)
			continue
		}
		if !hasValue && !isBooleanCommandFlag(name) {
			i++
		}
	}
	return pos, help
}

func allowedCommandFlags(pos []string) string {
	for n := len(pos); n > 0; n-- {
		if names, ok := commandFlagAllowlist[strings.Join(pos[:n], " ")]; ok {
			return names
		}
	}
	return ""
}

func isBooleanCommandFlag(name string) bool {
	switch name {
	case "save", "yes", "dry-run", "stream", "include-valves", "allow-sensitive-ui-keys", "show-url", "verify-url", "external", "all-users", "manifest":
		return true
	}
	return false
}

const bodyFlags = "data file"

const confirmationFlags = "yes"

const directoryFlags = "query page order-by direction"

// Report query contracts are endpoint-specific; unknown query keys are silently
// ignored by upstream and must not appear to constrain a successful report.
const analyticsDateFlags = "start-date end-date"

const analyticsAggregateFlags = analyticsDateFlags + " group-id"

var commandFlagAllowlist = map[string]string{
	"api":                                        bodyFlags + " method header api-key-header",
	"auth login":                                 bodyFlags + " save",
	"auth profile update":                        bodyFlags,
	"auth password update":                       bodyFlags,
	"auth admin-config set":                      bodyFlags,
	"auth ldap-server-config set":                bodyFlags,
	"auth ldap-config set":                       bodyFlags,
	"auth oauth-config set":                      bodyFlags,
	"tasks config set":                           bodyFlags,
	"tasks skills attach":                        "external",
	"models list":                                "query view-option tag order-by direction page",
	"models base":                                "tag",
	"models create":                              bodyFlags,
	"models import":                              bodyFlags,
	"models sync":                                bodyFlags + " " + confirmationFlags,
	"models update":                              bodyFlags,
	"models toggle":                              bodyFlags,
	"models access-update":                       bodyFlags,
	"models delete":                              bodyFlags,
	"config import":                              bodyFlags,
	"config connections set":                     bodyFlags,
	"config tool-servers set":                    bodyFlags,
	"config tool-servers verify":                 bodyFlags,
	"config terminal-servers set":                bodyFlags,
	"config terminal-servers verify":             bodyFlags,
	"config terminal-servers policy":             bodyFlags,
	"config terminal-servers lifecycle":          bodyFlags,
	"config terminal-servers refresh":            bodyFlags,
	"config terminal-servers access-grants diff": bodyFlags,
	"config terminal-servers access-grants set":  bodyFlags,
	"config code-execution set":                  bodyFlags,
	"config models set":                          bodyFlags,
	"config suggestions":                         bodyFlags,
	"config banners set":                         bodyFlags,
	"config oauth-client register":               bodyFlags + " type",
	"files upload":                               "metadata process process-in-background",
	"files list":                                 "content page",
	"files search":                               "filename skip limit content",
	"files update-content":                       bodyFlags,
	"files rename":                               "name",
	"knowledge list":                             "page",
	"knowledge search":                           "query view-option source page",
	"knowledge search-files":                     "query include-content page",
	"knowledge create":                           bodyFlags,
	"knowledge update":                           bodyFlags,
	"knowledge access-update":                    bodyFlags,
	"knowledge files list":                       "page query include-content view-option order-by direction directory-id limit",
	"knowledge files update":                     bodyFlags,
	"knowledge files remove":                     bodyFlags,
	"knowledge files move":                       bodyFlags,
	"knowledge files batch-add":                  bodyFlags,
	"knowledge dirs create":                      bodyFlags,
	"knowledge dirs update":                      bodyFlags,
	"knowledge sync":                             bodyFlags,
	"manifests diff":                             "file directory ",
	"manifests apply":                            "file directory dry-run",
	"manifests sync":                             "file directory scope dry-run " + confirmationFlags,
	"channels create":                            bodyFlags,
	"channels update":                            bodyFlags,
	"channels delete":                            confirmationFlags,
	"channels members list":                      directoryFlags,
	"channels members add":                       bodyFlags,
	"channels members remove":                    bodyFlags,
	"channels members active":                    bodyFlags,
	"channels messages list":                     "skip limit",
	"channels messages post":                     bodyFlags,
	"channels messages thread":                   "skip limit",
	"channels messages update":                   bodyFlags,
	"channels messages delete":                   confirmationFlags,
	"channels pins list":                         "page",
	"channels reactions add":                     bodyFlags,
	"channels reactions remove":                  bodyFlags,
	"webhooks channels create":                   bodyFlags,
	"webhooks channels ensure":                   bodyFlags + " name show-url verify-url expected-url expected-url-env",
	"webhooks channels update":                   bodyFlags,
	"webhooks channels delete":                   confirmationFlags,
	"webhooks channels url":                      "show-url",
	"webhooks events create":                     bodyFlags,
	"webhooks events update":                     bodyFlags,
	"webhooks events delete":                     confirmationFlags,
	"groups list":                                "share",
	"groups create":                              bodyFlags,
	"groups update":                              bodyFlags,
	"groups delete":                              confirmationFlags,
	"groups users add":                           bodyFlags,
	"groups users remove":                        bodyFlags,
	"users list":                                 directoryFlags,
	"users search":                               directoryFlags,
	"users create":                               bodyFlags,
	"users update":                               bodyFlags,
	"users delete":                               confirmationFlags,
	"users settings update":                      bodyFlags + " allow-sensitive-ui-keys",
	"functions list":                             "type",
	"functions create":                           bodyFlags,
	"functions update":                           bodyFlags,
	"functions delete":                           confirmationFlags,
	"functions export":                           "include-valves",
	"functions sync":                             bodyFlags + " " + confirmationFlags,
	"functions valves update":                    bodyFlags,
	"functions valves user update":               bodyFlags,
	"skills list":                                "query view-option page",
	"skills create":                              bodyFlags,
	"skills update":                              bodyFlags,
	"skills access-update":                       bodyFlags,
	"skills delete":                              confirmationFlags,
	"skills export":                              "format",
	"tools create":                               bodyFlags,
	"tools update":                               bodyFlags,
	"tools access-update":                        bodyFlags,
	"tools load-url":                             bodyFlags,
	"tools export":                               "manifest directory ",
	"tools valves update":                        bodyFlags,
	"tools valves user update":                   bodyFlags,
	"chats list":                                 "user-id archived folder-id page",
	"chats search":                               "query page",
	"chats export":                               "chat-id all-users",
	"chats import":                               bodyFlags,
	"chats compact":                              bodyFlags,
	"chats delete":                               confirmationFlags,
	"chats tags set":                             bodyFlags,
	"chats tags delete":                          bodyFlags,
	"analytics models":                           analyticsAggregateFlags,
	"analytics models chats":                     analyticsDateFlags + " skip limit order-by direction",
	"analytics models overview":                  "days",
	"analytics users":                            analyticsAggregateFlags + " limit",
	"analytics messages":                         analyticsDateFlags + " user-id model-id chat-id skip limit",
	"analytics summary":                          analyticsAggregateFlags,
	"analytics daily":                            analyticsAggregateFlags + " granularity",
	"analytics tokens":                           analyticsAggregateFlags,
	"automations list":                           "page status",
	"automations create":                         bodyFlags,
	"automations update":                         bodyFlags,
	"automations delete":                         confirmationFlags,
	"automations runs list":                      "limit skip",
	"scim":                                       "scim-token",
	"scim users list":                            "scim-token start-index count filter",
	"scim users create":                          bodyFlags + " scim-token",
	"scim users replace":                         bodyFlags + " scim-token",
	"scim users patch":                           bodyFlags + " scim-token",
	"scim users delete":                          "scim-token " + confirmationFlags,
	"scim groups list":                           "scim-token start-index count filter",
	"scim groups create":                         bodyFlags + " scim-token",
	"scim groups replace":                        bodyFlags + " scim-token",
	"scim groups patch":                          bodyFlags + " scim-token",
	"scim groups delete":                         "scim-token " + confirmationFlags,
	"providers openai config update":             bodyFlags,
	"providers openai verify":                    bodyFlags,
	"providers openai request":                   bodyFlags + " method header stream",
	"providers ollama config update":             bodyFlags,
	"providers ollama verify":                    bodyFlags,
	"providers ollama request":                   bodyFlags + " method header stream",
}
