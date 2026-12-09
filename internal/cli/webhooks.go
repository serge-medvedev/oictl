package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

func (a *App) runWebhooks(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		a.printWebhooksHelp(a.out)
		return 0
	}
	subdomain := args[0]
	pos := args[1:]
	format := outputFormat(opts, "table")
	switch subdomain {
	case "channels":
		return a.runWebhookChannels(ctx, opts, flags, pos, format)
	case "events":
		return a.runWebhookEvents(ctx, opts, flags, pos, format)
	}
	fmt.Fprintf(a.err, "unknown webhooks command %q\n\n", subdomain)
	a.printWebhooksHelp(a.err)
	return 1
}

func (a *App) printWebhooksHelp(w io.Writer) {
	fmt.Fprint(w, `Manage Open WebUI channel incoming webhooks and global event webhooks.

Usage:
  oictl webhooks channels <list|get|create|ensure|update|delete|url> <channel-id> [webhook-id]
  oictl webhooks events <catalog|list|get|create|update|enable|disable|delete> [webhook-id]

Channel Commands:
  channels list <channel-id>                              List incoming webhooks with token values redacted
  channels get <channel-id> <webhook-id>                  Get incoming webhook metadata with token values redacted
  channels create <channel-id> (--data JSON | --file path | --file -)
  channels ensure <channel-id> --name name [--data JSON | --file path | --file -] [--show-url | --out path | --verify-url [--expected-url URL | --expected-url-env NAME]]
  channels update <channel-id> <webhook-id> (--data JSON | --file path | --file -)
  channels delete <channel-id> <webhook-id> --yes          Delete an incoming webhook
  channels url <channel-id> <webhook-id> (--show-url | --out path)

Event Commands:
  events catalog                                           List event catalog entries
  events list                                              List event webhooks with destination URLs redacted
  events get <webhook-id>                                  Get event webhook metadata with destination URLs redacted
  events create (--data JSON | --file path | --file -)      Create an event webhook
  events update <webhook-id> (--data JSON | --file path | --file -)
  events enable <webhook-id>                               Enable an event webhook while preserving other fields
  events disable <webhook-id>                              Disable an event webhook while preserving other fields
  events delete <webhook-id> --yes                         Delete an event webhook

Channel create and update require explicit JSON payloads. Channel ensure uses --name strictly as the lookup selector and consumes explicit creation JSON only when no matching webhook exists.
JSON output is the complete server response and may include webhook tokens or destination URLs. Table output redacts these values by default. The channels url and channels ensure URL options reveal, write, or verify the full incoming webhook URL.
`)
}

