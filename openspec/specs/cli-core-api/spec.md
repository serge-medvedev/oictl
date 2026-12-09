## Purpose
Define shared CLI dispatch, target resolution, profiles, HTTP request execution, input loading, offline help, and output behavior for Open WebUI control commands.

## Requirements

### Requirement: Domain command dispatch
The CLI SHALL dispatch commands using a domain/action command tree and SHALL expose `--help` and `--version` as the top-level informational flags.

#### Scenario: Top-level help is printed
- **WHEN** the user runs `oictl --help` or `oictl` with no arguments
- **THEN** the CLI exits with status 0 and prints top-level usage

#### Scenario: Unknown command fails predictably
- **WHEN** the user runs an unknown command
- **THEN** the CLI exits non-zero and prints the unknown command plus relevant usage to stderr

### Requirement: Command-specific flag validation
The CLI SHALL reject unknown options and options unsupported by the selected action before discovery or mutation. Unsupported `--dry-run` SHALL fail even when supplied with a false value. Boolean command flags and scalar boolean query options (`--share`, `--content`, `--process`, `--process-in-background`, `--include-content`, and `--archived`) SHALL accept exact `true` or `false` values only; malformed values SHALL fail locally.

#### Scenario: Unsupported safety intent is rejected
- **WHEN** the user runs `oictl users delete user-1 --yes --dry-run`
- **THEN** the CLI exits non-zero without sending any request and names the unsupported flag

#### Scenario: Malformed boolean query value is rejected locally
- **WHEN** the user supplies a value other than exact `true` or `false` to a boolean flag or scalar boolean query option such as `--process yes` or `--archived 1`
- **THEN** the CLI exits non-zero before contacting Open WebUI and reports that the option requires `true` or `false`

### Requirement: Target resolution
The CLI SHALL resolve the Open WebUI base URL from `--base-url` first, `OPEN_WEBUI_URL` second, and the selected named profile's `base_url` third. The CLI SHALL resolve the bearer token from `--token` first, `OPEN_WEBUI_API_KEY` second, and the selected named profile's `token` third.

#### Scenario: Explicit target overrides profile
- **WHEN** a command is run with `--base-url` and `--token` while a profile is selected
- **THEN** the request uses the explicit base URL and token values

#### Scenario: Missing target is rejected
- **WHEN** a command that requires Open WebUI access has no resolvable base URL
- **THEN** the CLI exits non-zero and explains how to provide a base URL

### Requirement: Profile storage
The CLI SHALL support named profiles containing at least a base URL and optional bearer or SCIM tokens, stored under the user's configuration directory with restrictive `0600` permissions when secrets are present.

#### Scenario: Profile is used for API command
- **WHEN** the user runs an API command with `--profile prod`
- **THEN** the CLI loads the `prod` profile and uses its target configuration for the request

#### Scenario: Token is not exposed
- **WHEN** the CLI prints profile information or an error
- **THEN** stored bearer and SCIM token values are not printed in full

### Requirement: Authenticated HTTP requests
The CLI SHALL send HTTP requests to the resolved Open WebUI base URL, include bearer authentication when a token is available, enforce a timeout, and support JSON, multipart, and raw response bodies.

#### Scenario: Bearer token is sent
- **WHEN** a token is resolved for an API command
- **THEN** the CLI sends an `Authorization: Bearer <token>` header

#### Scenario: Server error is surfaced
- **WHEN** Open WebUI returns a non-2xx response
- **THEN** the CLI exits non-zero, prints the canonical HTTP status and sanitized JSON error body (or `<redacted non-JSON response body>` when the error body is non-JSON or truncated), and sanitizes any response read or close failure causes without leaking credentials

### Requirement: Structured input
The CLI SHALL allow complex request bodies to be supplied as inline JSON with `--data` or from a file or stdin with `--file` (`--file -` reads stdin for API request bodies).

#### Scenario: JSON file input is submitted
- **WHEN** the user runs a mutation command with `--file payload.json`
- **THEN** the CLI reads the file as JSON and submits it as the request body

### Requirement: Output formats
The CLI SHALL accept exact `--output` values `json` or `table` (rejecting other values locally), SHALL support `--output json` for all structured responses, and can provide compact table output for list-style responses using native endpoint response formats.

