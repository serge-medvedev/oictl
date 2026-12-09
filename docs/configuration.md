# Connection configuration and profiles

[Project overview and quick start](../README.md) | [Workflow examples](workflows.md) | [Manifest guide](manifests.md) | [API behavior](api.md)

## Connection configuration

`oictl` connects to Open WebUI with an API key or a session JWT. Open WebUI can restrict API key access by account and endpoint. Read the [Open WebUI API key guide](https://docs.openwebui.com/features/authentication-access/api-keys) for server details.

Set the URL and API key in your shell. Then list the models that your account can access:

```sh
export OPEN_WEBUI_URL='https://openwebui.example.com'
export OPEN_WEBUI_API_KEY='YOUR_API_KEY'
oictl models list
```

Replace the example values with your URL and API key. Do not put API keys in shared scripts or shell history. Other users or logs can read them.

`oictl` resolves the base URL in this order:

1. `--base-url`.
2. `OPEN_WEBUI_URL`.
3. The `base_url` field in the selected profile.

`oictl` resolves the bearer token in this order:

1. `--token`.
2. `OPEN_WEBUI_API_KEY`.
3. The `token` field in the selected profile.

`oictl` has no built-in instance URL or credential. Flags override environment values. Environment values override profile values.

## Named profiles

A profile is a saved local connection configuration. Use profiles for repeated access to one or more instances. With the connection variables above set, create and inspect a profile:

```sh
oictl profiles set example --base-url "$OPEN_WEBUI_URL" --token "$OPEN_WEBUI_API_KEY"
oictl --profile example models list
oictl profiles get example
```

`oictl` selects a profile in this order:

1. `--profile`.
2. `OICTL_PROFILE`.
3. `default`.

`oictl` uses a saved `default` profile automatically. Environment variables still override profile values even when you pass `--profile`. If you want the selected profile to supply the connection, unset `OPEN_WEBUI_URL` and `OPEN_WEBUI_API_KEY`.

`oictl` stores each profile at `oictl/profiles/<name>.json` inside the user configuration directory of your operating system. On Linux, that directory is `${XDG_CONFIG_HOME:-$HOME/.config}`. Profile files store credentials in plaintext. `oictl` sets mode `0600` on new and existing profile files before writing. `oictl profiles get` redacts bearer and SCIM tokens.

## Login and logout

Run `oictl auth me` with a session JWT. If you use an API key, Open WebUI can return `403` with the message `A human session is required.`

If your deployment supports email and password sign-in, save your credentials in a protected `login.json` file:

```json
{
  "email": "user@example.com",
  "password": "YOUR_PASSWORD"
}
```

Restrict file permissions before you add real credentials. `auth login` outputs the returned session token. Write that response to a protected file instead of shared terminal logs:

```sh
chmod 600 login.json
oictl --profile example --base-url "$OPEN_WEBUI_URL" auth login --file login.json --save --out session.json
oictl --profile example auth me
```

`--save` stores the returned token in the selected profile. Passing `--profile` also stores the returned token. Login persistence uses the profile selection order described above. An exported `OPEN_WEBUI_API_KEY` still overrides the newly saved token.

Sign out from the server and clear the saved profile token:

```sh
oictl --profile example auth logout
```

After remote logout succeeds, `auth logout` removes the saved bearer token from the selected profile. It does not clear shell environment variables.

## Request input and offline help

Action help works offline without selectors, input files, connection configuration, or a server. Pass `--help` at any command level:

```sh
oictl users create --help
oictl channels messages update --help
oictl tools valves user update --help
oictl files upload --help
oictl manifests apply --help
```

JSON action help lists accepted fields, defaults, replacement rules, and resource-defined keys. Your deployment can expose different fields.

For request-body actions, supply one body source:

- `--data JSON`: literal JSON text.
- `--file PATH`: a body file.

Pass `--file -` to read standard input for API request bodies. Manifest commands differ because `manifests --file -` names a literal file, not standard input. Read the [manifest guide](manifests.md) for manifest file rules.

`oictl` rejects unsupported flags for the selected action before it sends any HTTP request. Boolean flags and scalar boolean query flags accept `true` or `false` only, and invalid values fail locally. `--dry-run` works only on `manifests apply` and `manifests sync`. Other actions reject `--dry-run`.

## Output and sensitive data

Default output formats depend on the command. For example, channels, tools, skills, and manifest plans default to table output. `--output` accepts `json` or `table` only. Pass `--output json` in scripts for structured output. Exports keep their native server formats, such as NDJSON for own chats.

Select table output for terminal inspection, or save an export to a file:

```sh
oictl models list --output table
oictl models export --out models.json
```

JSON output preserves complete server responses and can contain secrets. Export files can contain personal data, source code, or sensitive configuration. `oictl` sets mode `0600` on profile and export files before writing. Keep these files out of version control.

Webhook table output redacts channel webhook tokens, constructed incoming webhook URLs, and event destination URLs. Complete JSON responses do not redact those values. Read [webhook examples](workflows.md#channels-and-webhooks) for explicit URL export.

Non-2xx HTTP diagnostics print the canonical HTTP status and sanitized JSON error bodies. If an error body is non-JSON or truncated, `oictl` replaces it with `<redacted non-JSON response body>` to prevent credential leaks. `oictl` also sanitizes response read and close failure messages. Successful raw response bytes remain unchanged.

Output write failures and profile persistence failures return a nonzero exit status. A `false` result from `models delete` also returns a nonzero exit status.

## Request timeouts

Standard requests have a 30-second deadline that includes reading the response body. Override that deadline with a positive Go duration string:

```sh
oictl --timeout 2m models list
```

Provider requests with `--stream` have no default overall deadline. Pass `--timeout` to bound a streaming request:

```sh
oictl --timeout 2m providers openai request --method POST /chat/completions --file request.json --stream
```

## SCIM credentials

SCIM provisioning uses a dedicated token. `oictl` resolves the SCIM token from `--scim-token`, then `OPEN_WEBUI_SCIM_TOKEN`, then the `scim_token` field in the selected profile. SCIM commands never fall back to the normal Open WebUI bearer token. Native `users` and `groups` commands use the normal bearer token.

```sh
export OPEN_WEBUI_SCIM_TOKEN='YOUR_SCIM_TOKEN'
oictl scim users list --start-index 1 --count 50
```