func (a *App) runWebhookChannels(ctx context.Context, opts globalOptions, flags commandFlags, args []string, format string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.err, "usage: oictl webhooks channels <list|get|create|ensure|update|delete|url> <channel-id> [webhook-id]")
		return 1
	}
	action := args[0]
	channelPath := func(channelID string) string {
		return "/api/v1/channels/" + url.PathEscape(channelID) + "/webhooks"
	}
	webhookPath := func(channelID, webhookID, suffix string) string {
		return channelPath(channelID) + "/" + url.PathEscape(webhookID) + suffix
	}
	simple := func(method, path string, body io.Reader) int {
		return a.executeWebhookStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format)
	}
	switch action {
	case "list":
		if err := requireArgs(args[1:], 1, "oictl webhooks channels list <channel-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, channelPath(args[1]), nil)
	case "get":
		if err := requireArgs(args[1:], 2, "oictl webhooks channels get <channel-id> <webhook-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.getListedWebhook(ctx, opts, channelPath(args[1]), args[2], format)
	case "create":
		if err := requireArgs(args[1:], 1, "oictl webhooks channels create <channel-id> (--data JSON | --file path | --file -)"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, _, err := channelWebhookCreateBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, channelPath(args[1])+"/create", body)
	case "ensure":
		if err := requireArgs(args[1:], 1, "oictl webhooks channels ensure <channel-id> --name name [--data JSON | --file path | --file -] [--show-url | --out path | --verify-url [--expected-url URL | --expected-url-env NAME]]"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		name := strings.TrimSpace(flags.values["name"])
		if name == "" {
			fmt.Fprintln(a.err, "--name is required")
			return 1
		}
		if !utf8.ValidString(name) {
			fmt.Fprintln(a.err, "webhook name must be valid UTF-8")
			return 1
		}
		return a.ensureChannelWebhook(ctx, opts, flags, channelPath(args[1]), args[1], format)
	case "update":
		if err := requireArgs(args[1:], 2, "oictl webhooks channels update <channel-id> <webhook-id> (--data JSON | --file path | --file -)"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a channel webhook payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, webhookPath(args[1], args[2], "/update"), body)
	case "delete":
		if err := requireArgs(args[1:], 2, "oictl webhooks channels delete <channel-id> <webhook-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodDelete, webhookPath(args[1], args[2], "/delete"), nil)
	case "url":
		if err := requireArgs(args[1:], 2, "oictl webhooks channels url <channel-id> <webhook-id> (--show-url | --out path)"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.revealChannelWebhookURL(ctx, opts, flags, channelPath(args[1]), args[2])
	}
	fmt.Fprintf(a.err, "unknown webhooks channels command %q\n", action)
	return 1
}

func channelWebhookCreateBody(flags commandFlags) (io.Reader, string, error) {
	body, err := requiredBody(flags, "a channel webhook payload is required")
	if err != nil {
		return nil, "", err
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, "", err
	}
	if !utf8.Valid(data) {
		return nil, "", errors.New("channel webhook payload must be valid UTF-8")
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, "", errors.New("channel webhook payload must be a JSON object with a name")
	}
	name, ok := payload["name"].(string)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return nil, "", errors.New("a non-empty webhook name is required")
	}
	return bytes.NewReader(data), name, nil
}

func (a *App) ensureChannelWebhook(ctx context.Context, opts globalOptions, flags commandFlags, listPath string, channelID string, format string) int {
	outPath := strings.TrimSpace(opts.outPath)
	expectedURL, hasExpectedURL := flags.values["expected-url"]
	expectedURLEnvName, hasExpectedURLEnv := flags.values["expected-url-env"]
	if hasExpectedURL && hasExpectedURLEnv {
		fmt.Fprintln(a.err, "use only one of --expected-url or --expected-url-env")
		return 1
	}
	if hasExpectedURLEnv {
		expectedURLEnvName = strings.TrimSpace(expectedURLEnvName)
		if expectedURLEnvName == "" {
			fmt.Fprintln(a.err, "--expected-url-env requires a non-empty environment variable name")
			return 1
		}
		expectedURL = a.getenv(expectedURLEnvName)
		if strings.TrimSpace(expectedURL) == "" {
			fmt.Fprintf(a.err, "expected URL environment variable %s is required and must be non-empty\n", expectedURLEnvName)
			return 1
		}
	}
	verifyURL := flags.bools["verify-url"] || hasExpectedURL || hasExpectedURLEnv
	urlModes := 0
	if flags.bools["show-url"] {
		urlModes++
	}
	if outPath != "" {
		urlModes++
	}
	if verifyURL {
		urlModes++
	}
	if urlModes > 1 {
		fmt.Fprintln(a.err, "use only one of --show-url, --out, or --verify-url/expected URL comparison")
		return 1
	}

	webhook, raw, err := a.ensureChannelWebhookByName(ctx, opts, flags, listPath, channelID)
	if err != nil {
		return a.failRequest(err, opts.token)
	}

	if urlModes == 0 {
		if raw != nil {
			return a.writeWebhookStructured(opts, raw, format)
		}
		return a.writeWebhookValue(opts, webhook, format, false)
	}
	if webhook == nil {
		if err := json.Unmarshal(raw, &webhook); err != nil {
			return a.failRequest(fmt.Errorf("decode webhook response: %w", err), opts.token)
		}
	}
	webhookURL, webhookID, err := a.channelWebhookURL(opts, webhook)
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	if verifyURL {
		if hasExpectedURL || hasExpectedURLEnv {
			if webhookURL != expectedURL {
				fmt.Fprintln(a.err, "ensured webhook URL did not match expected URL")
				return 1
			}
			return a.writeOutput("", []byte(fmt.Sprintf("Webhook URL matched expected URL for channel webhook %s\n", webhookID)))
		}
		return a.writeOutput("", []byte(fmt.Sprintf("Webhook URL verified for channel webhook %s\n", webhookID)))
	}
	if outPath != "" {
		if code := a.writeOutput(opts.outPath, []byte(webhookURL+"\n")); code != 0 {
			return code
		}
		if opts.output != "" {
			return a.writeWebhookValue(globalOptions{}, webhook, format, true)
		}
		return 0
	}
	return a.writeOutput("", []byte(webhookURL+"\n"))
}

func (a *App) ensureChannelWebhookByName(ctx context.Context, opts globalOptions, flags commandFlags, listPath string, channelID string) (map[string]any, []byte, error) {
	name := strings.TrimSpace(flags.values["name"])
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: listPath, authRequired: true})
	if err != nil {
		return nil, nil, err
	}
	webhooks, err := decodeWebhookList(body)
	if err != nil {
		return nil, nil, err
	}
	matches := make([]map[string]any, 0, 1)
	for _, webhook := range webhooks {
		if webhookStringField(webhook, "name") == name {
			matches = append(matches, webhook)
		}
	}
	if len(matches) > 1 {
		return nil, nil, fmt.Errorf("channel webhook name %q is ambiguous in channel %q (%d matches)", name, channelID, len(matches))
	}
	if len(matches) == 1 {
		return matches[0], nil, nil
	}
	// The explicit body is intentionally read only when creation is needed.
	// Reject a different lookup identity rather than rewriting literal input.
	createBody, createName, err := channelWebhookCreateBody(flags)
	if err != nil {
		return nil, nil, err
	}
	if createName != name {
		return nil, nil, errors.New("webhook create-body name must match --name lookup identity")
	}
	created, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: listPath + "/create", body: createBody, authRequired: true})
	if err != nil {
		return nil, nil, err
	}
	return nil, created, nil
}

