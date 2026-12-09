package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// inventoryEndpoints maps each supported inventory path to its paginated
// envelope array key, or "" for unpaged JSON array responses.
var inventoryEndpoints = map[string]string{
	"/api/v1/channels/list":  "",
	"/api/v1/functions/list": "",
	"/api/v1/groups/":        "",
	"/api/v1/models/all":     "",
	"/api/v1/tools/list":     "",
	"/api/v1/knowledge/":     "items",
	"/api/v1/prompts/list":   "items",
	"/api/v1/skills/list":    "items",
	"/api/v1/users/":         "users",
}

// listAllResources reads the complete remote inventory using each endpoint's
// native format before callers resolve identities or prune. Paginated endpoints
// must report a stable total and make forward progress; malformed or partial
// inventories fail closed.
func (a *App) listAllResources(ctx context.Context, opts globalOptions, path string) ([]map[string]any, error) {
	itemsKey, ok := inventoryEndpoints[path]
	if !ok {
		return nil, fmt.Errorf("unsupported inventory endpoint %s", path)
	}
	if itemsKey == "" {
		body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: path, authRequired: true})
		if err != nil {
			return nil, err
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return nil, fmt.Errorf("invalid inventory from %s", path)
		}
		var objects []map[string]any
		if err := json.Unmarshal(trimmed, &objects); err != nil {
			return nil, fmt.Errorf("decode inventory %s: %w", path, err)
		}
		result := make([]map[string]any, 0, len(objects))
		seen := make(map[string]bool, len(objects))
		return appendUniqueInventoryObjects(path, result, seen, objects)
	}

	result := []map[string]any{}
	seen := map[string]bool{}
	expected := -1
	for page := 1; ; page++ {
		requestPath := appendQuery(path, map[string]string{"page": fmt.Sprint(page)})
		body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: requestPath, authRequired: true})
		if err != nil {
			return nil, err
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return nil, fmt.Errorf("invalid inventory from %s", path)
		}
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &envelope); err != nil {
			return nil, fmt.Errorf("decode inventory %s: %w", path, err)
		}
		rawItems, ok := envelope[itemsKey]
		if !ok {
			return nil, fmt.Errorf("decode inventory %s: missing %q array", path, itemsKey)
		}
		trimmedItems := bytes.TrimSpace(rawItems)
		if len(trimmedItems) == 0 || bytes.Equal(trimmedItems, []byte("null")) {
			return nil, fmt.Errorf("decode inventory %s: invalid %q array", path, itemsKey)
		}
		var objects []map[string]any
		if err := json.Unmarshal(trimmedItems, &objects); err != nil {
			return nil, fmt.Errorf("decode inventory %s: %w", path, err)
		}
		rawTotal, ok := envelope["total"]
		if !ok || bytes.Equal(bytes.TrimSpace(rawTotal), []byte("null")) {
			return nil, fmt.Errorf("inventory %s is missing total", path)
		}
		var total int
		if err := json.Unmarshal(rawTotal, &total); err != nil || total < 0 {
			return nil, fmt.Errorf("inventory %s has invalid total", path)
		}
		if expected >= 0 && total != expected {
			return nil, fmt.Errorf("inventory %s total changed during pagination", path)
		}
		expected = total
		before := len(result)
		result, err = appendUniqueInventoryObjects(path, result, seen, objects)
		if err != nil {
			return nil, err
		}
		if len(result) > total {
			return nil, fmt.Errorf("inventory %s exceeds declared total", path)
		}
		if len(result) == total {
			return result, nil
		}
		if len(result) == before {
			return nil, fmt.Errorf("incomplete inventory %s: pagination made no progress (%d of %d)", path, len(result), total)
		}
	}
}

func appendUniqueInventoryObjects(path string, result []map[string]any, seen map[string]bool, objects []map[string]any) ([]map[string]any, error) {
	for _, object := range objects {
		if object == nil {
			return nil, fmt.Errorf("inventory %s entries must be JSON objects", path)
		}
		id, ok := object["id"].(string)
		if !ok || id == "" {
			return nil, fmt.Errorf("inventory %s resource missing id", path)
		}
		if !seen[id] {
			seen[id] = true
			result = append(result, object)
		}
	}
	return result, nil
}
