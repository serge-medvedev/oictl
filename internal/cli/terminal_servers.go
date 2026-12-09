package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const terminalServersConfigPath = "/api/v1/configs/terminal_servers"
const terminalServerConnectionsKey = "TERMINAL_SERVER_CONNECTIONS"

var errTerminalServerConnectionNotFound = errors.New("not found")

type terminalServerConfig struct {
	raw         map[string]json.RawMessage
	connections []map[string]any
}

func (a *App) runTerminalServerAccessGrants(ctx context.Context, opts globalOptions, args []string, flags commandFlags) int {
	if len(args) < 2 {
		fmt.Fprintln(a.err, "usage: oictl config terminal-servers access-grants <get|diff|set> <connection-id> [--file grants.json]")
		return 1
	}
	action, ref := args[0], args[1]
	if len(args) != 2 {
		fmt.Fprintln(a.err, "unexpected terminal server access-grants argument")
		return 1
	}

	switch action {
	case "get":
		cfg, err := a.fetchTerminalServerConfig(ctx, opts)
		if err != nil {
			return a.failRequest(err, opts.token)
		}
		_, conn, err := lookupTerminalServerConnection(cfg.connections, ref)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		grants, err := terminalServerAccessGrants(conn)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.writeTerminalServerGrantOutput(opts, grants)
	case "diff":
		desired, err := readDesiredAccessGrants(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		cfg, err := a.fetchTerminalServerConfig(ctx, opts)
		if err != nil {
			return a.failRequest(err, opts.token)
		}
		_, conn, err := lookupTerminalServerConnection(cfg.connections, ref)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		current, err := terminalServerAccessGrants(conn)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		added, removed := diffGrants(desired, current)
		return a.writeTerminalServerGrantOutput(opts, map[string]any{"grants_added": added, "grants_removed": removed})
	case "set":
		desired, err := readDesiredAccessGrants(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		cfg, err := a.fetchTerminalServerConfig(ctx, opts)
		if err != nil {
			return a.failRequest(err, opts.token)
		}
		idx, conn, err := lookupTerminalServerConnection(cfg.connections, ref)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := setTerminalServerAccessGrants(conn, desired); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		cfg.connections[idx] = conn
		body, err := cfg.body()
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		response, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: terminalServersConfigPath, body: bytes.NewReader(body), authRequired: true})
		if err != nil {
			return a.failRequest(err, opts.token)
		}
		decoded, err := decodeTerminalServerConfig(response)
		if err != nil {
			fmt.Fprintf(a.err, "decode terminal server config response: %v\n", err)
			return 1
		}
		_, returnedConn, err := lookupTerminalServerConnection(decoded.connections, ref)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		returned, err := terminalServerAccessGrants(returnedConn)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		missing, extra := diffGrants(desired, returned)
		result := map[string]any{"connection": ref, "access_grants": returned}
		if len(missing) > 0 || len(extra) > 0 {
			result["server_grants_missing"] = missing
			result["server_grants_extra"] = extra
		}
		return a.writeTerminalServerGrantOutput(opts, result)
	default:
		fmt.Fprintf(a.err, "unknown terminal server access-grants command %q\n", action)
		return 1
	}
}

func (a *App) fetchTerminalServerConfig(ctx context.Context, opts globalOptions) (*terminalServerConfig, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: terminalServersConfigPath, authRequired: true})
	if err != nil {
		return nil, err
	}
	cfg, err := decodeTerminalServerConfig(body)
	if err != nil {
		return nil, fmt.Errorf("decode terminal server config: %w", err)
	}
	return cfg, nil
}

func decodeTerminalServerConfig(body []byte) (*terminalServerConfig, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, errors.New("terminal server config must be a JSON object")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, err
	}
	value, ok := raw[terminalServerConnectionsKey]
	if !ok {
		return nil, fmt.Errorf("missing %s", terminalServerConnectionsKey)
	}
	trimmedConnections := bytes.TrimSpace(value)
	if len(trimmedConnections) == 0 || bytes.Equal(trimmedConnections, []byte("null")) {
		return nil, fmt.Errorf("%s must be a JSON array", terminalServerConnectionsKey)
	}
	var connections []map[string]any
	if err := json.Unmarshal(trimmedConnections, &connections); err != nil {
		return nil, fmt.Errorf("decode %s: %w", terminalServerConnectionsKey, err)
	}
	for _, conn := range connections {
		if conn == nil {
			return nil, fmt.Errorf("%s entries must be JSON objects", terminalServerConnectionsKey)
		}
	}
	return &terminalServerConfig{raw: raw, connections: connections}, nil
}

func (c *terminalServerConfig) body() ([]byte, error) {
	if c.raw == nil {
		c.raw = map[string]json.RawMessage{}
	}
	connections, err := json.Marshal(c.connections)
	if err != nil {
		return nil, err
	}
	c.raw[terminalServerConnectionsKey] = connections
	return json.Marshal(c.raw)
}

func lookupTerminalServerConnection(connections []map[string]any, ref string) (int, map[string]any, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return -1, nil, fmt.Errorf("terminal server connection %q %w", ref, errTerminalServerConnectionNotFound)
	}
	match := -1
	for i, conn := range connections {
		if stringValue(conn["id"]) != ref {
			continue
		}
		if match != -1 {
			return -1, nil, fmt.Errorf("terminal server connection id %q is ambiguous", ref)
		}
		match = i
	}
	if match == -1 {
		return -1, nil, fmt.Errorf("terminal server connection %q %w", ref, errTerminalServerConnectionNotFound)
	}
	return match, connections[match], nil
}

func readDesiredAccessGrants(flags commandFlags) ([]accessGrant, error) {
	body, err := requestBody(flags)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New("access grant JSON array is required; use --file grants.json or --data JSON")
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	return decodeDesiredAccessGrants(data)
}

func decodeDesiredAccessGrants(data []byte) ([]accessGrant, error) {
	raw, err := decodeSingleJSONValue(data)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, errors.New("desired access grants must be a JSON array, not null")
	}
	if _, ok := raw.([]any); !ok {
		return nil, errors.New("desired access grants must be a JSON array")
	}
	grants, err := decodeStrictAccessGrants(raw)
	if err != nil {
		return nil, err
	}
	return validateAccessGrants(grants, false)
}

func terminalServerAccessGrants(conn map[string]any) ([]accessGrant, error) {
	rawConfig, exists := conn["config"]
	if !exists || rawConfig == nil {
		return []accessGrant{}, nil
	}
	config, ok := rawConfig.(map[string]any)
	if !ok {
		return nil, errors.New("terminal server connection config is not an object")
	}
	grants, err := decodeAccessGrants(config["access_grants"])
	if err != nil {
		return nil, fmt.Errorf("decode terminal server access_grants: %w", err)
	}
	return normalizeAccessGrants(grants), nil
}

func setTerminalServerAccessGrants(conn map[string]any, grants []accessGrant) error {
	config, _ := conn["config"].(map[string]any)
	if config == nil && conn["config"] != nil {
		return errors.New("terminal server connection config is not an object")
	}
	// Callers may have overlaid a manifest's config map. Never insert stored
	// ACLs into that caller-owned map or later comparisons will drift.
	config = copySpec(config)
	config["access_grants"] = grants
	conn["config"] = config
	return nil
}

func (a *App) writeTerminalServerGrantOutput(opts globalOptions, value any) int {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	return a.writeOutput(opts.outPath, body.Bytes())
}