func (a *App) revealChannelWebhookURL(ctx context.Context, opts globalOptions, flags commandFlags, listPath string, webhookID string) int {
	outPath := strings.TrimSpace(opts.outPath)
	if flags.bools["show-url"] && outPath != "" {
		fmt.Fprintln(a.err, "use only one of --show-url or --out")
		return 1
	}
	if !flags.bools["show-url"] && outPath == "" {
		fmt.Fprintln(a.err, "revealing a channel webhook URL requires --show-url or --out")
		return 1
	}
	webhook, err := a.fetchListedWebhook(ctx, opts, listPath, webhookID)
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	webhookURL, _, err := a.channelWebhookURL(opts, webhook)
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	return a.writeOutput(opts.outPath, []byte(webhookURL+"\n"))
}

func (a *App) channelWebhookURL(opts globalOptions, webhook map[string]any) (string, string, error) {
	webhookID := webhookStringField(webhook, "id")
	token := webhookStringField(webhook, "token")
	if webhookID == "" || token == "" {
		return "", "", errors.New("webhook response did not include an id and token")
	}
	target, err := a.resolveTarget(opts, true)
	if err != nil {
		return "", "", err
	}
	webhookURL, err := joinURL(target.baseURL, "/api/v1/channels/webhooks/"+url.PathEscape(webhookID)+"/"+url.PathEscape(token))
	if err != nil {
		return "", "", err
	}
	return webhookURL, webhookID, nil
}

func webhookStringField(object map[string]any, key string) string {
	if value, ok := object[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func (a *App) runWebhookEvents(ctx context.Context, opts globalOptions, flags commandFlags, args []string, format string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.err, "usage: oictl webhooks events <catalog|list|get|create|update|enable|disable|delete> [webhook-id]")
		return 1
	}
	action := args[0]
	webhookPath := func(id string) string {
		return "/api/events/webhooks/" + url.PathEscape(id)
	}
	simple := func(method, path string, body io.Reader) int {
		return a.executeWebhookStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format)
	}
	switch action {
	case "catalog":
		if err := requireArgs(args[1:], 0, "oictl webhooks events catalog"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, "/api/events", nil)
	case "list":
		if err := requireArgs(args[1:], 0, "oictl webhooks events list"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, "/api/events/webhooks", nil)
	case "get":
		if err := requireArgs(args[1:], 1, "oictl webhooks events get <webhook-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.getListedWebhook(ctx, opts, "/api/events/webhooks", args[1], format)
	case "create":
		if err := requireArgs(args[1:], 0, "oictl webhooks events create (--data JSON | --file path | --file -)"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "an event webhook payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/events/webhooks", body)
	case "update":
		if err := requireArgs(args[1:], 1, "oictl webhooks events update <webhook-id> (--data JSON | --file path | --file -)"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "an event webhook payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPut, webhookPath(args[1]), body)
	case "enable", "disable":
		if err := requireArgs(args[1:], 1, "oictl webhooks events "+action+" <webhook-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.setEventWebhookEnabled(ctx, opts, args[1], action == "enable", format)
	case "delete":
		if err := requireArgs(args[1:], 1, "oictl webhooks events delete <webhook-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodDelete, webhookPath(args[1]), nil)
	}
	fmt.Fprintf(a.err, "unknown webhooks events command %q\n", action)
	return 1
}

func (a *App) setEventWebhookEnabled(ctx context.Context, opts globalOptions, webhookID string, enabled bool, format string) int {
	path := "/api/events/webhooks/" + url.PathEscape(webhookID)
	payload, err := a.fetchListedWebhook(ctx, opts, "/api/events/webhooks", webhookID)
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	payload["enabled"] = enabled
	return a.executeWebhookStructured(ctx, opts, requestSpec{method: http.MethodPut, path: path, body: jsonBody(payload), authRequired: true}, format)
}

func (a *App) executeWebhookStructured(ctx context.Context, opts globalOptions, spec requestSpec, format string) int {
	body, err := a.doRequest(ctx, opts, spec)
	if err != nil {
		return a.failRequest(err, opts.token, spec.bearerToken)
	}
	return a.writeWebhookStructured(opts, body, format)
}

func (a *App) getListedWebhook(ctx context.Context, opts globalOptions, listPath string, webhookID string, format string) int {
	webhook, err := a.fetchListedWebhook(ctx, opts, listPath, webhookID)
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	return a.writeWebhookValue(opts, webhook, format, false)
}

func (a *App) fetchListedWebhook(ctx context.Context, opts globalOptions, listPath string, webhookID string) (map[string]any, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: listPath, authRequired: true})
	if err != nil {
		return nil, err
	}
	webhooks, err := decodeWebhookList(body)
	if err != nil {
		return nil, err
	}
	for _, webhook := range webhooks {
		if webhookStringField(webhook, "id") == webhookID {
			return webhook, nil
		}
	}
	return nil, fmt.Errorf("webhook %q not found", webhookID)
}

func decodeWebhookList(body []byte) ([]map[string]any, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, errors.New("decode webhook list response: expected JSON array")
	}
	var webhooks []map[string]any
	if err := json.Unmarshal(trimmed, &webhooks); err != nil {
		return nil, fmt.Errorf("decode webhook list response: %w", err)
	}
	for _, webhook := range webhooks {
		if webhook == nil {
			return nil, errors.New("decode webhook list response: entries must be JSON objects")
		}
	}
	return webhooks, nil
}

