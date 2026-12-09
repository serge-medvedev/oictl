package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTasksConfigGetUsesAuthenticatedTasksConfigEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/tasks/config" || r.Method != http.MethodGet {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-tasks" {
			t.Fatalf("Authorization = %q", got)
		}
		_, _ = io.WriteString(w, `{"TASK_MODEL":"gpt-4.1","TASK_MODEL_EXTERNAL":"gpt-4.1-mini"}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-tasks"})
	if code := app.Run(context.Background(), []string{"tasks", "config", "get"}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if out.String() != `{"TASK_MODEL":"gpt-4.1","TASK_MODEL_EXTERNAL":"gpt-4.1-mini"}` {
		t.Fatalf("stdout = %q", out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errOut.String())
	}
}

func TestTasksConfigSetForwardsJSONFileToUpdateEndpoint(t *testing.T) {
	payload := t.TempDir() + "/tasks-config.json"
	if err := os.WriteFile(payload, []byte(`{"TASK_MODEL":"ops","TASK_MODEL_EXTERNAL":"ops-external"}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/tasks/config/update" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-tasks" {
			t.Fatalf("Authorization = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if string(body) != `{"TASK_MODEL":"ops","TASK_MODEL_EXTERNAL":"ops-external"}` {
			t.Fatalf("body = %q", string(body))
		}
		_, _ = io.WriteString(w, `{"TASK_MODEL":"ops","TASK_MODEL_EXTERNAL":"ops-external","updated":true}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-tasks"})
	if code := app.Run(context.Background(), []string{"tasks", "config", "set", "--file", payload}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"updated":true`) {
		t.Fatalf("stdout = %q", out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errOut.String())
	}
}

func TestTasksConfigInvalidUsage(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"tasks", "unknown"}, want: `unknown command "unknown"`},
		{args: []string{"tasks", "config"}, want: "usage: oictl tasks config"},
		{args: []string{"tasks", "config", "unknown"}, want: `unknown command "unknown"`},
		{args: []string{"tasks", "config", "set"}, want: "a task config payload is required"},
		{args: []string{"tasks", "skills"}, want: "usage: oictl tasks skills attach"},
		{args: []string{"tasks", "skills", "attach"}, want: "usage: oictl tasks skills attach"},
		{args: []string{"tasks", "skills", "remove", "review-helper"}, want: `unknown command "remove"`},
	}
	for _, tt := range tests {
		app, out, errOut := newTestApp(t, nil)
		if code := app.Run(context.Background(), tt.args); code == 0 {
			t.Fatalf("%v exit code = 0, want non-zero", tt.args)
		}
		if out.Len() != 0 {
			t.Fatalf("%v stdout = %q, want empty", tt.args, out.String())
		}
		if !strings.Contains(errOut.String(), tt.want) {
			t.Fatalf("%v stderr missing %q:\n%s", tt.args, tt.want, errOut.String())
		}
	}
}

