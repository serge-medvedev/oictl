package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Exercise the literal published examples in docs/manifests.md, not a second
// hand-maintained approximation. Required fields follow Open WebUI ToolForm,
// FunctionForm, PromptForm, GroupForm, and ModelForm create declarations.
func TestPublishedManifestExamplesUseOriginalCreateForms(t *testing.T) {
	text, err := os.ReadFile("../../docs/manifests.md")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROMPT_COMMAND", "example-command")
	t.Setenv("TEAM_NAME", "example-team")
	blocks := regexp.MustCompile("(?s)```json\\n(.*?)\\n```").FindAllSubmatch(text, -1)
	handlers := manifestHandlers()
	seen := map[string]int{}
	for _, block := range blocks {
		var identity struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(block[1], &identity) != nil || identity.Kind == "" {
			continue
		}
		if _, supported := handlers[identity.Kind]; !supported {
			continue
		}
		seen[identity.Kind]++
		t.Run(fmt.Sprintf("%s_%d", identity.Kind, seen[identity.Kind]), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "tools"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "tools", "incident_lookup.py"), []byte("class Tools:\n    pass\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "example.json")
			if err := os.WriteFile(path, block[1], 0o600); err != nil {
				t.Fatal(err)
			}
			docs, err := loadManifestDocuments(manifestOptions{files: []string{path}}, handlers)
			if err != nil {
				t.Fatal(err)
			}
			if err := validateManifestPlan(manifestPlan{Actions: []planAction{{Action: "create", Kind: docs[0].Kind, Name: docs[0].Metadata.Name, Desired: &docs[0]}}}); err != nil {
				t.Fatal(err)
			}
			if identity.Kind != "Tool" && identity.Kind != "Function" && identity.Kind != "Prompt" && identity.Kind != "Group" && identity.Kind != "Model" {
				return
			}
			var stored map[string]any
			posts := 0
			app, _, _ := newTestApp(t, nil)
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodPost {
					posts++
					if !strings.HasSuffix(r.URL.Path, "/create") {
						t.Errorf("unexpected mutation %s", r.URL.Path)
					}
					if err := json.NewDecoder(r.Body).Decode(&stored); err != nil {
						t.Error(err)
					}
					var fields []string
					switch identity.Kind {
					case "Prompt":
						fields = []string{"name", "content", "command"}
					case "Group":
						fields = []string{"name", "description"}
					case "Model":
						fields = []string{"id", "name"}
					default:
						fields = []string{"name", "content", "id"}
					}
					for _, field := range fields {
						if value, ok := stored[field].(string); !ok || value == "" {
							t.Errorf("%s create missing required string %s: %#v", identity.Kind, field, stored)
						}
					}
					if identity.Kind == "Tool" || identity.Kind == "Function" || identity.Kind == "Model" {
						if _, ok := stored["meta"].(map[string]any); !ok {
							t.Errorf("missing required meta object: %#v", stored)
						}
					}
					if identity.Kind == "Model" {
						if _, ok := stored["params"].(map[string]any); !ok {
							t.Errorf("missing required params object: %#v", stored)
						}
					}
					if identity.Kind == "Prompt" || identity.Kind == "Group" {
						stored["id"] = "generated-" + strings.ToLower(identity.Kind) + "-id"
					}
					if identity.Kind == "Function" {
						stored["is_active"], stored["is_global"] = false, false
					}
					if _, hasGrants := stored["access_grants"]; hasGrants {
						stored["access_grants"] = []any{}
					}
				}
				body, _ := json.Marshal(stored)
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
			})}
			if _, err := manifestHandlers()[identity.Kind].Create(context.Background(), app, globalOptions{baseURL: "https://webui.example.test", token: "fixture"}, docs[0]); err != nil {
				t.Fatal(err)
			}
			if posts != 1 {
				t.Fatalf("create mutations=%d", posts)
			}
		})
	}
	for kind := range handlers {
		if seen[kind] == 0 {
			t.Fatalf("no published %s examples found", kind)
		}
	}
}