func (a *App) writeWebhookStructured(opts globalOptions, body []byte, format string) int {
	if strings.TrimSpace(opts.outPath) == "" && format == "table" {
		var decoded any
		if err := json.Unmarshal(body, &decoded); err != nil {
			fmt.Fprintln(a.err, "decode webhook response: expected JSON")
			return 1
		}
		sanitized := sanitizeWebhookValue("", decoded, false)
		if rendered, ok := renderTableValue(sanitized); ok {
			return a.writeOutput("", rendered)
		}
		encoded, err := json.Marshal(sanitized)
		if err != nil {
			fmt.Fprintf(a.err, "encode webhook response: %v\n", err)
			return 1
		}
		return a.writeOutput("", encoded)
	}
	return a.writeOutput(opts.outPath, body)
}

func (a *App) writeWebhookValue(opts globalOptions, value any, format string, omitSecrets bool) int {
	if omitSecrets {
		value = sanitizeWebhookValue("", value, true)
	}
	if strings.TrimSpace(opts.outPath) == "" && format == "table" {
		tableInput := value
		if !omitSecrets {
			tableInput = sanitizeWebhookValue("", value, false)
		}
		if rendered, ok := renderTableValue(tableInput); ok {
			return a.writeOutput("", rendered)
		}
	}
	body, err := json.Marshal(value)
	if err != nil {
		fmt.Fprintf(a.err, "encode webhook response: %v\n", err)
		return 1
	}
	return a.writeOutput(opts.outPath, body)
}

func sanitizeWebhookValue(key string, value any, omitSecrets bool) any {
	switch typed := value.(type) {
	case map[string]any:
		sanitized := make(map[string]any, len(typed))
		for childKey, childValue := range typed {
			if omitSecrets && isWebhookSensitiveKey(childKey) {
				continue
			}
			sanitized[childKey] = sanitizeWebhookValue(childKey, childValue, omitSecrets)
		}
		return sanitized
	case []any:
		sanitized := make([]any, 0, len(typed))
		for _, item := range typed {
			sanitized = append(sanitized, sanitizeWebhookValue("", item, omitSecrets))
		}
		return sanitized
	case string:
		if isWebhookSensitiveKey(key) || strings.Contains(typed, "/api/v1/channels/webhooks/") {
			if omitSecrets {
				return ""
			}
			return "<redacted>"
		}
	}
	return value
}

func isWebhookSensitiveKey(key string) bool {
	switch strings.ToLower(strings.ReplaceAll(key, "-", "_")) {
	case "token", "webhook_token", "webhook_token_hash", "url", "webhook_url", "destination_url", "callback_url", "target_url":
		return true
	}
	return false
}