#### Scenario: JSON output is requested
- **WHEN** a command returns structured data and the user passes `--output json`
- **THEN** the CLI prints valid JSON representing the response

#### Scenario: Raw output is written
- **WHEN** a content or export command is run with `--out path`
- **THEN** the CLI writes the raw response body to the specified path and does not table-format it

### Requirement: Help output indentation is consistent
The CLI SHALL render help text across all command families with consistent space-based indentation and without tab-indented usage or flag rows.

#### Scenario: Command family help uses aligned rows
- **WHEN** the user runs `oictl <family> --help`
- **THEN** the help output exits with status 0
- **AND** usage, command, and example rows use consistent space-based indentation within each section

### Requirement: JSON input shape is discoverable from each consuming command
The CLI SHALL provide command-specific input documentation through `--help` for every implemented command that consumes user-supplied JSON. Coverage SHALL include required and optional bodies, JSON-valued options, JSON/YAML manifest inputs, and nested actions. Documentation SHALL describe the exact canonical document accepted by the CLI. Family help SHALL point users to action-level `--help`.

#### Scenario: User discovers a creation document
- **WHEN** the user runs `oictl users create --help`
- **THEN** the help describes a JSON object with required string fields `name`, `email`, and `password`, optional nullable string fields `role` and `profile_image_url`, and their server defaults `"pending"` and `"/user.png"`
- **AND** it contains a valid example document and the supported `--data`/`--file` input syntax

#### Scenario: Optional and ancillary JSON are covered
- **WHEN** the user requests help for a command with an optional JSON body or an ancillary JSON option such as `files upload --metadata`
- **THEN** its help identifies that input's expected shape and whether it is optional
- **AND** ancillary metadata is distinguished from the uploaded file contents

#### Scenario: Local manifest documents are covered
- **WHEN** the user requests help for `manifests diff`, `manifests apply`, or `manifests sync`
- **THEN** the help describes the manifest envelope, `.json`/`.yaml` file loading, and supported kind-specific `spec` structures, required fields, and conditional creation/update semantics

### Requirement: Input references describe fixed and variable structure accurately
For a fixed contract, input help SHALL identify root types, field names and types, requiredness, nullability, server defaults, constraints, and nested structure. Omission semantics for update, import, sync, and replacement operations SHALL be described where they affect the supplied document. Known fields SHALL not be hidden behind generic labels. Each supported input shape SHALL have a compact valid JSON example; free-form parts SHALL be labeled illustrative.

For runtime-defined inputs, help SHALL describe the known envelope and variable portions and identify their owner. Where a command exposes the resource's schema, help SHALL show that command without executing it. Generic passthrough help SHALL explain that the selected method/path or provider endpoint determines the body contract. Help SHALL distinguish deployment-specific extensions from standard Open WebUI endpoints and SHALL not introduce client-side coercion or defaulting.

#### Scenario: Valve fields depend on the selected resource
- **WHEN** the user requests help for `tools valves update` or `functions valves user update`
- **THEN** the help describes a valve-values object whose keys and value types are defined by that tool or function
- **AND** it shows the matching `valves spec` or `valves user spec` invocation with an ID placeholder

#### Scenario: Passthrough has no fixed resource schema
- **WHEN** the user requests help for `api` or a provider `request` action
- **THEN** the help describes the supported body sources and endpoint-owned body shape
- **AND** any example names the method and path it illustrates without implying it fits all endpoints

### Requirement: Help remains concise reference documentation
The CLI SHALL present help using consistent space-based formatting and neutral descriptions of supported inputs. Help SHALL focus on purpose, syntax, arguments, options, fields, constraints, defaults, omission semantics, and examples. Rendered help SHALL omit operational advice, source footers, upstream commit hashes, Python module paths, class/function locators, and internal backend routes the operator does not supply. Necessary API method/path examples for passthrough commands and operator-facing schema-inspection commands SHALL remain available.

#### Scenario: Secret-bearing input is described neutrally
- **WHEN** the user views `oictl users create --help`
- **THEN** it documents the password field and supported input sources
- **AND** it contains no unsolicited shell-history warning or input-source recommendation