func TestTasksSkillsAttachUpdatesConfiguredTaskModel(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantModel string
		wantIDs   []string
	}{
		{name: "default model", args: []string{"tasks", "skills", "attach", "skill-review", "skill-ops"}, wantModel: "model-default", wantIDs: []string{"skill-existing", "skill-review", "skill-ops"}},
		{name: "external model", args: []string{"tasks", "skills", "attach", "--external", "skill-review"}, wantModel: "model-external", wantIDs: []string{"skill-existing", "skill-review"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updated := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer sk-tasks" {
					t.Fatalf("Authorization = %q", got)
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/tasks/config":
					_, _ = io.WriteString(w, `{"TASK_MODEL":"model-default","TASK_MODEL_EXTERNAL":"model-external"}`)
				case "GET /api/v1/models/model":
					if got := r.URL.Query().Get("id"); got != tt.wantModel {
						t.Fatalf("model id = %q, want %q", got, tt.wantModel)
					}
					_, _ = io.WriteString(w, `{"id":"`+tt.wantModel+`","base_model_id":"base-model","name":"Task Model","meta":{"description":"keep","skillIds":["skill-existing","skill-review"]},"params":{"temperature":0.2},"is_active":false,"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
				case "GET /api/v1/skills/id/skill-review":
					_, _ = io.WriteString(w, `{"id":"skill-review","name":"review-helper"}`)
				case "GET /api/v1/skills/id/skill-ops":
					_, _ = io.WriteString(w, `{"id":"skill-ops","name":"Ops Helper"}`)
				case "POST /api/v1/models/model/update":
					updated = true
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatalf("decode update: %v", err)
					}
					if payload["id"] != tt.wantModel || payload["name"] != "Task Model" || payload["base_model_id"] != "base-model" || payload["is_active"] != false {
						t.Fatalf("payload did not preserve model fields: %#v", payload)
					}
					meta, ok := payload["meta"].(map[string]any)
					if !ok || meta["description"] != "keep" {
						t.Fatalf("payload meta = %#v", payload["meta"])
					}
					gotIDs, ok := meta["skillIds"].([]any)
					if !ok || len(gotIDs) != len(tt.wantIDs) {
						t.Fatalf("skillIds = %#v, want %#v", meta["skillIds"], tt.wantIDs)
					}
					for i, want := range tt.wantIDs {
						if gotIDs[i] != want {
							t.Fatalf("skillIds[%d] = %#v, want %q in %#v", i, gotIDs[i], want, gotIDs)
						}
					}
					params, ok := payload["params"].(map[string]any)
					if !ok || params["temperature"] != 0.2 {
						t.Fatalf("payload params = %#v", payload["params"])
					}
					_, _ = io.WriteString(w, `{"id":"`+tt.wantModel+`","updated":true}`)
				default:
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
				}
			}))
			defer server.Close()

			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-tasks"})
			if code := app.Run(context.Background(), tt.args); code != 0 {
				t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
			}
			if !updated {
				t.Fatal("model update was not submitted")
			}
			if !strings.Contains(out.String(), `"updated":true`) {
				t.Fatalf("stdout = %q", out.String())
			}
			if errOut.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", errOut.String())
			}
		})
	}
}

func TestTasksSkillsAttachValidationFailsBeforeMutation(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		config      string
		modelStatus int
		model       string
		skillStatus int
		skill       string
		wantError   string
	}{
		{name: "blank skill id", args: []string{"tasks", "skills", "attach", "   "}, wantError: "skill id must not be empty"},
		{name: "missing task model config", args: []string{"tasks", "skills", "attach", "skill-a"}, config: `{"TASK_MODEL":""}`, wantError: "task config TASK_MODEL is empty"},
		{name: "model forbidden propagates http error", args: []string{"tasks", "skills", "attach", "skill-a"}, config: `{"TASK_MODEL":"model-a"}`, modelStatus: http.StatusForbidden, model: `{"detail":"admin required"}`, wantError: "403 Forbidden"},
		{name: "missing model", args: []string{"tasks", "skills", "attach", "skill-a"}, config: `{"TASK_MODEL":"model-a"}`, model: `null`, wantError: `task model "model-a" was not found`},
		{name: "model id mismatch", args: []string{"tasks", "skills", "attach", "skill-a"}, config: `{"TASK_MODEL":"model-a"}`, model: `{"id":"other","name":"Task Model","meta":{}}`, wantError: `task model "model-a" response id mismatch`},
		{name: "model missing id", args: []string{"tasks", "skills", "attach", "skill-a"}, config: `{"TASK_MODEL":"model-a"}`, model: `{"name":"Task Model","meta":{}}`, wantError: `task model "model-a" response id mismatch`},
		{name: "model null meta", args: []string{"tasks", "skills", "attach", "skill-a"}, config: `{"TASK_MODEL":"model-a"}`, model: `{"id":"model-a","name":"Task Model","meta":null}`, wantError: `task model "model-a" meta must be an object`},
		{name: "unknown skill id", args: []string{"tasks", "skills", "attach", "missing"}, config: `{"TASK_MODEL":"model-a"}`, model: `{"id":"model-a","name":"Task Model","meta":{"skillIds":[]},"params":{}}`, skillStatus: http.StatusNotFound, skill: `{"detail":"not found"}`, wantError: "404 Not Found"},
		{name: "skill null response", args: []string{"tasks", "skills", "attach", "missing"}, config: `{"TASK_MODEL":"model-a"}`, model: `{"id":"model-a","name":"Task Model","meta":{"skillIds":[]},"params":{}}`, skill: `null`, wantError: `skill "missing" was not found`},
		{name: "skill id mismatch", args: []string{"tasks", "skills", "attach", "skill-a"}, config: `{"TASK_MODEL":"model-a"}`, model: `{"id":"model-a","name":"Task Model","meta":{"skillIds":[]},"params":{}}`, skill: `{"id":"skill-other","name":"Review"}`, wantError: `skill "skill-a" response id mismatch`},
		{name: "malformed skill ids", args: []string{"tasks", "skills", "attach", "skill-b"}, config: `{"TASK_MODEL":"model-a"}`, model: `{"id":"model-a","name":"Task Model","meta":{"skillIds":["skill-a",1]},"params":{}}`, skill: `{"id":"skill-b","name":"Review"}`, wantError: "task model meta.skillIds must be an array of strings"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updated := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/tasks/config":
					if tt.config == "" {
						t.Fatalf("config endpoint should not be called")
					}
					_, _ = io.WriteString(w, tt.config)
				case "GET /api/v1/models/model":
					if tt.model == "" {
						t.Fatalf("model endpoint should not be called")
					}
					if tt.modelStatus != 0 {
						w.WriteHeader(tt.modelStatus)
					}
					_, _ = io.WriteString(w, tt.model)
				case "POST /api/v1/models/model/update":
					updated = true
					_, _ = io.WriteString(w, `{"updated":true}`)
				default:
					if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/skills/id/") {
						if tt.skill == "" {
							t.Fatalf("skill endpoint should not be called")
						}
						if tt.skillStatus != 0 {
							w.WriteHeader(tt.skillStatus)
						}
						_, _ = io.WriteString(w, tt.skill)
						return
					}
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
				}
			}))
			defer server.Close()

			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-tasks"})
			if code := app.Run(context.Background(), tt.args); code == 0 {
				t.Fatalf("exit code = 0, want non-zero")
			}
			if updated {
				t.Fatal("model update was submitted after validation failure")
			}
			if out.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", out.String())
			}
			if !strings.Contains(errOut.String(), tt.wantError) {
				t.Fatalf("stderr missing %q:\n%s", tt.wantError, errOut.String())
			}
		})
	}
}

func TestTaskAttachOutputAndPermissions(t *testing.T) {
	for _, mode := range []string{"file", "short", "error"} {
		t.Run(mode, func(t *testing.T) {
			app, _ := coreTestApp(t, `true`)
			app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				body := `{"id":"model","name":"Model","meta":{},"params":{}}`
				if r.URL.Path == "/api/v1/tasks/config" {
					body = `{"TASK_MODEL":"model"}`
				}
				if r.URL.Path == "/api/v1/skills/id/skill" {
					body = `{"id":"skill","name":"Skill"}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})
			args := []string{"tasks", "skills", "attach", "skill"}
			path := filepath.Join(t.TempDir(), "out.json")
			if mode == "file" {
				if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--out", path)
			} else {
				app.out = failWriter{short: mode == "short"}
			}
			code := app.Run(context.Background(), args)
			if mode != "file" {
				if code == 0 {
					t.Fatal("output failure ignored")
				}
				return
			}
			if code != 0 {
				t.Fatalf("code=%d", code)
			}
			assertPOSIXPrivateFileMode(t, path)
			body, err := os.ReadFile(path)
			if err != nil || !json.Valid(body) {
				t.Errorf("readback=%q err=%v", body, err)
			}
		})
	}
}

