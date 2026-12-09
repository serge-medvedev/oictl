# API behavior

[Project overview and quick start](../README.md) | [Connection configuration and profiles](configuration.md) | [Workflow examples](workflows.md) | [Manifest guide](manifests.md)

This guide describes resource contracts and deployment limits. Run `<command> --help` offline for exact flags, required fields, and JSON examples. Read [connection configuration and profiles](configuration.md) for target precedence, timeouts, output protection, and request body input.

## Deployment requirements

`oictl` calls the APIs exposed by your Open WebUI instance. Endpoint availability, permissions, enabled features, and request fields vary by deployment. This guide does not guarantee a minimum Open WebUI release. Make sure that your deployment exposes an endpoint before you run a command against it.

Normal commands authenticate with an API key or JWT and follow server authorization. SCIM commands require a separate provisioning token. Provider commands route through the configured Open WebUI instance and reject external provider URLs or `Authorization` header overrides. If your deployment exposes custom endpoints outside the typed commands, call them with `oictl api`. `oictl api` takes one endpoint argument, defaults `--method` to `GET`, and forwards any supplied nonempty `--method` verbatim without trimming.

For non-2xx HTTP responses, stderr prints the canonical HTTP status and a sanitized JSON error body. Non-JSON or truncated error bodies print `<redacted non-JSON response body>` instead of raw text, and `oictl` sanitizes response read and close failure messages. Successful responses keep their raw response bytes unchanged.

## Model and function inventories

`models import` and `models sync` require a native JSON object in the shape `{"models":[...]}`. Each entry carries native Open WebUI model fields. `oictl` submits the payload without inserting a default `params` field and rejects top-level JSON arrays.

`functions sync` requires a native JSON object in the shape `{"functions":[...]}`. `oictl` rejects top-level JSON arrays.

Missing or wrongly shaped inventories fail before any HTTP request. An empty `models sync` requires `--yes`. Every `functions sync` requires `--yes`. These native inventory commands differ from [declarative manifest reconciliation](manifests.md).

## Export formats

`chats export` exports the chats of the authenticated user and preserves the NDJSON format from the server. Pass `--all-users` to select the administrative database export, which produces JSON for all users. Do not combine `--all-users` with `--chat-id`.

`skills export` and `skills export <skill-id>` output JSON packages on stdout or to `--out PATH`. A skill package is a JSON document that holds the root `SKILL.md` file and all supporting files. Packages contain `id`, `name`, `description`, `meta`, `files`, and `is_active`. Packages do not contain access grants, owner metadata, revision history, or `version_id`.

`skills get` returns root content, access metadata, and `version_id`. It is not a package backup. `skills export <skill-id> --format manifest --out skill.md` writes only root Markdown and supported frontmatter fields. Markdown export cannot back up supporting files, complex metadata, or access grants.

## Skill input and revisions

`skills create` and `skills update` accept JSON through `--data` or `--file`. Skill create and update JSON requires `id` and `name`, while `content` is optional.

Skill creation and update payloads follow these rules:

- Creation accepts `files` or `data.files`, not both, as a package that includes a UTF-8 `SKILL.md` file. Without package or content input, Open WebUI creates an empty root file.
- Metadata-only updates preserve omitted description, metadata, active state, and files.
- Content-only updates replace `SKILL.md` and keep supporting files.
- Non-null `files`, `data`, or `operations` updates are mutually exclusive. They require the current `expected_version_id` from `skills get`. A missing version returns HTTP `400`, and a mismatch returns HTTP `409`.
- Optional `commit_message` records a revision message.

## Task model configuration

Manage task model configuration with `oictl tasks config`. In the Open WebUI payload, `TASK_MODEL` maps to `task.model.default`, and `TASK_MODEL_EXTERNAL` maps to `task.model.external`.

`oictl` has no separate `task-model` or `task-models` command family. Run `oictl tasks skills attach <skill-id>...` to attach existing skills by exact skill ID to the configured task model. Pass `--external` to target `TASK_MODEL_EXTERNAL` instead of `TASK_MODEL`.

## Channels and webhooks

