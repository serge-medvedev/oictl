package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManifestsHelpAndValidation(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{name: "unknown", args: []string{"manifests", "bad"}, wantCode: 1, wantErr: `unknown command "bad"`},
		{name: "missing input", args: []string{"manifests", "diff"}, wantCode: 1, wantErr: "at least one manifest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, _, errOut := newTestApp(t, nil)
			code := app.Run(context.Background(), tt.args)
			if code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d; stderr=%q", code, tt.wantCode, errOut.String())
			}
			if tt.wantErr != "" && !strings.Contains(errOut.String(), tt.wantErr) {
				t.Fatalf("stderr missing %q:\n%s", tt.wantErr, errOut.String())
			}
		})
	}
}

func TestManifestLoadValidation(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, filepath.Join(dir, "b.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"b"},"spec":{"command":"b","content":"hi"}}`)
	writeManifest(t, filepath.Join(dir, "a.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Knowledge","metadata":{"name":"a"},"spec":{"name":"a"},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"},{"principal_type":"user","principal_id":"*","permission":"read"}]}`)

	docs, err := loadManifestDocuments(manifestOptions{directories: []string{dir}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load manifests: %v", err)
	}
	if len(docs) != 2 || docs[0].Metadata.Name != "a" || len(docs[0].AccessGrants) != 1 {
		t.Fatalf("docs = %+v", docs)
	}

	writeManifest(t, filepath.Join(dir, "bad.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Widget","metadata":{"name":"x"},"spec":{}}`)
	if _, err := loadManifestDocuments(manifestOptions{files: []string{filepath.Join(dir, "bad.json")}}, manifestHandlers()); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported kind error = %v", err)
	}
}

func TestManifestYAMLFilesAndDirectoryDiscovery(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "a.json")
	yamlPath := filepath.Join(dir, "b.yaml")
	ymlPath := filepath.Join(dir, "c.yml")
	ignoredPath := filepath.Join(dir, "d.txt")
	writeManifest(t, jsonPath, `{"apiVersion":"oictl.openwebui/v1","kind":"Knowledge","metadata":{"name":"a"},"spec":{"name":"a"}}`)
	writeManifest(t, yamlPath, "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: b\nspec:\n  command: b\n  content: hi\naccess_grants: []\n")
	writeManifest(t, ymlPath, "apiVersion: oictl.openwebui/v1\nkind: Tool\nmetadata:\n  name: c\nspec:\n  name: c\n  content: |\n    class Tools:\n        pass\n")
	writeManifest(t, ignoredPath, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"ignored"},"spec":{"command":"ignored"}}`)

	explicit, err := loadManifestDocuments(manifestOptions{files: []string{yamlPath}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load explicit yaml manifest: %v", err)
	}
	if len(explicit) != 1 || explicit[0].Metadata.Name != "b" || explicit[0].AccessGrants == nil || len(explicit[0].AccessGrants) != 0 {
		t.Fatalf("explicit docs = %+v", explicit)
	}

	docs, err := loadManifestDocuments(manifestOptions{directories: []string{dir}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load manifest directory: %v", err)
	}
	if len(docs) != 2 || docs[0].Metadata.Name != "a" || docs[0].AccessGrants != nil || docs[1].Metadata.Name != "b" || docs[1].AccessGrants == nil {
		t.Fatalf("directory docs = %+v", docs)
	}

	if _, err := loadManifestDocuments(manifestOptions{files: []string{ymlPath}}, manifestHandlers()); err == nil || !strings.Contains(err.Error(), "unsupported extension") {
		t.Fatalf("explicit .yml error = %v", err)
	}

	unknownPath := filepath.Join(dir, "compat.manifest")
	writeManifest(t, unknownPath, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"compat"},"spec":{"command":"compat","content":"hi"}}`)
	if _, err := loadManifestDocuments(manifestOptions{files: []string{unknownPath}}, manifestHandlers()); err == nil || !strings.Contains(err.Error(), "unsupported extension") {
		t.Fatalf("explicit unknown-extension error = %v", err)
	}
}

func TestManifestDirectoryDuplicateDetectionIncludesYAML(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.json")
	second := filepath.Join(dir, "b.yaml")
	writeManifest(t, first, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"dup"},"spec":{"command":"dup","content":"hi"}}`)
	writeManifest(t, second, "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: dup\nspec:\n  command: dup\n  content: hi\n")

	_, err := loadManifestDocuments(manifestOptions{directories: []string{dir}}, manifestHandlers())
	if err == nil || !strings.Contains(err.Error(), "duplicate manifest identity Prompt/dup") || !strings.Contains(err.Error(), first) || !strings.Contains(err.Error(), second) {
		t.Fatalf("duplicate error = %v", err)
	}
}

func TestManifestEnvironmentRenderingAndErrors(t *testing.T) {
	t.Run("render", func(t *testing.T) {
		t.Setenv("OICTL_TEST_COMMAND", "hello")
		t.Setenv("OICTL_TEST_GROUP", "SRE")
		for _, tc := range []struct {
			name, file, body string
		}{
			{
				name: "json",
				file: "prompt.json",
				body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"${OICTL_TEST_COMMAND}"},"spec":{"command":"${OICTL_TEST_COMMAND}","content":"page ${OICTL_TEST_GROUP}"},"access_grants":[{"principal_type":"group","principal_name":"${OICTL_TEST_GROUP}","permission":"read"}]}`,
			},
			{
				name: "yaml",
				file: "prompt.yaml",
				body: "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: ${OICTL_TEST_COMMAND}\nspec:\n  command: ${OICTL_TEST_COMMAND}\n  content: page ${OICTL_TEST_GROUP}\naccess_grants:\n  - principal_type: group\n    principal_name: ${OICTL_TEST_GROUP}\n    permission: read\n",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), tc.file)
				writeManifest(t, path, tc.body)
				docs, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers())
				if err != nil {
					t.Fatalf("load manifest: %v", err)
				}
				if docs[0].Metadata.Name != "hello" || docs[0].Spec["command"] != "hello" || docs[0].Spec["content"] != "page SRE" {
					t.Fatalf("rendered doc = %#v", docs[0])
				}
				if len(docs[0].AccessGrants) != 1 || docs[0].AccessGrants[0].PrincipalName != "SRE" {
					t.Fatalf("rendered grants = %#v", docs[0].AccessGrants)
				}
			})
		}
	})

	t.Run("errors fail before requests", func(t *testing.T) {
		for _, tc := range []struct {
			name, file, body string
			want, reject     []string
		}{
			{
				name: "json missing var",
				file: "prompt.json",
				body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{"command":"${OICTL_MISSING_VALUE}","content":"hi"},"access_grants":[]}`,
				want: []string{"OICTL_MISSING_VALUE"},
			},
			{
				name: "yaml missing var",
				file: "prompt.yaml",
				body: "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: x\nspec:\n  command: ${OICTL_MISSING_VALUE}\n  content: hi\naccess_grants: []\n",
				want: []string{"OICTL_MISSING_VALUE"},
			},
			{
				name:   "json unsupported placeholder",
				file:   "prompt.json",
				body:   `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{"command":"x","content":"${OICTL_TEAM_NAME:-sre}"},"access_grants":[]}`,
				want:   []string{"unsupported environment placeholder", "OICTL_TEAM_NAME:-sre"},
				reject: []string{"references unset environment variable"},
			},
			{
				name:   "yaml unsupported placeholder",
				file:   "prompt.yaml",
				body:   "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: x\nspec:\n  command: x\n  content: ${OICTL_TEAM_NAME:-sre}\naccess_grants: []\n",
				want:   []string{"unsupported environment placeholder", "OICTL_TEAM_NAME:-sre"},
				reject: []string{"references unset environment variable"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), tc.file)
				writeManifest(t, path, tc.body)
				requests := 0
				app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "sk"})
				app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					requests++
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[]`)), Header: make(http.Header)}, nil
				})}
				code := app.Run(context.Background(), []string{"manifests", "diff", "--file", path})
				if code == 0 || requests != 0 {
					t.Fatalf("code=%d requests=%d stderr=%q", code, requests, errOut.String())
				}
				if !strings.Contains(errOut.String(), path) {
					t.Fatalf("stderr missing path %q: %q", path, errOut.String())
				}
				for _, want := range tc.want {
					if !strings.Contains(errOut.String(), want) {
						t.Fatalf("stderr missing %q: %q", want, errOut.String())
					}
				}
				for _, reject := range tc.reject {
					if strings.Contains(errOut.String(), reject) {
						t.Fatalf("stderr unexpectedly contained %q: %q", reject, errOut.String())
					}
				}
			})
		}
	})
}

func TestManifestParseErrorsIncludeSourcePath(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		file string
		body string
		want string
	}{
		{name: "yaml body with json extension", file: "prompt.json", body: "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: x\n", want: "parse manifest"},
		{name: "bad yaml body", file: "prompt.yaml", body: "apiVersion: [\n", want: "parse manifest"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.file)
			writeManifest(t, path, tt.body)

			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				_, _ = io.WriteString(w, `[]`)
			}))
			defer server.Close()
			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})

			code := app.Run(context.Background(), []string{"manifests", "diff", "--file", path})
			if code == 0 || requests != 0 {
				t.Fatalf("code=%d requests=%d stderr=%q", code, requests, errOut.String())
			}
			if !strings.Contains(errOut.String(), path) || !strings.Contains(errOut.String(), tt.want) {
				t.Fatalf("stderr = %q", errOut.String())
			}
		})
	}
}

func TestManifestContentFileResolution(t *testing.T) {
	dir := t.TempDir()
	body := filepath.Join(dir, "body.py")
	writeManifest(t, body, "class Tools:\n    pass\n")
	relative := filepath.Join(dir, "tool-relative.json")
	writeManifest(t, relative, `{"apiVersion":"oictl.openwebui/v1","kind":"Tool","metadata":{"name":"relative"},"spec":{"name":"relative","content_file":"body.py"},"access_grants":[]}`)

	docs, err := loadManifestDocuments(manifestOptions{files: []string{relative}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load relative content_file: %v", err)
	}
	if docs[0].Spec["content"] != "class Tools:\n    pass\n" {
		t.Fatalf("content = %#v", docs[0].Spec["content"])
	}
	if _, ok := docs[0].Spec["content_file"]; ok {
		t.Fatalf("content_file leaked into spec: %#v", docs[0].Spec)
	}

	t.Setenv("OICTL_CONTENT_DIR", dir)
	envPath := filepath.Join(dir, "tool-env.json")
	writeManifest(t, envPath, `{"apiVersion":"oictl.openwebui/v1","kind":"Tool","metadata":{"name":"env"},"spec":{"id":"env","name":"env","meta":{},"content_file":"${OICTL_CONTENT_DIR}/body.py"},"access_grants":[]}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/tools/list" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer server.Close()
	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	envDocs, err := loadManifestDocuments(manifestOptions{files: []string{envPath}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load env content_file: %v", err)
	}
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, envDocs, manifestHandlers(), nil)
	if err != nil {
		t.Fatalf("build plan: %v; stderr=%s", err, errOut.String())
	}
	if len(plan.Actions) != 1 || plan.Actions[0].Desired.Spec["content"] != "class Tools:\n    pass\n" {
		t.Fatalf("plan = %#v", plan.Actions)
	}
	if _, ok := plan.Actions[0].Desired.Spec["content_file"]; ok {
		t.Fatalf("content_file leaked into planned desired spec: %#v", plan.Actions[0].Desired.Spec)
	}
}

func TestManifestContentFileValidationFailsBeforeRequests(t *testing.T) {
	dir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
	}))
	defer server.Close()

	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "ambiguous", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Tool","metadata":{"name":"x"},"spec":{"name":"x","content":"inline","content_file":"body.py"},"access_grants":[]}`, want: "both spec.content and spec.content_file"},
		{name: "unreadable", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Tool","metadata":{"name":"x"},"spec":{"name":"x","content_file":"missing.py"},"access_grants":[]}`, want: "missing.py"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name+".json")
			writeManifest(t, path, tt.body)
			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
			code := app.Run(context.Background(), []string{"manifests", "diff", "--file", path})
			if code == 0 || !strings.Contains(errOut.String(), path) || !strings.Contains(errOut.String(), tt.want) {
				t.Fatalf("code=%d stderr=%q", code, errOut.String())
			}
		})
	}
}

