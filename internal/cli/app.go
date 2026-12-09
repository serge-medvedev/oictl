package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

type App struct {
	out           io.Writer
	err           io.Writer
	version       string
	getenv        func(string) string
	userConfigDir func() (string, error)
	httpClient    *http.Client
}

func New(out io.Writer, err io.Writer, version string) *App {
	return &App{
		out:           out,
		err:           err,
		version:       version,
		getenv:        os.Getenv,
		userConfigDir: os.UserConfigDir,
		httpClient:    http.DefaultClient,
	}
}

func (a *App) Run(ctx context.Context, args []string) int {
	// Check and report ignored writes after all deferred help suffixes.
	out := &checkedWriter{writer: a.out}
	diagnostics := &checkedWriter{writer: a.err}
	scoped := *a
	scoped.out, scoped.err = out, diagnostics
	code := scoped.run(ctx, args)
	if out.err != nil {
		if code == 0 {
			fmt.Fprintf(diagnostics, "write output: %v\n", out.err)
		}
		return 1
	}
	if diagnostics.err != nil {
		return 1
	}
	return code
}

func (a *App) run(ctx context.Context, args []string) int {
	if err := ctx.Err(); err != nil {
		return a.failRequest(err)
	}
	inv, err := parseInvocation(args)
	if err != nil {
		fmt.Fprintln(a.err, err)
		path, _ := contextualHelpPath(inv.args)
		a.printHelpHint(a.err, path)
		return 1
	}
	if len(inv.args) > 0 && inv.args[0] == "--version" {
		fmt.Fprintf(a.out, "oictl %s\n", a.version)
		return 0
	}
	if inv.help {
		return a.printCommandHelp(ctx, inv.args)
	}
	if len(inv.args) == 0 {
		a.printHelp(a.out)
		return 0
	}
	if len(inv.args) == 1 {
		for key := range jsonInputReferences {
			if strings.HasPrefix(key, inv.args[0]+" ") {
				defer fmt.Fprintln(a.out, "\nJSON input fields and examples: append --help to an action (selectors optional).")
				break
			}
		}
	}
	return a.runCommand(ctx, inv.global, inv.flags, inv.args)
}

func (a *App) runCommand(ctx context.Context, global globalOptions, flags commandFlags, args []string) int {
	switch args[0] {
	case "api":
		return a.runAPI(ctx, global, flags, args[1:])
	case "auth":
		return a.runAuth(ctx, global, flags, args[1:])
	case "analytics":
		return a.runAnalytics(ctx, global, flags, args[1:])
	case "automations":
		return a.runAutomations(ctx, global, flags, args[1:])
	case "chats":
		return a.runChats(ctx, global, flags, args[1:])
	case "channels":
		return a.runChannels(ctx, global, flags, args[1:])
	case "config":
		return a.runConfig(ctx, global, flags, args[1:])
	case "files":
		return a.runFiles(ctx, global, flags, args[1:])
	case "functions":
		return a.runFunctions(ctx, global, flags, args[1:])
	case "groups":
		return a.runGroups(ctx, global, flags, args[1:])
	case "knowledge":
		return a.runKnowledge(ctx, global, flags, args[1:])
	case "manifests":
		return a.runManifests(ctx, global, flags, args[1:])
	case "models":
		return a.runModels(ctx, global, flags, args[1:])
	case "profiles":
		return a.runProfiles(global, args[1:])
	case "providers":
		return a.runProviders(ctx, global, flags, args[1:])
	case "scim":
		return a.runSCIM(ctx, global, flags, args[1:])
	case "skills":
		return a.runSkills(ctx, global, flags, args[1:])
	case "tasks":
		return a.runTasks(ctx, global, flags, args[1:])
	case "tools":
		return a.runTools(ctx, global, flags, args[1:])
	case "users":
		return a.runUsers(ctx, global, flags, args[1:])
	case "webhooks":
		return a.runWebhooks(ctx, global, flags, args[1:])
	default:
		fmt.Fprintf(a.err, "unknown command %q\n\n", args[0])
		a.printHelp(a.err)
		return 1
	}
}

func (a *App) printHelp(w io.Writer) {
	fmt.Fprint(w, `oictl controls Open WebUI from the command line.

Usage:
  oictl [global flags] <command> [args]

Global Flags:
  --profile string   Named profile to use
  --base-url string  Open WebUI base URL
  --token string     Open WebUI API key or JWT token
  --output string    Output format: json or table (default json)
  --timeout string   Request timeout, such as 30s
  --out path         Write raw response output to a file
  --help             Show command help
  --version          Print version information

Commands:
  api          Make an authenticated Open WebUI API request
  analytics    Inspect administrative analytics reports
  auth         Manage session, profile, API key, and auth configuration
  automations  Manage scheduled automation workflows
  chats        Manage chats and chat workflows
  channels     Manage Open WebUI channels, members, messages, pins, and reactions
  config       Manage Open WebUI configuration
  files        Manage Open WebUI files
  functions    Manage Open WebUI functions and filters
  groups       Manage native Open WebUI groups
  knowledge    Manage Open WebUI knowledge bases
  manifests    Diff, apply, and sync declarative resource manifests
  models       Manage Open WebUI models
  profiles     Manage local oictl profiles
  providers    Send guarded provider passthrough requests via Open WebUI
  scim         Manage SCIM 2.0 provisioning resources
  skills       Manage Open WebUI skills
  tasks        Manage Open WebUI task configuration
  tools        Manage Open WebUI tools
  users        Manage Open WebUI users and user settings
  webhooks     Manage channel incoming webhooks and global event webhooks
`)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
