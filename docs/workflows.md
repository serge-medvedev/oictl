# Workflow examples

[Project overview and quick start](../README.md) | [Connection configuration and profiles](configuration.md) | [Manifest guide](manifests.md) | [API behavior](api.md)

These examples assume a built `oictl` binary and a configured connection. Replace example IDs with the IDs from your Open WebUI instance. Input files such as `function.json`, `message.json`, and `request.json` are local files that you prepare. Run `<command> --help` for required fields and JSON examples.

Read-only examples inspect server state, though export commands write local files. Mutation examples are marked clearly and show separate tasks, not one script to run from top to bottom. Server permissions apply to every command.

## Inspect and export resources

Read resource lists and save local backups with these commands:

```sh
oictl models list --output json
oictl models export --out models.json
oictl config export --out config.json
oictl knowledge list
oictl knowledge export knowledge-id --out knowledge.zip
oictl tools list
```

Call an Open WebUI endpoint that has no dedicated command with `oictl api`:

```sh
oictl api /api/models
```

Exports can contain sensitive data. Export coverage varies by resource. Read [export formats](api.md#export-formats) for details.

## Upload a file

This command changes server state. Upload a local file with document processing disabled:

```sh
oictl files upload ./document.pdf --process false
```

Run `oictl files upload --help` for processing and metadata flags. Read [file uploads](api.md#file-uploads-providers-and-terminal-server-grants) for MIME handling details.

## Manage functions and filters

Open WebUI stores filters as `functions` records with `type` equal to `filter`. List, inspect, and export functions:

```sh
oictl functions list --type filter
oictl functions get function-id
oictl functions export --include-valves --out functions.json
```

These commands change server state. Create, update, load, sync, or toggle functions:

```sh
oictl functions create --file function.json
oictl functions update function-id --file function.json
oictl functions load-url https://example.invalid/function.py
oictl functions sync --file functions.json --yes
oictl functions toggle function-id
oictl functions toggle-global function-id
```

The URL above is a placeholder for a trusted source. Function source runs as Python inside Open WebUI. Deploy source only from trusted authors. `functions sync` requires `--yes` and expects the native `{"functions":[...]}` object envelope. Read [model and function inventories](api.md#model-and-function-inventories) for input rules.

This command deletes a function from the server:

```sh
oictl functions delete function-id --yes
```

## Manage tools and skills

List skills and export Tool manifests or a root Markdown skill file:

```sh
oictl skills list --query review
oictl tools export tool-id --manifest --out tool-manifest.json
oictl tools export --manifest --directory manifests/tools
oictl skills export skill-id --format manifest --out skill.md
```

Markdown skill export writes only the root `SKILL.md` file. To back up supporting files, use the [JSON package export](api.md#export-formats).

These commands change server state. Create tools and skills from prepared JSON inputs:

```sh
oictl tools create --file tool-create.json
oictl skills create --file skill.json
```

An exported Tool manifest uses the declarative manifest envelope, not the native `tools create` form. Run `oictl tools create --help` to prepare `tool-create.json`. To deploy an exported Tool manifest, preview and apply it with `oictl manifests`:

```sh
oictl manifests diff --file tool-manifest.json
oictl manifests apply --file tool-manifest.json
```

Tool source runs as Python inside Open WebUI, so use trusted source only. Read [skill input and revisions](api.md#skill-input-and-revisions) before you update skill packages or files.

## Configure task models and attach skills

Inspect current task configuration:

```sh
oictl tasks config get
```

These commands change server state. Update task configuration or attach existing skills to a task model:

```sh
oictl tasks config set --file tasks-config.json
oictl tasks skills attach review-helper ops-helper
oictl tasks skills attach --external review-helper
```

Pass exact existing skill IDs. `--external` targets `TASK_MODEL_EXTERNAL`. Without `--external`, `oictl` targets `TASK_MODEL`. Read [task model configuration](api.md#task-model-configuration) for the underlying keys.

## Administer users and groups

Native `users` and `groups` commands use the normal Open WebUI bearer token. Inspect groups and users:

```sh
oictl groups list --share true
oictl users get user-id
```

These commands change server state. Create or update users and groups, and add group members:

```sh
chmod 600 user-create.json
oictl users create --file user-create.json
oictl users update user-id --file user-update.json
oictl groups create --file group.json
oictl groups update group-id --file group.json
oictl groups users add group-id --data '{"user_ids":["user-id"]}'
```

User payloads can contain passwords. Restrict file permissions before you add credentials. Inline values and JSON responses are also sensitive. Native user administration is separate from [SCIM provisioning](configuration.md#scim-credentials).

These commands delete users and groups from the server:

```sh
oictl users delete user-id --yes
oictl groups delete group-id --yes
```

## Channels and webhooks

Inspect channels, channel members, incoming channel webhooks, and the event catalog:

```sh
oictl channels list
oictl channels members list channel-id --query alice
oictl webhooks channels list channel-id --output table
oictl webhooks events catalog
```

These commands change server state. Create a channel, post or pin a message, add a reaction, or manage webhooks:

```sh
oictl channels create --file channel.json
oictl channels messages post channel-id --file message.json
oictl channels pins set channel-id message-id
oictl channels reactions add channel-id message-id --data '{"name":"thumbs-up"}'
oictl webhooks channels create channel-id --data '{"name":"ci-bot"}'
oictl webhooks events create --file event-webhook.json
oictl webhooks events disable webhook-id
```

Write an incoming webhook URL to a file without printing it to stdout:

```sh
oictl webhooks channels url channel-id webhook-id --out webhook-url.txt
```

Pass `--show-url` only when you want to print the full incoming URL. Webhook table output redacts tokens and URLs, while JSON output preserves full values. Read [channels and webhooks](api.md#channels-and-webhooks) for output and update details.

## Apply declarative configuration

Prepare `.json` or `.yaml` resource files from the [manifest guide](manifests.md). Preview changes without modifying server state:

```sh
oictl manifests diff --file prompt.json
oictl manifests apply --dry-run --file prompt.json --output json
oictl manifests sync --scope prompts --directory manifests/ --dry-run
```

These commands change server state. `apply` creates or updates declared resources. `sync` also deletes omitted resources in the selected scope when you pass `--yes`:

```sh
oictl manifests apply --directory manifests/
oictl manifests sync --scope prompts --directory manifests/ --yes
```

`--scope all` reconciles every supported pruning scope. Pass `--scope all` only when your input directory defines the complete desired set for all pruning scopes. Access grants work on `Knowledge`, `Prompt`, `Tool`, `Model`, `Skill`, `Channel`, and `TerminalServerConnection` manifests. `Function`, `FunctionValve`, `Group`, and `ToolValve` manifests reject access grants before mutation.

## Chats, analytics, and automations

Read or export your own chats, and inspect administrative analytics:

```sh
oictl chats list --page 1
oictl chats export --out chats.ndjson
oictl analytics models --start-date 1700000000 --end-date 1700600000
```

Export chats for all users with an administrator credential:

```sh
oictl chats export --all-users --out all-chats.json
```

Own-chat export writes NDJSON, and `--all-users` writes database-wide JSON. Protect both export files. Read [pagination and analytics](api.md#pagination-and-analytics) for report filters and pagination rules.

This command changes server state. Create a scheduled automation from a prepared JSON file:

```sh
oictl automations create --file automation.json
```

## SCIM and provider integrations

SCIM requires a [dedicated provisioning token](configuration.md#scim-credentials). List SCIM users with pagination:

```sh
oictl scim users list --start-index 1 --count 50
```

Inspect Ollama tags or update OpenAI provider configuration through Open WebUI:

```sh
oictl providers ollama tags
oictl providers openai config update --file openai-config.json
```

Send a streaming completion request from a prepared JSON body with an explicit timeout:

```sh
oictl --timeout 2m providers openai request --method POST /chat/completions --file request.json --stream
```

Provider requests can invoke models and incur usage charges. They route through your configured Open WebUI instance and reject external provider URLs or `Authorization` header overrides.
