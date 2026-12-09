# oictl

`oictl` is a command-line client for [Open WebUI](https://github.com/open-webui/open-webui). Operators use it to administer an instance, export resources, and automate configuration changes from a terminal or script.

You can use `oictl` for these tasks:

- Manage models, knowledge bases, files, prompts, tools, functions, and skills.
- Administer users, groups, channels, and webhooks.
- Preview and apply declarative JSON and YAML manifests and their access grants.
- Export resources and configuration, inspect analytics, and work with automations, SCIM provisioning, and provider APIs through Open WebUI.

A manifest is a file that declares desired resource state. An access grant is a rule that gives a user or group read or write access. Every command connects to an existing Open WebUI instance. Access depends on your account permissions and the APIs enabled on that server.

## Build from source

`oictl` requires [Go](https://go.dev/dl/) 1.26.4 or later. Clone the repository and build the binary:

```sh
git clone https://github.com/serge-medvedev/oictl.git
cd oictl
go build -o bin/oictl ./cmd/oictl
export PATH="$PWD/bin:$PATH"
oictl --help
```

The `PATH` line makes the built binary available in the current shell. Run `oictl --version` to print the build version.

## Quick start

You need your Open WebUI URL and an API key or a session JWT. If your account can use API keys, copy a key from `Settings > Account` in Open WebUI. See the [Open WebUI API key guide](https://docs.openwebui.com/features/authentication-access/api-keys).

Export the URL and token in your shell:

```sh
export OPEN_WEBUI_URL='https://openwebui.example.com'
export OPEN_WEBUI_API_KEY='YOUR_API_KEY'
```

List the models that your account can access:

```sh
oictl models list --output table
```

Default output formats depend on the command. Pass `--output json` for structured output in scripts, or pass `--output table` for a compact terminal view. Do not put real credentials in shared scripts or shell history. Other users or logs can read them. For repeated access or multiple instances, read [connection configuration and profiles](docs/configuration.md).

## Typical workflows

Inspect resources and write local exports with these commands:

```sh
oictl knowledge list
oictl models export --out models.json
oictl config export --out config.json
```

For declarative changes, write a resource manifest from the [manifest guide](docs/manifests.md). Preview the plan first, then apply it:

```sh
oictl manifests diff --file prompt.json
oictl manifests apply --file prompt.json
```

`apply` creates or updates declared resources without deleting omitted resources. `sync` can delete remote resources that are absent from the selected scope. Preview a sync plan with `--dry-run` before you pass `--yes` to delete resources.

Read [workflow examples](docs/workflows.md) for resource updates, exports, channels, webhooks, and integrations.

## Safety and deployment limits

Read these operational limits before you run mutating commands:

- Open WebUI API availability and permissions vary by deployment. Read [API behavior](docs/api.md) for resource contracts and deployment limits.
- JSON responses and export files can contain credentials, personal data, or sensitive configuration. `oictl` writes profile and export files with mode `0600`. Keep these files out of version control.
- Tool and function source runs as Python inside Open WebUI. Deploy source only from trusted authors.
- Preview support is action-specific. Read the action `--help` output before you use `--dry-run`. Unsupported actions reject `--dry-run`.

## Documentation and help

Command help works offline without credentials or a server. Append `--help` at any command level to inspect usage, flags, inputs, and JSON examples:

```sh
oictl users --help
oictl users create --help
oictl manifests apply --help
```

Read the full guides in this repository:

- [Connection configuration and profiles](docs/configuration.md): authentication, configuration precedence, request input, output rules, and timeouts.
- [Workflow examples](docs/workflows.md): commands grouped by operator task.
- [Declarative resource manifests](docs/manifests.md): authoring, access grants, diff, apply, and sync.
- [API behavior](docs/api.md): resource contracts and deployment limits.

Report bugs or request features in [GitHub issues](https://github.com/serge-medvedev/oictl/issues). Include the output of `oictl --version`, your Open WebUI version, and a reproduction with credentials and private data removed.

## Development and license

Run the test suite and static analysis from the repository root:

```sh
go test ./...
go vet ./...
```

Follow the [repository instructions](AGENTS.md) and use Conventional Commits for all changes. This project uses the [MIT](LICENSE) license.