#### Scenario: Input help omits internal source metadata
- **WHEN** the user views help for any command
- **THEN** the output contains usage and input details without source footers, commit hashes, or Python module references

### Requirement: Informational help covers the complete supported command tree
The CLI SHALL recognize standalone `--help` on every supported command and intermediate group, whether or not it consumes JSON. Leaf help SHALL describe the selected action, usage, required positional arguments, relevant options, and JSON input reference where applicable. Group help SHALL list its supported child actions and show how to request their help. Both forms SHALL work with selectors omitted or supplied in their normal command positions, print to stdout, and exit zero.

#### Scenario: Non-JSON leaf help is useful
- **WHEN** the user runs `oictl users get --help` or `oictl users get user-a --help`
- **THEN** the CLI shows the get-user action's usage including its user-ID argument and relevant options
- **AND** it exits zero without executing the lookup

#### Scenario: Intermediate group help lists local actions
- **WHEN** the user runs `oictl config terminal-servers --help` or `oictl channels messages --help`
- **THEN** the CLI shows the selected group's children and local usage without requiring a deeper action or selectors

#### Scenario: Unknown command is not successful informational discovery
- **WHEN** a `--help` request contains an unsupported command or subcommand
- **THEN** the CLI exits non-zero with the unknown command identified and the nearest supported usage
- **AND** it performs no operation

### Requirement: Top-level version flag prints build version
The CLI SHALL handle top-level `--version` by writing the version line to stdout and exiting zero without requiring an option value or connection configuration. Version recognition SHALL occur only in the top-level informational position, not inside arbitrary argument values.

#### Scenario: Version flag works offline
- **WHEN** the user runs `oictl --version`
- **THEN** the CLI prints `oictl <version>` to stdout and exits zero without resolving configuration, contacting a server, or writing an output file

### Requirement: Informational requests respect argument boundaries and remain inert
Recognized `--help` and `--version` requests SHALL run before operation admission, target/profile resolution, file/directory reads, stdin consumption, output-file creation, or network access. Option values occupying a scalar flag's value position SHALL remain data even if they spell `--help` or `--version`. Boolean flags such as `tools export --manifest` SHALL not consume a following `--help` flag as a value.

#### Scenario: Boolean flag does not consume following help flag
- **WHEN** the user runs `oictl tools export --manifest --help`
- **THEN** the CLI treats `--manifest` as a boolean flag and prints inert export help

#### Scenario: Scalar flag consumes help-looking value as data
- **WHEN** the user runs `oictl users create --data --help`
- **THEN** `--help` remains the `--data` value rather than triggering help
- **AND** a terminal `oictl users create --data` exits non-zero as a missing-value error

#### Scenario: Local mutation help leaves local state unchanged
- **WHEN** the user runs `oictl profiles delete example --help`
- **THEN** help is printed without reading, changing, or deleting stored profiles

#### Scenario: Destructive remote help performs no request
- **WHEN** the user requests `--help` for a delete or sync action without `--yes`, with nonexistent input paths, or with `--out`
- **THEN** the CLI prints help without opening inputs, consuming stdin, writing `--out`, or contacting Open WebUI

### Requirement: Option errors explain the actual invocation defect
For an ordinary invocation, the CLI SHALL distinguish a known value-bearing option missing its value from an unknown option and an option unsupported by the selected action. All three SHALL exit non-zero, identify the offending option without echoing secret values, and give relevant usage or a directly usable `--help` invocation.

#### Scenario: Missing value reports error with context
- **WHEN** the user runs `oictl --profile` or `oictl users create --data`
- **THEN** the CLI reports the missing value, exits non-zero, and prints relevant usage without sending a request or mutating local state

#### Scenario: Unknown option is classified before value arity
- **WHEN** the user appends an unknown option such as `--unknown-option` to a supported action, with or without a following value
- **THEN** the CLI reports an unknown option and relevant help rather than reporting that the option requires a value

#### Scenario: Known but unsupported option is rejected accurately
- **WHEN** the user supplies `--data` to `users list`, or `--dry-run` to `users delete`
- **THEN** the CLI reports that the option is unsupported by the selected action and exits non-zero before any request
- **AND** a supplied false boolean does not bypass the unsupported-option check