func TestTaskSkillIDDeduplicationAndParamsPreservation(t *testing.T) {
	skillGets := 0
	posts := 0
	app, _ := coreTestApp(t, `true`)
	app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{}`
		switch r.URL.Path {
		case "/api/v1/tasks/config":
			body = `{"TASK_MODEL":"model"}`
		case "/api/v1/models/model":
			body = `{"id":"model","name":"Model","meta":{},"params":null}`
		case "/api/v1/skills/id/skill-a":
			skillGets++
			body = `{"id":"skill-a","name":"Skill A"}`
		case "/api/v1/models/model/update":
			posts++
			var model map[string]any
			if err := json.NewDecoder(r.Body).Decode(&model); err != nil {
				t.Fatal(err)
			}
			if params, present := model["params"]; !present || params != nil {
				t.Errorf("params coerced or dropped: present=%t value=%#v", present, params)
			}
			ids := model["meta"].(map[string]any)["skillIds"].([]any)
			if len(ids) != 1 || ids[0] != "skill-a" {
				t.Errorf("attached=%v want=[skill-a]", ids)
			}
		default:
			t.Errorf("unexpected path=%s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	if code := app.Run(context.Background(), []string{"tasks", "skills", "attach", "skill-a", "skill-a"}); code != 0 || skillGets != 1 || posts != 1 {
		t.Fatalf("code=%d skillGets=%d posts=%d", code, skillGets, posts)
	}
}