func TestAdditionalManifestKindsValidationAndScopes(t *testing.T) {
	dir := t.TempDir()
	valid := map[string]string{
		"channel":        `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"ops"},"spec":{"name":"Ops"},"access_grants":[]}`,
		"function":       `{"apiVersion":"oictl.openwebui/v1","kind":"Function","metadata":{"name":"fn_a"},"spec":{"id":"fn_a","name":"Fn","content":"print(1)"}}`,
		"function-valve": `{"apiVersion":"oictl.openwebui/v1","kind":"FunctionValve","metadata":{"name":"fn_a"},"spec":{"level":2}}`,
		"group":          `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"group-a"},"spec":{"id":"group-a","name":"Group A","description":"Example group"}}`,
		"skill":          `{"apiVersion":"oictl.openwebui/v1","kind":"Skill","metadata":{"name":"skill-a"},"spec":{"id":"skill-a","name":"Skill","content":"Do work"},"access_grants":[]}`,
		"terminal":       `{"apiVersion":"oictl.openwebui/v1","kind":"TerminalServerConnection","metadata":{"name":"shell-a"},"spec":{"id":"shell-a","url":"https://terminal"},"access_grants":[]}`,
		"tool-valve":     `{"apiVersion":"oictl.openwebui/v1","kind":"ToolValve","metadata":{"name":"weather_tool"},"spec":{"enabled":true}}`,
	}
	for name, body := range valid {
		path := filepath.Join(dir, name+".json")
		writeManifest(t, path, body)
		if _, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers()); err != nil {
			t.Fatalf("load %s manifest: %v", name, err)
		}
	}

	for _, kind := range []string{"Function", "FunctionValve", "Group", "ToolValve"} {
		path := filepath.Join(dir, strings.ToLower(kind)+"-grants.json")
		writeManifest(t, path, `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`","metadata":{"name":"x"},"spec":{"id":"x"},"access_grants":[]}`)
		if _, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers()); err == nil || !strings.Contains(err.Error(), "does not support access_grants") {
			t.Fatalf("%s access_grants error = %v", kind, err)
		}
	}

	for _, kind := range []string{"ToolUserValve", "FunctionUserValve"} {
		path := filepath.Join(dir, strings.ToLower(kind)+".json")
		writeManifest(t, path, `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`","metadata":{"name":"x"},"spec":{"enabled":true}}`)
		if _, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers()); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("%s unsupported error = %v", kind, err)
		}
	}

	first := filepath.Join(dir, "channel-dup-1.json")
	second := filepath.Join(dir, "channel-dup-2.json")
	writeManifest(t, first, `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"dup"},"spec":{"name":"Dup"}}`)
	writeManifest(t, second, `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"dup"},"spec":{"name":"Dup"}}`)
	if _, err := loadManifestDocuments(manifestOptions{files: []string{first, second}}, manifestHandlers()); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate channel error = %v", err)
	}

	for scope, want := range map[string]string{
		"channels":  "Channel",
		"functions": "Function",
		"groups":    "Group",
		"knowledge": "Knowledge",
		"models":    "Model",
		"prompts":   "Prompt",
		"skills":    "Skill",
		"tools":     "Tool",
	} {
		kinds, err := syncScopeKinds("sync", scope)
		if err != nil || !reflect.DeepEqual(kinds, []string{want}) {
			t.Fatalf("scope %q = %#v, err=%v", scope, kinds, err)
		}
	}
	all, err := syncScopeKinds("sync", "all")
	if err != nil {
		t.Fatalf("all scope: %v", err)
	}
	wantAll := []string{"Channel", "Function", "Group", "Knowledge", "Model", "Prompt", "Skill", "Tool"}
	if !reflect.DeepEqual(all, wantAll) {
		t.Fatalf("all scope = %#v, want %#v", all, wantAll)
	}
	for _, scope := range []string{"channel", "function", "group", "model", "prompt", "skill", "tool", "ALL", "Models", "tool-valves", "function-valves"} {
		if _, err := syncScopeKinds("sync", scope); err == nil || !strings.Contains(err.Error(), "unsupported sync scope") {
			t.Fatalf("scope %q error = %v", scope, err)
		}
	}
}

