## Purpose
Define guarded provider passthrough commands routed through Open WebUI.

## Requirements

### Requirement: CLI exposes provider passthrough commands
The CLI SHALL expose `oictl providers` as the command family for guarded Open WebUI provider passthrough operations.

#### Scenario: Help lists provider families
- **WHEN** a user runs `oictl providers --help`
- **THEN** the help output lists OpenAI-compatible and Ollama-compatible provider subcommands that are implemented in this capability

### Requirement: Provider commands route through Open WebUI
Provider passthrough commands SHALL send requests to the configured Open WebUI instance and SHALL NOT contact arbitrary upstream provider URLs directly.

#### Scenario: User requests OpenAI-compatible models
- **WHEN** a user runs `oictl providers openai models`
- **THEN** the CLI requests the Open WebUI OpenAI-compatible models endpoint and returns the server response

#### Scenario: User requests Ollama tags
- **WHEN** a user runs `oictl providers ollama tags`
- **THEN** the CLI requests the Open WebUI Ollama-compatible tags endpoint and returns the server response

#### Scenario: User supplies an external provider URL
- **WHEN** a user attempts to pass a raw external provider URL to a provider passthrough command
- **THEN** the CLI rejects the command before sending the request and explains that passthrough requests are routed through Open WebUI

### Requirement: Provider commands expose configuration and verification operations
Provider commands SHALL support inspecting and updating provider configuration via `config get` and `config update` and SHALL support server-backed connection verification.

#### Scenario: Admin gets OpenAI provider config
- **WHEN** an admin runs `oictl providers openai config get --output json`
- **THEN** the CLI requests the Open WebUI OpenAI provider configuration endpoint and writes the JSON response

#### Scenario: Admin updates OpenAI provider config
- **WHEN** an admin runs `oictl providers openai config update --file openai-config.json`
- **THEN** the CLI sends the configuration payload to Open WebUI and returns the updated configuration response

#### Scenario: Unsupported provider config action is rejected
- **WHEN** a user runs an unknown provider config subcommand under `oictl providers openai config` or `oictl providers ollama config`
- **THEN** the CLI exits non-zero before contacting Open WebUI and reports the unknown provider config command

#### Scenario: Admin verifies an Ollama connection
- **WHEN** an admin runs `oictl providers ollama verify --file verify.json`
- **THEN** the CLI sends the verification payload to Open WebUI and returns the server verification response

#### Scenario: Non-admin updates provider config
- **WHEN** a non-admin runs `oictl providers openai config update --file openai-config.json`
- **THEN** the CLI sends the authenticated request and surfaces the server 401 or 403 response without masking it as a local validation error

### Requirement: Provider raw requests preserve passthrough semantics
Provider raw request commands SHALL require an uppercase HTTP method (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, or `OPTIONS`, defaulting to `GET`) via `--method` and SHALL preserve request body, streaming behavior, response body, and status-oriented exit behavior for Open WebUI provider passthrough paths.

#### Scenario: User sends OpenAI-compatible chat completion
- **WHEN** a user runs `oictl providers openai request --method POST /chat/completions --file request.json`
- **THEN** the CLI sends the JSON payload through Open WebUI and writes the provider response body to stdout

#### Scenario: User sends Ollama-compatible request
- **WHEN** a user runs `oictl providers ollama request --method POST /api/pull --file request.json`
- **THEN** the CLI sends the request through Open WebUI's Ollama passthrough path and writes the response body to stdout

#### Scenario: Provider response streams
- **WHEN** Open WebUI returns a streaming provider response
- **THEN** the CLI streams response chunks to stdout without waiting for the entire response body to be buffered

#### Scenario: Provider returns an error
- **WHEN** Open WebUI or the upstream provider returns a non-2xx response
- **THEN** the CLI exits non-zero and writes the canonical HTTP status and sanitized JSON error body (or `<redacted non-JSON response body>` when the error body is non-JSON or truncated) plus any sanitized response read or close failure cause to stderr

#### Scenario: Non-canonical provider HTTP method is rejected
- **WHEN** a user runs `oictl providers openai request --method post /chat/completions` or supplies a method outside `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, and `OPTIONS`
- **THEN** the CLI exits non-zero locally before sending a request and reports the unsupported HTTP method

### Requirement: Provider commands protect credentials and unsafe headers
Provider commands SHALL use the configured Open WebUI credential for the request to Open WebUI and SHALL avoid exposing local credentials in help, diagnostics, or raw header output.

#### Scenario: User requests help
- **WHEN** a user runs `oictl providers openai request --help`
- **THEN** the help output documents credential sources without printing credential values

#### Scenario: User supplies Authorization header override
- **WHEN** a user attempts to pass an `Authorization` header override to a provider passthrough command
- **THEN** the CLI rejects the unsafe header unless the implementation explicitly supports a safe override flag for that command

#### Scenario: Provider request fails authentication
- **WHEN** Open WebUI rejects a provider passthrough request because the local credential is invalid
- **THEN** the CLI-generated stderr output does not include the credential value
