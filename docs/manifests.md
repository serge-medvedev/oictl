# Declarative resource manifests

[Project overview and quick start](../README.md) | [Connection configuration and profiles](configuration.md) | [Workflow examples](workflows.md) | [API behavior](api.md)

A manifest is a JSON or YAML file that declares desired resource state for Open WebUI. `oictl manifests` loads single-document `.json` and `.yaml` files and plans resource changes before applying them. Envelope, `metadata`, and `access_grants` field names are case-sensitive, and unknown or misspelled fields are rejected. `metadata.name` selects the target resource only and never fills omitted creation fields inside `spec`.

## Commands and scopes

Use `diff`, `apply`, and `sync` to preview and reconcile manifests:

```sh
oictl manifests diff --file prompt.json
oictl manifests apply --directory manifests/
oictl manifests apply --dry-run --file prompt.json --output json
oictl manifests sync --scope prompts --directory manifests/ --yes
oictl manifests sync --scope models --directory manifests/ --yes
oictl manifests sync --scope channels --directory manifests/ --yes
```

`apply` creates or updates declared resources and does not delete omitted resources. `sync` reconciles the selected `--scope` and requires `--yes` when the plan includes deletes. Directory inputs recursively load `.json` and `.yaml` files in sorted path order.

Supported manifest kinds are `Knowledge`, `Prompt`, `Tool`, `ToolValve`, `Model`, `Skill`, `Function`, `FunctionValve`, `Group`, `Channel`, and `TerminalServerConnection`. Valid `--scope` values are `knowledge`, `models`, `prompts`, `tools`, `skills`, `functions`, `groups`, `channels`, and `all`. `ToolValve`, `FunctionValve`, and `TerminalServerConnection` manifests are excluded from sync pruning.

## Authoring values and content files

Manifest string values can reference environment variables with `${VAR}` placeholders. Placeholder names must be standard environment identifiers such as `TEAM_NAME`. `oictl` replaces placeholders from the process environment after parsing JSON or YAML and before planning. If a referenced variable is unset, `oictl` stops before contacting Open WebUI and reports the file path and variable name. Shell-style expressions such as `${VAR:-default}` are rejected.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Prompt",
  "metadata": { "name": "${PROMPT_COMMAND}" },
  "spec": {
    "command": "${PROMPT_COMMAND}",
    "name": "${PROMPT_COMMAND}",
    "content": "Use ${TEAM_NAME} runbooks."
  },
  "access_grants": [
    { "principal_type": "group", "principal_name": "${TEAM_NAME}", "permission": "read" }
  ]
}
```

Use `spec.content_file` instead of `spec.content` for large bodies on `Prompt`, `Tool`, `Skill`, and `Function` manifests. The path can contain `${VAR}` placeholders. `oictl` resolves relative paths from the directory of the manifest file. `oictl` reads the UTF-8 file text into `spec.content` and removes `content_file` before planning. Declaring both `spec.content` and `spec.content_file` causes an error before planning.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Tool",
  "metadata": { "name": "incident_lookup" },
  "spec": {
    "id": "incident_lookup",
    "name": "incident_lookup",
    "content_file": "tools/incident_lookup.py",
    "meta": {}
  },
  "access_grants": []
}
```

## Reconciliation and access grants

For kinds that expose `spec.is_active`, `oictl` reconciles active state only when the manifest declares `spec.is_active`. If `spec.is_active` is omitted, `diff` and `apply` preserve the remote active state for existing resources. Resource discovery reads all reported pages before matching, grant resolution, or pruning. Exact remote IDs take precedence over names, and ambiguous names or duplicate manifest identities fail before mutation.

An access grant is a rule that gives a user or group read or write access. Top-level `access_grants` works on `Knowledge`, `Prompt`, `Tool`, `Model`, `Skill`, `Channel`, and `TerminalServerConnection`. Declaring `access_grants` on `Function`, `FunctionValve`, `Group`, or `ToolValve` fails before any remote request. Omitting `access_grants` leaves existing remote grants unmanaged. An explicit empty array `[]` clears non-owner grants, and `access_grants: null` is rejected.

Public access uses a `user` grant with `principal_id: "*"`. Each grant entry requires `principal_type` (`user` or `group`), `permission` (`read` or `write`), and one selector:

- `principal_id`: raw Open WebUI principal ID, used unchanged.
- `principal_email`: exact user email, valid only with `principal_type: "user"`.
- `principal_name`: exact user or group name within `principal_type`.
- `principal_ref`: exact ID, email, or name for users, or exact ID or name for groups. Optional lowercase `user:` and `group:` prefixes must match `principal_type`.

Reference fields are authoring inputs only. `diff`, dry-run `apply`, `apply`, and `sync` resolve them to Open WebUI `principal_id` values before planning or mutation. Resolution failures, ambiguous matches, and type mismatches stop execution before mutation. Manifests that use only `principal_id` values such as `*` do not query the user or group directory.

```json
[
  { "principal_type": "user", "principal_email": "analyst@example.com", "permission": "read" },
  { "principal_type": "user", "principal_name": "Analyst One", "permission": "read" },
  { "principal_type": "group", "principal_name": "SRE", "permission": "write" },
  { "principal_type": "group", "principal_ref": "group:SRE", "permission": "read" }
]
```

## Prompt

Prompt creation requires `spec.command`, `spec.name`, and `spec.content` or `spec.content_file`. Prompt manifests use `spec.name` rather than `title`. Prompt content updates preserve omitted fields and unmanaged grants, and dedicated grant replacements run afterward.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Prompt",
  "metadata": { "name": "summarize" },
  "spec": {
    "command": "summarize",
    "name": "Summarize",
    "content": "Summarize the selected text."
  },
  "access_grants": [
    { "principal_type": "user", "principal_email": "analyst@example.com", "permission": "read" },
    { "principal_type": "user", "principal_id": "*", "permission": "read" }
  ]
}
```

## Knowledge

Knowledge creation requires non-empty `spec.name` and a string `spec.description`. Updates overlay declared fields onto the current required `name` and `description` form. Knowledge content updates preserve unmanaged grants, and explicit `access_grants` reconcile through the access endpoint.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Knowledge",
  "metadata": { "name": "ops-runbooks" },
  "spec": {
    "name": "ops-runbooks",
    "description": "Operational runbooks"
  },
  "access_grants": [
    { "principal_type": "group", "principal_name": "SRE", "permission": "write" }
  ]
}
```

## Tool

You can author Tool manifests directly or export them from Open WebUI as JSON. Run `oictl tools export <tool-id> --manifest --out tool.json` for one tool, or run `oictl tools export --manifest --directory manifests/tools` for all tools. Creation requires lowercase `spec.id`, `spec.name`, `spec.content` or `spec.content_file`, and non-null object `spec.meta`. Tool updates preserve omitted fields and unmanaged grants, and explicit `access_grants` reconcile separately.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Tool",
  "metadata": { "name": "incident_lookup" },
  "spec": {
    "id": "incident_lookup",
    "name": "incident_lookup",
    "content": "class Tools:\n    pass\n",
    "meta": {}
  },
  "access_grants": []
}
```

## Tool valve

A valve is a setting object for a tool or function. `ToolValve` manifests manage global valve values for an existing tool. `metadata.name` must be the canonical lowercase Open WebUI tool ID in `/api/v1/tools/id/{id}/valves`, not a display name. `oictl` sends `spec` directly to the global valve update endpoint.

Per-user tool valves are outside declarative manifests. Use `oictl tools valves user` for imperative per-user valve commands. Valve manifests do not support `access_grants`, do not create or delete the owning tool, and are excluded from sync pruning.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "ToolValve",
  "metadata": { "name": "incident_lookup" },
  "spec": {
    "enabled": true,
    "api_key": "secret"
  }
}
```

## Model

Model manifests read the administrative `/api/v1/models/all` inventory, which requires an administrator credential. `metadata.name` selects the target model ID. `spec.id`, `spec.name`, non-null object `spec.meta`, and non-null object `spec.params` are required, and `spec.id` must match `metadata.name`.