func TestModelManifestLoadValidation(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "model.json")
	writeManifest(t, valid, `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":{},"params":{}}}`)

	docs, err := loadManifestDocuments(manifestOptions{files: []string{valid}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load model manifest: %v", err)
	}
	if got := docs[0].Spec["id"]; got != "llama-ops" {
		t.Fatalf("spec.id = %v, want explicit id", got)
	}
	if _, ok := docs[0].Spec["meta"].(map[string]any); !ok {
		t.Fatalf("spec.meta = %#v, want object", docs[0].Spec["meta"])
	}
	if _, ok := docs[0].Spec["params"].(map[string]any); !ok {
		t.Fatalf("spec.params = %#v, want object", docs[0].Spec["params"])
	}

	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "missing id", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"name":"Llama Ops","meta":{},"params":{}}}`, want: "requires spec.id"},
		{name: "identity mismatch", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"other","name":"Llama Ops","meta":{},"params":{}}}`, want: "identity is inconsistent"},
		{name: "non-string id", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":123,"name":"Llama Ops","meta":{},"params":{}}}`, want: "spec.id"},
		{name: "missing name", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","meta":{},"params":{}}}`, want: "spec.name"},
		{name: "non-string name", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":123,"meta":{},"params":{}}}`, want: "spec.name"},
		{name: "missing meta", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","params":{}}}`, want: "spec.meta"},
		{name: "null meta", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":null,"params":{}}}`, want: "spec.meta"},
		{name: "non-object meta", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":[],"params":{}}}`, want: "spec.meta"},
		{name: "missing params", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":{}}}`, want: "spec.params"},
		{name: "null params", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":{},"params":null}}`, want: "spec.params"},
		{name: "non-object params", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":{},"params":"bad"}}`, want: "spec.params"},
		{name: "non-string base_model_id", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","base_model_id":123,"meta":{},"params":{}}}`, want: "spec.base_model_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name+".json")
			writeManifest(t, path, tt.body)
			_, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestManifestRejectsInvalidEnvelopeDuplicateIdentityAndInvalidGrants(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "missing apiVersion", body: `{"kind":"Prompt","metadata":{"name":"x"},"spec":{}}`, want: "apiVersion"},
		{name: "missing metadata name", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{},"spec":{}}`, want: "metadata.name"},
		{name: "missing spec", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"}}`, want: "spec"},
		{name: "bad principal", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{},"access_grants":[{"principal_type":"role","principal_id":"admin","permission":"read"}]}`, want: "user and group"},
		{name: "bad permission", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{},"access_grants":[{"principal_type":"user","principal_id":"u","permission":"admin"}]}`, want: "read and write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name+".json")
			writeManifest(t, path, tt.body)
			_, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}

	first := filepath.Join(dir, "dup1.json")
	second := filepath.Join(dir, "dup2.json")
	writeManifest(t, first, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"dup"},"spec":{}}`)
	writeManifest(t, second, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"dup"},"spec":{}}`)
	_, err := loadManifestDocuments(manifestOptions{files: []string{first, second}}, manifestHandlers())
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate error = %v", err)
	}
}

func writeManifest(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func manifestDoc(kind string, name string, spec map[string]any, grants []accessGrant) manifestDocument {
	return manifestDocument{APIVersion: manifestAPIVersion, Kind: kind, Metadata: manifestMetadata{Name: name}, Spec: spec, AccessGrants: grants}
}

func manifestRegressionApp(t *testing.T, handler http.HandlerFunc) *App {
	t.Helper()
	app, _, _ := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "test"})
	app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body == nil {
			r.Body = http.NoBody
		}
		rec := httptest.NewRecorder()
		handler(rec, r)
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	})}
	return app
}

