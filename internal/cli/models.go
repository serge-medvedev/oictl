package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

func (a *App) runModels(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.out, "Usage: oictl models <list|base|base-tags|tags|get|create|update|toggle|access-update|delete|delete-all|import|export|sync>")
		return 0
	}
	action, pos := args[0], args[1:]
	switch action {
	case "list", "base", "base-tags", "tags", "create", "import", "sync", "delete-all", "export":
		if err := requireArgs(pos, 0, "oictl models "+action); err != nil {
			return a.failRequest(err)
		}
	}
	switch action {
	case "list":
		query := map[string]string{"query": flags.values["query"], "view_option": flags.values["view-option"], "tag": flags.values["tag"], "order_by": flags.values["order-by"], "direction": flags.values["direction"], "page": flags.values["page"]}
		return a.execute(ctx, opts, requestSpec{path: appendQuery("/api/v1/models/list", query), authRequired: true})
	case "base":
		return a.execute(ctx, opts, requestSpec{path: appendQuery("/api/v1/models/base", map[string]string{"tag": flags.values["tag"]}), authRequired: true})
	case "base-tags", "tags", "export":
		paths := map[string]string{"base-tags": "/api/v1/models/base/tags", "tags": "/api/v1/models/tags", "export": "/api/v1/models/export"}
		return a.execute(ctx, opts, requestSpec{path: paths[action], authRequired: true})
	case "get":
		if err := requireArgs(pos, 1, "oictl models get <model-id>"); err != nil {
			return a.failRequest(err)
		}
		return a.execute(ctx, opts, requestSpec{path: appendQuery("/api/v1/models/model", map[string]string{"id": pos[0]}), authRequired: true})
	case "create", "import", "sync":
		body, err := requiredBody(flags, "a model payload is required")
		if err != nil {
			return a.failRequest(err)
		}
		if action != "create" {
			body, err = inventoryBody(body, "models", action == "import" || flags.bools["yes"])
			if err != nil {
				return a.failRequest(err)
			}
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/models/" + action, body: body, authRequired: true})
	case "update", "toggle", "access-update", "delete":
		if err := requireArgs(pos, 1, "oictl models "+action+" <model-id>"); err != nil {
			return a.failRequest(err)
		}
		body, err := requestBody(flags)
		if err != nil {
			return a.failRequest(err)
		}
		if body == nil && (action == "update" || action == "access-update") {
			return a.failRequest(errors.New("a model payload is required"))
		}
		body, err = bodyWithID(body, pos[0])
		if err != nil {
			return a.failRequest(err)
		}
		if action == "delete" {
			return a.deleteModel(ctx, opts, pos[0], body)
		}
		suffix := map[string]string{"update": "update", "toggle": "toggle", "access-update": "access/update"}[action]
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/models/model/" + suffix, body: body, authRequired: true})
	case "delete-all":
		return a.execute(ctx, opts, requestSpec{method: http.MethodDelete, path: "/api/v1/models/delete/all", authRequired: true})
	default:
		return a.failRequest(fmt.Errorf("unknown models command %q", action))
	}
}

func bodyWithID(body io.Reader, id string) (io.Reader, error) {
	if body == nil {
		return jsonBody(map[string]string{"id": id}), nil
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("model payload must be a JSON object: %w", err)
	}
	if object == nil {
		return nil, errors.New("model payload must be a non-null JSON object")
	}
	if raw, supplied := object["id"]; supplied {
		var bodyID string
		if err := json.Unmarshal(raw, &bodyID); err != nil || bodyID != id {
			return nil, errors.New("payload id conflicts with positional model id")
		}
	}
	object["id"], _ = json.Marshal(id)
	return jsonBody(object), nil
}

func (a *App) deleteModel(ctx context.Context, opts globalOptions, id string, body io.Reader) int {
	response, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/models/model/delete", body: body, authRequired: true})
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	var deleted *bool
	if err := json.Unmarshal(response, &deleted); err != nil || deleted == nil {
		return a.failRequest(errors.New("model deletion response must be a boolean"))
	}
	if code := a.writeOutput(opts.outPath, response); code != 0 {
		return code
	}
	if !*deleted {
		return a.failRequest(fmt.Errorf("model %q deletion failed", id))
	}
	return 0
}