Updates keep target binding to the resolved model ID and preserve omitted `spec.is_active`. Use `--scope models` or `--scope all` to prune omitted models during sync.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Model",
  "metadata": { "name": "llama-ops" },
  "spec": {
    "id": "llama-ops",
    "base_model_id": "llama3.1:8b",
    "name": "Llama Ops",
    "meta": {
      "description": "Operations assistant"
    },
    "params": {
      "temperature": 0.2
    },
    "is_active": true
  },
  "access_grants": [
    { "principal_type": "group", "principal_id": "sre", "permission": "read" }
  ]
}
```

## Skill

Skill manifests manage Open WebUI skill records and optional top-level `access_grants`. Creation requires `spec.id` and `spec.name`, while `spec.content` is optional. Updates preserve omitted metadata, active state, and supporting files. Use native `oictl skills` JSON commands for multi-file packages, `expected_version_id`, and file operations.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Skill",
  "metadata": { "name": "review-helper" },
  "spec": {
    "id": "review-helper",
    "name": "Review Helper",
    "content": "Review the selected text for operational risks."
  },
  "access_grants": [
    { "principal_type": "group", "principal_id": "sre", "permission": "write" }
  ]
}
```

## Function

Function manifests manage Open WebUI function records and do not support `access_grants`. Creation requires lowercase `spec.id`, `spec.name`, `spec.content` or `spec.content_file`, and non-null object `spec.meta`. Function IDs in `metadata.name` and `spec.id` must be canonical lowercase identifiers, and duplicate IDs fail before mutation. Updates preserve omitted fields, and explicit `spec.is_active` and `spec.is_global` changes use dedicated toggle endpoints.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Function",
  "metadata": { "name": "ops_filter" },
  "spec": {
    "id": "ops_filter",
    "name": "Ops Filter",
    "content": "class Filter:\n    pass\n",
    "meta": {}
  }
}
```

## Function valve

`FunctionValve` manifests manage global valve values for an existing function. `metadata.name` must be the canonical lowercase Open WebUI function ID in `/api/v1/functions/id/{id}/valves`, not a display name. `oictl` sends `spec` directly to the global valve update endpoint.

Per-user function valves are outside declarative manifests. Use `oictl functions valves user` for imperative per-user valve commands. Valve manifests do not support `access_grants`, do not create or delete the owning function, and are excluded from sync pruning.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "FunctionValve",
  "metadata": { "name": "ops_filter" },
  "spec": {
    "threshold": 0.8,
    "mode": "strict"
  }
}
```

## Group

Group manifests manage native Open WebUI groups and do not support `access_grants`. Creation requires non-empty `spec.name` and a string `spec.description`. Updates overlay declared fields onto the current required `name` and `description` form. Manage group user membership with `oictl groups users` commands.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Group",
  "metadata": { "name": "sre" },
  "spec": {
    "id": "sre",
    "name": "SRE",
    "description": "Site reliability engineering"
  }
}
```

## Channel

Channel manifests read `/api/v1/channels/list`, the administrative channel inventory, instead of caller membership inventory. Creation requires non-empty `spec.name`. Channel updates reconcile `access_grants` through channel payloads and preserve omitted fields such as `is_private`, `data`, and `meta`.

Open WebUI assigns channel IDs and lowercases channel names. An exact ID in `metadata.name` matches first. Otherwise `oictl` requires a unique name match that accounts for lowercasing and `spec.name`. To rename an existing channel without ambiguity, set `metadata.name` to the remote channel ID.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "Channel",
  "metadata": { "name": "ops-room" },
  "spec": {
    "name": "Ops Room",
    "description": "Operational coordination"
  },
  "access_grants": [
    { "principal_type": "user", "principal_id": "*", "permission": "read" }
  ]
}
```

## Terminal server connection

`TerminalServerConnection` manifests update entries inside `/api/v1/configs/terminal_servers`. Creation requires non-empty `spec.id` and `spec.url`, and `spec.id` must match `metadata.name`. `metadata.name` selects the connection by exact `id` only. Top-level `access_grants` writes to `config.access_grants`, and omitting `access_grants` preserves existing grants even when `spec.config` changes.

Existing connection IDs cannot change through a manifest. Keep `metadata.name` set to the connection ID when you rename `spec.name`. Terminal server specs can contain secrets such as bearer keys. Protect manifest files and keep them out of public repositories.

```json
{
  "apiVersion": "oictl.openwebui/v1",
  "kind": "TerminalServerConnection",
  "metadata": { "name": "ops-shell" },
  "spec": {
    "id": "ops-shell",
    "name": "Ops Shell",
    "url": "https://terminal.example.com",
    "path": "/ws",
    "auth_type": "bearer"
  },
  "access_grants": [
    { "principal_type": "group", "principal_id": "sre", "permission": "read" }
  ]
}
```