func TestManifestEssentialFieldsValidation(t *testing.T) {
	for _, tc := range []struct {
		kind, field string
		value       any
	}{{"Tool", "id", 9}, {"Tool", "meta", nil}, {"Function", "meta", []any{}}, {"Prompt", "name", false}, {"Function", "is_global", "true"}, {"Skill", "is_active", nil}, {"Tool", "id", "OpsTool"}, {"Function", "id", "OpsFilter"}} {
		t.Run(tc.kind+"/"+tc.field, func(t *testing.T) {
			doc := manifestDocument{APIVersion: manifestAPIVersion, Kind: tc.kind, Metadata: manifestMetadata{Name: "sample"}, Spec: map[string]any{tc.field: tc.value}}
			if err := validateManifestDocument(&doc, manifestHandlers()); err == nil {
				t.Fatal("invalid supplied field accepted")
			}
		})
	}
}

func TestManifestDocumentDecodeJSONAndYAMLContracts(t *testing.T) {
	t.Run("access_grants omission and explicit array semantics across JSON and YAML", func(t *testing.T) {
		cases := []struct {
			name      string
			ext       string
			body      string
			wantSet   bool
			wantCount int
			wantFirst *accessGrant
		}{
			{
				name:    "json omitted",
				ext:     ".json",
				body:    `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"content":"hello"}}`,
				wantSet: false,
			},
			{
				name:      "json empty array",
				ext:       ".json",
				body:      `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"content":"hello"},"access_grants":[]}`,
				wantSet:   true,
				wantCount: 0,
			},
			{
				name:      "json populated",
				ext:       ".json",
				body:      `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"content":"hello"},"access_grants":[{"principal_type":"group","principal_name":"Example Team","permission":"read"}]}`,
				wantSet:   true,
				wantCount: 1,
				wantFirst: &accessGrant{PrincipalType: "group", PrincipalName: "Example Team", Permission: "read"},
			},
			{
				name:    "yaml omitted",
				ext:     ".yaml",
				body:    "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  content: hello\n",
				wantSet: false,
			},
			{
				name:      "yaml empty sequence",
				ext:       ".yaml",
				body:      "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  content: hello\naccess_grants: []\n",
				wantSet:   true,
				wantCount: 0,
			},
			{
				name:      "yaml populated",
				ext:       ".yaml",
				body:      "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  content: hello\naccess_grants:\n  - principal_type: user\n    principal_email: analyst@example.test\n    permission: write\n",
				wantSet:   true,
				wantCount: 1,
				wantFirst: &accessGrant{PrincipalType: "user", PrincipalEmail: "analyst@example.test", Permission: "write"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "manifest"+tc.ext)
				writeManifest(t, path, tc.body)
				doc, err := readManifestDocument(path)
				if err != nil {
					t.Fatalf("readManifestDocument: %v", err)
				}
				if (doc.AccessGrants != nil) != tc.wantSet || len(doc.AccessGrants) != tc.wantCount {
					t.Fatalf("AccessGrants!=nil:%v len=%d, want set=%v len=%d", doc.AccessGrants != nil, len(doc.AccessGrants), tc.wantSet, tc.wantCount)
				}
				if tc.wantFirst != nil && doc.AccessGrants[0] != *tc.wantFirst {
					t.Fatalf("first grant = %+v, want %+v", doc.AccessGrants[0], *tc.wantFirst)
				}
				if err := validateManifestDocument(&doc, manifestHandlers()); err != nil {
					t.Fatalf("validateManifestDocument: %v", err)
				}
			})
		}
	})

	t.Run("CLI manifests diff rejects null access_grants and misspelled or wrong-case keys before HTTP", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			ext     string
			body    string
			wantErr string
		}{
			{"json access_grants null", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"command":"sample","content":"hello"},"access_grants":null}`, "access_grants must be an array, not null"},
			{"yaml access_grants null", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  command: sample\n  content: hello\naccess_grants: null\n", "access_grants must be an array, not null"},
			{"yaml access_grants tilde", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  command: sample\n  content: hello\naccess_grants: ~\n", "access_grants must be an array, not null"},
			{"yaml access_grants blank", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  command: sample\n  content: hello\naccess_grants:\n", "access_grants must be an array, not null"},
			{"json ACCESS_GRANTS rejected", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"command":"sample","content":"hello"},"ACCESS_GRANTS":[]}`, `unknown field "ACCESS_GRANTS"`},
			{"json Access_Grants rejected", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"command":"sample","content":"hello"},"Access_Grants":null}`, `unknown field "Access_Grants"`},
			{"json misspelled grant key rejected", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"command":"sample","content":"hello"},"access_grant":[]}`, `unknown field "access_grant"`},
			{"json ToolValve uppercase ACCESS_GRANTS rejected", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"ToolValve","metadata":{"name":"lookup_tool"},"spec":{"timeout":10},"ACCESS_GRANTS":[{"principal_type":"group","principal_name":"Ops","permission":"read"}]}`, `unknown field "ACCESS_GRANTS"`},
			{"json wrong-case envelope field rejected", ".json", `{"APIVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"content":"hello"}}`, `unknown field "APIVersion"`},
			{"json wrong-case metadata field rejected", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"Name":"sample"},"spec":{"content":"hello"}}`, `unknown metadata field "Name"`},
			{"json wrong-case grant field rejected", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"content":"hello"},"access_grants":[{"Principal_Type":"user","principal_id":"u1","permission":"read"}]}`, `unknown access grant field "Principal_Type"`},
			{"json misspelled grant field rejected", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"content":"hello"},"access_grants":[{"principal_type":"user","principal_id":"u1","perm":"read"}]}`, `unknown access grant field "perm"`},
			{"yaml wrong-case grant field rejected", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  content: hello\naccess_grants:\n  - PRINCIPAL_ID: u1\n    principal_type: user\n    permission: read\n", `unknown access grant field "PRINCIPAL_ID"`},
			{"yaml unknown top-level anchor map rejected", ".yaml", "defaults: &defaults\n  access_grants: []\n<<: *defaults\napiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  content: hello\n", `unknown field "defaults"`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "manifest"+tc.ext)
				writeManifest(t, path, tc.body)
				requests := 0
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					requests++
					http.NotFound(w, r)
				})
				var out, errOut bytes.Buffer
				app.out, app.err = &out, &errOut
				if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", path}); code != 1 || requests != 0 || !strings.Contains(errOut.String(), tc.wantErr) {
					t.Fatalf("code=%d requests=%d stdout=%q stderr=%q want=%q", code, requests, out.String(), errOut.String(), tc.wantErr)
				}
			})
		}
	})

	t.Run("invalid and null manifest payloads fail with clear errors", func(t *testing.T) {
		cases := []struct {
			name    string
			ext     string
			body    string
			wantErr string
		}{
			{"json syntax error", ".json", `{"apiVersion":`, "parse manifest"},
			{"json trailing object", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{}}{"apiVersion":"oictl.openwebui/v1"}`, "trailing"},
			{"json array", ".json", `[]`, "manifest must be an object"},
			{"json number", ".json", `42`, "manifest must be an object"},
			{"json scalar", ".json", `"text"`, "manifest must be an object"},
			{"json bool", ".json", `true`, "manifest must be an object"},
			{"json null doc", ".json", `null`, "manifest must be an object"},
			{"json spec array", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":[]}`, "spec must be a non-null object"},
			{"json spec null", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":null}`, "spec must be a non-null object"},
			{"json invalid access_grants string", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{},"access_grants":"bad"}`, "access_grants must be an array"},
			{"json invalid access_grants object", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{},"access_grants":{}}`, "access_grants must be an array"},
			{"json null grant entry", ".json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{},"access_grants":[null]}`, "access grant entry must be an object"},
			{"yaml syntax error", ".yaml", "apiVersion: [unclosed\n", "parse manifest"},
			{"yaml multi-document", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec: {}\n---\napiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: b\nspec: {}\n", "multiple YAML documents"},
			{"yaml sequence", ".yaml", "- one\n- two\n", "manifest must be an object"},
			{"yaml number", ".yaml", "42\n", "manifest must be an object"},
			{"yaml scalar", ".yaml", "just-a-string\n", "manifest must be an object"},
			{"yaml empty doc", ".yaml", "# comment only\n", "empty YAML document"},
			{"yaml null doc", ".yaml", "null\n", "manifest must be an object"},
			{"yaml spec sequence", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec:\n  - one\n", "spec must be a non-null object"},
			{"yaml spec null", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec: null\n", "spec must be a non-null object"},
			{"yaml invalid access_grants string", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec: {}\naccess_grants: bad\n", "access_grants must be an array"},
			{"yaml invalid access_grants map", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec: {}\naccess_grants:\n  principal_type: user\n", "access_grants must be an array"},
			{"yaml non-string nested map key", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec:\n  nested:\n    true: bad\n", "not JSON-compatible"},
			{"yaml nan float", ".yaml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec:\n  temp: .nan\n", "not JSON-compatible"},
			{"yml extension rejected", ".yml", "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: a\nspec: {}\n", "unsupported extension"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "bad"+tc.ext)
				writeManifest(t, path, tc.body)
				_, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers())
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("environment placeholder and content_file contracts", func(t *testing.T) {
		t.Setenv("OICTL_CONTRACT_VAL", "rendered")
		dir := t.TempDir()
		unclosedPath := filepath.Join(dir, "unclosed.yaml")
		writeManifest(t, unclosedPath, "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: sample\nspec:\n  content: \"prefix ${OICTL_CONTRACT_VAL} and ${UNCLOSED\"\n  nested:\n    items:\n      - \"${OICTL_CONTRACT_VAL}\"\n")
		doc, err := readManifestDocument(unclosedPath)
		if err != nil {
			t.Fatalf("readManifestDocument: %v", err)
		}
		if got := doc.Spec["content"]; got != "prefix rendered and ${UNCLOSED" {
			t.Fatalf("content = %q", got)
		}
		nested := doc.Spec["nested"].(map[string]any)["items"].([]any)
		if nested[0] != "rendered" {
			t.Fatalf("nested item = %#v", nested[0])
		}

		for _, tc := range []struct {
			name    string
			body    string
			wantErr string
		}{
			{"empty placeholder", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{"content":"${}"}}`, "unsupported environment placeholder"},
			{"digit-leading placeholder", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{"content":"${1INVALID}"}}`, "unsupported environment placeholder"},
			{"non-string content_file", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{"content_file":123}}`, "spec.content_file must be a non-empty string"},
			{"blank content_file", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{"content_file":"   "}}`, "spec.content_file must be a non-empty string"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := filepath.Join(dir, tc.name+".json")
				writeManifest(t, p, tc.body)
				if _, err := readManifestDocument(p); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}

		badUTF8 := filepath.Join(dir, "bad.bin")
		if err := os.WriteFile(badUTF8, []byte{0xff, 0xfe, 0xfd}, 0o600); err != nil {
			t.Fatal(err)
		}
		utf8Manifest := filepath.Join(dir, "utf8.json")
		writeManifest(t, utf8Manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"a"},"spec":{"content_file":"bad.bin"}}`)
		if _, err := readManifestDocument(utf8Manifest); err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
			t.Fatalf("invalid utf8 err = %v", err)
		}
	})
}

func TestAccessGrantsFromValueAndValidationContracts(t *testing.T) {
	t.Run("decodeAccessGrants canonical lowercase and strict error inputs", func(t *testing.T) {
		if got, err := decodeAccessGrants(nil); err != nil || got != nil {
			t.Fatalf("nil -> %#v, %v", got, err)
		}
		var nilSlice []accessGrant
		if got, err := decodeAccessGrants(nilSlice); err != nil || got != nil {
			t.Fatalf("nil []accessGrant -> %#v, %v", got, err)
		}
		if got, err := decodeAccessGrants([]accessGrant{}); err != nil || got == nil || len(got) != 0 {
			t.Fatalf("empty []accessGrant -> %#v, %v", got, err)
		}
		orig := []accessGrant{{PrincipalType: "user", PrincipalID: "u1", Permission: "read"}}
		got, err := decodeAccessGrants(orig)
		if err != nil || !reflect.DeepEqual(got, orig) {
			t.Fatalf("[]accessGrant -> %#v, %v", got, err)
		}
		got[0].PrincipalID = "mutated"
		if orig[0].PrincipalID != "u1" {
			t.Fatal("decodeAccessGrants aliased caller slice")
		}

		var nilAny []any
		if got, err := decodeAccessGrants(nilAny); err != nil || got != nil {
			t.Fatalf("nil []any -> %#v, %v", got, err)
		}
		if got, err := decodeAccessGrants([]any{}); err != nil || got == nil || len(got) != 0 {
			t.Fatalf("empty []any -> %#v, %v", got, err)
		}
		fromJSONLike, err := decodeAccessGrants([]any{
			map[string]any{
				"id":             "server-grant-id",
				"resource_type":  "prompt",
				"resource_id":    "p1",
				"created_at":     1700000000,
				"principal_type": "group",
				"principal_id":   "g1",
				"permission":     "write",
			},
			accessGrant{PrincipalType: "user", PrincipalID: "*", Permission: "read"},
		})
		wantMixed := []accessGrant{
			{PrincipalType: "group", PrincipalID: "g1", Permission: "write"},
			{PrincipalType: "user", PrincipalID: "*", Permission: "read"},
		}
		if err != nil || !reflect.DeepEqual(fromJSONLike, wantMixed) {
			t.Fatalf("mixed []any = %#v err=%v, want %#v", fromJSONLike, err, wantMixed)
		}

		fromMaps, err := decodeAccessGrants([]map[string]any{{"principal_type": "user", "principal_id": "u2", "permission": "read"}})
		if err != nil || !reflect.DeepEqual(fromMaps, []accessGrant{{PrincipalType: "user", PrincipalID: "u2", Permission: "read"}}) {
			t.Fatalf("[]map[string]any = %#v err=%v", fromMaps, err)
		}

		for _, bad := range []any{
			"bad",
			42,
			map[string]any{"principal_type": "user"},
			[]any{"bad"},
			[]any{nil},
			[]map[string]any{nil},
			[]any{map[string]any{}},
			[]any{map[string]any{"Principal_Type": "user", "PRINCIPAL_ID": "folded-id", "Permission": "read"}},
			[]any{map[string]any{"principal_type": nil, "principal_id": "u1", "permission": "read"}},
			[]any{map[string]any{"principal_type": "user", "principal_id": nil, "permission": "read"}},
			[]any{map[string]any{"principal_type": "user", "principal_id": "u1", "permission": nil}},
			[]any{map[string]any{"principal_type": "user", "principal_id": "   ", "permission": "read"}},
			[]any{map[string]any{"principal_type": "USER", "principal_id": "u1", "permission": "read"}},
			[]any{map[string]any{"principal_type": "role", "principal_id": "u1", "permission": "read"}},
			[]any{map[string]any{"principal_type": "user", "principal_id": "u1", "permission": "READ"}},
			[]any{map[string]any{"principal_type": "user", "principal_id": "u1", "permission": "admin"}},
			[]any{map[string]any{"principal_type": "user", "principal_id": "u1", "principal_ref": "user:u1", "permission": "read"}},
			[]any{map[string]any{"principal_type": "user", "principal_email": "u@example.test", "permission": "read"}},
			[]any{map[string]any{"principal_type": "group", "principal_name": "Ops", "permission": "read"}},
			[]any{map[string]any{"principal_id": 123, "principal_type": "user", "permission": "read"}},
			[]any{map[string]any{"principal_type": "user", "principal_id": "u1", "permission": true}},
			[]map[string]any{{"principal_type": 9, "principal_id": "u1", "permission": "read"}},
			[]accessGrant{{}},
			[]accessGrant{{PrincipalType: "user", PrincipalID: "u1", PrincipalRef: "user:u1", Permission: "read"}},
		} {
			got, err := decodeAccessGrants(bad)
			if err == nil || got != nil {
				t.Fatalf("decodeAccessGrants(%#v) = (%#v, %v), want error", bad, got, err)
			}
		}
	})

	t.Run("resolved grant validation error contracts", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			grant   accessGrant
			wantErr string
		}{
			{"bad type", accessGrant{PrincipalType: "role", PrincipalID: "r1", Permission: "read"}, "only user and group"},
			{"uppercase type rejected", accessGrant{PrincipalType: "USER", PrincipalID: "u1", Permission: "read"}, "only user and group"},
			{"missing id", accessGrant{PrincipalType: "user", Permission: "read"}, "principal_id is required"},
			{"selector rejected", accessGrant{PrincipalType: "group", PrincipalID: "g1", PrincipalName: "Team", Permission: "read"}, "only supported in manifests"},
			{"bad permission", accessGrant{PrincipalType: "user", PrincipalID: "u1", Permission: "admin"}, "only read and write"},
			{"uppercase permission rejected", accessGrant{PrincipalType: "user", PrincipalID: "u1", Permission: "READ"}, "only read and write"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := validateAccessGrants([]accessGrant{tc.grant}, false); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			})
		}
		valid, err := validateAccessGrants([]accessGrant{
			{PrincipalType: " user ", PrincipalID: " u2 ", Permission: " read "},
			{PrincipalType: "group", PrincipalID: "g1", Permission: "write"},
			{PrincipalType: "user", PrincipalID: "u2", Permission: "read"},
		}, false)
		if err != nil {
			t.Fatalf("valid resolved grants: %v", err)
		}
		want := []accessGrant{
			{PrincipalType: "group", PrincipalID: "g1", Permission: "write"},
			{PrincipalType: "user", PrincipalID: "u2", Permission: "read"},
		}
		if !reflect.DeepEqual(valid, want) {
			t.Fatalf("valid = %#v, want %#v", valid, want)
		}
	})
}
