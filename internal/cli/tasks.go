package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (a *App) runTasks(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage Open WebUI task configuration.

Usage:
  oictl tasks config get
  oictl tasks config set --file tasks-config.json
  oictl tasks skills attach [--external] <skill-id>...

Task model settings are fields in the task config payload; there is no separate task-model resource.
TASK_MODEL maps to task.model.default; TASK_MODEL_EXTERNAL maps to task.model.external.
`)
		return 0
	}
	if args[0] == "skills" {
		return a.runTaskSkills(ctx, opts, flags, args[1:])
	}
	if args[0] != "config" {
		fmt.Fprintf(a.err, "unknown tasks command %q\n", args[0])
		return 1
	}
	pos := args[1:]
	if len(pos) != 1 {
		fmt.Fprintln(a.err, "usage: oictl tasks config <get|set> [--file tasks-config.json]")
		return 1
	}
	switch pos[0] {
	case "get":
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/tasks/config", authRequired: true})
	case "set":
		body, err := requiredBody(flags, "a task config payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/tasks/config/update", body: body, authRequired: true})
	default:
		fmt.Fprintf(a.err, "unknown tasks config operation %q\n", pos[0])
		return 1
	}
}

func (a *App) runTaskSkills(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.err, "usage: oictl tasks skills attach [--external] <skill-id>...")
		return 1
	}
	if args[0] != "attach" {
		fmt.Fprintf(a.err, "unknown tasks skills command %q\n", args[0])
		return 1
	}
	pos := args[1:]
	if len(pos) == 0 {
		fmt.Fprintln(a.err, "usage: oictl tasks skills attach [--external] <skill-id>...")
		return 1
	}
	updated, err := a.attachTaskSkills(ctx, opts, flags, pos)
	if err != nil {
		return a.failRequest(err, opts.token)
	}
	return a.writeOutput(opts.outPath, updated)
}

func (a *App) attachTaskSkills(ctx context.Context, opts globalOptions, flags commandFlags, skillRefs []string) ([]byte, error) {
	skillIDs, err := uniqueTaskSkillIDs(skillRefs)
	if err != nil {
		return nil, err
	}
	configBody, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/tasks/config", authRequired: true})
	if err != nil {
		return nil, err
	}
	config := map[string]any{}
	if err := json.Unmarshal(configBody, &config); err != nil {
		return nil, fmt.Errorf("decode task config: %w", err)
	}
	configKey := "TASK_MODEL"
	if flags.bools["external"] {
		configKey = "TASK_MODEL_EXTERNAL"
	}
	modelID := strings.TrimSpace(stringValue(config[configKey]))
	if modelID == "" {
		return nil, fmt.Errorf("task config %s is empty", configKey)
	}

	model, err := a.fetchTaskModel(ctx, opts, modelID)
	if err != nil {
		return nil, err
	}
	for _, skillID := range skillIDs {
		if err := a.verifyTaskSkillExists(ctx, opts, skillID); err != nil {
			return nil, err
		}
	}
	if err := mergeTaskModelSkillIDs(model, skillIDs); err != nil {
		return nil, err
	}

	updated, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/models/model/update", body: jsonBody(model), authRequired: true})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func uniqueTaskSkillIDs(refs []string) ([]string, error) {
	seen := map[string]bool{}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		id := strings.TrimSpace(ref)
		if id == "" {
			return nil, errors.New("skill id must not be empty")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (a *App) fetchTaskModel(ctx context.Context, opts globalOptions, modelID string) (map[string]any, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: appendQuery("/api/v1/models/model", map[string]string{"id": modelID}), authRequired: true})
	if err != nil {
		return nil, fmt.Errorf("fetch task model %q: %w", modelID, err)
	}
	var model map[string]any
	if err := json.Unmarshal(body, &model); err != nil {
		return nil, fmt.Errorf("decode task model %q: %w", modelID, err)
	}
	if len(model) == 0 {
		return nil, fmt.Errorf("task model %q was not found", modelID)
	}
	if strings.TrimSpace(stringValue(model["id"])) != modelID {
		return nil, fmt.Errorf("task model %q response id mismatch", modelID)
	}
	if strings.TrimSpace(stringValue(model["name"])) == "" {
		return nil, fmt.Errorf("task model %q response missing name", modelID)
	}
	if _, ok := model["meta"].(map[string]any); !ok {
		return nil, fmt.Errorf("task model %q meta must be an object", modelID)
	}
	return model, nil
}

func (a *App) verifyTaskSkillExists(ctx context.Context, opts globalOptions, skillID string) error {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/skills/id/" + url.PathEscape(skillID), authRequired: true})
	if err != nil {
		return fmt.Errorf("fetch skill %q: %w", skillID, err)
	}
	var skill map[string]any
	if err := json.Unmarshal(body, &skill); err != nil {
		return fmt.Errorf("decode skill %q: %w", skillID, err)
	}
	if len(skill) == 0 {
		return fmt.Errorf("skill %q was not found", skillID)
	}
	if strings.TrimSpace(stringValue(skill["id"])) != skillID {
		return fmt.Errorf("skill %q response id mismatch", skillID)
	}
	return nil
}

func mergeTaskModelSkillIDs(model map[string]any, newIDs []string) error {
	meta := model["meta"].(map[string]any)
	existing, err := taskModelSkillIDs(meta["skillIds"])
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	merged := make([]string, 0, len(existing)+len(newIDs))
	for _, id := range existing {
		if !seen[id] {
			seen[id] = true
			merged = append(merged, id)
		}
	}
	for _, id := range newIDs {
		if !seen[id] {
			seen[id] = true
			merged = append(merged, id)
		}
	}
	meta["skillIds"] = merged
	return nil
}

func taskModelSkillIDs(value any) ([]string, error) {
	if value == nil {
		return nil, nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil, errors.New("task model meta.skillIds must be an array of strings")
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		id, ok := item.(string)
		if !ok {
			return nil, errors.New("task model meta.skillIds must be an array of strings")
		}
		ids = append(ids, id)
	}
	return ids, nil
}