`channels list` returns all accessible channels for the caller. It rejects page, query, and sort flags. `channels members active` forwards native JSON using `is_active`. `channels reactions add` and `channels reactions remove` require JSON via `--data` or `--file`. Channel manifests read the administrative inventory, subject to server authorization.

A webhook is an HTTP callback for messages or events. `webhooks channels create` and `webhooks channels update` require a JSON payload via `--data` or `--file`, and updates send a full replacement payload. `webhooks channels ensure` uses `--name` only to locate an existing webhook by exact name. When no webhook matches, `ensure` creates one from the supplied JSON payload, whose `name` field must match `--name`.

Webhook table output fails closed on non-JSON responses and redacts channel webhook tokens, constructed incoming webhook URLs, and event destination URLs. JSON output preserves complete server responses and can contain secrets. `webhooks channels url --show-url` prints the full incoming URL. `--out PATH` writes that URL to a file without printing it to the terminal.

## User settings

`users settings get` and `users settings update` call the standard current-user API. `users settings update` shallow-patches keys inside `ui`. Omitted keys stay unchanged. A per-key `null` removes that key. A nested object replaces that key instead of merging recursively. `{}`, `{"ui":{}}`, and `{"ui":null}` do not clear stored UI preferences.

Server permissions can filter supplied values. To remove `toolServers`, send `{"ui":{"toolServers":null}}` with `--allow-sensitive-ui-keys`. That flag does not bypass server permission enforcement. If your deployment provides custom endpoints outside the standard current-user API, use `oictl api`.

## Pagination and analytics

`chats list`, `chats search`, and `automations list` use `--page` with a server-defined page size. Those commands reject `--limit` and `--skip`. `chats search` requires `--query TEXT`. `automations runs list` supports `--limit` and `--skip`.

Analytics filters depend on the report:

- `analytics models`, `analytics summary`, and `analytics tokens` accept `--start-date`, `--end-date`, and `--group-id`.
- `analytics users` accepts `--start-date`, `--end-date`, `--group-id`, and `--limit`.
- `analytics daily` accepts `--start-date`, `--end-date`, `--group-id`, and `--granularity`.
- `analytics models chats` accepts `--start-date`, `--end-date`, `--skip`, `--limit`, `--order-by`, and `--direction`.
- `analytics models overview` accepts `--days`.
- `analytics messages` accepts `--start-date`, `--end-date`, `--model-id`, `--user-id`, `--chat-id`, `--skip`, and `--limit`.

For `analytics messages`, selector precedence is `chat > model > user`, not logical AND. The `chat` selector ignores dates, `--skip`, and `--limit`. The `user` selector ignores dates. The `model` selector uses dates, `--skip`, and `--limit`. Without any selector, the server returns an empty list. Unsupported report flags fail before any HTTP request.

## SCIM pagination and PATCH

`scim users list` and `scim groups list` accept the local CLI flag `--start-index`. `oictl` sends that value as the native SCIM query parameter `startIndex`.

SCIM user PATCH supports `add` and `replace` on these paths:

- `active`
- `userName`
- `displayName`
- `emails[primary eq true].value`
- `name.formatted`
- `externalId`

Nonempty pathless objects keyed by those supported paths work as well. Only `externalId` supports `remove`. Invalid operations, paths, or typed values return HTTP `400` errors before persistence. Requests use a SCIM `Operations` envelope, not JSON Patch.

## File uploads, providers, and terminal server grants

`files upload` sends a multipart MIME type derived from the filename or media bytes, with a binary fallback for unknown content. Open WebUI uses that MIME type for media handling such as configured audio transcription. `--metadata` sends a separate inline JSON text field.

Provider configuration updates use `providers openai config update` and `providers ollama config update`. `providers openai request` and `providers ollama request` accept exact uppercase `--method` values `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, and `OPTIONS`. `knowledge sync` supports `diff` and `cleanup`.

`config terminal-servers access-grants` inspects, compares, and replaces `config.access_grants` for one terminal server connection selected by exact connection ID. Desired grant input for `diff` and `set` is a JSON array of grant objects. An empty array `[]` clears grants, and `null` is rejected. Passing `--out PATH` writes the JSON result to that file without printing it to stdout. Read the [terminal server manifest guide](manifests.md#terminal-server-connection) for declarative management.
