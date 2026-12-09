package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONHelpInputContracts(t *testing.T) {
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"api", []string{"--method METHOD", "--header NAME:VALUE", "forwards bytes unchanged"}},
		{"models sync", []string{"models array", "complete model records", "params", "created_at", "--yes"}},
		{"functions sync", []string{"functions array", "complete function records", "is_global", "valves"}},
		{"channels members active", []string{"is_active:boolean"}},
		{"channels messages update", []string{"shallow-merge", "omitted/null"}},
		{"config terminal-servers access-grants set", []string{"JSON array", "principal_id", "read or write"}},
		{"users create", []string{"name, email, password", "pending", "/user.png"}},
		{"users settings update", []string{"shallow-patches", "ui:null", "toolServers"}},
		{"tasks config set", []string{"Required nullable strings", "TASK_MODEL_PARAMS", "AUTOCOMPLETE_GENERATION_INPUT_MAX_LENGTH"}},
		{"config tool-servers verify", []string{"required but nullable", "auth_type", "config"}},
		{"knowledge files batch-add", []string{"JSON array", "file_id", "directory_id"}},
		{"scim users patch", []string{"Operations:array", "pathless", "invalidPath", "externalId:string|null"}},
		{"scim groups patch", []string{"Operations:array", "members[value eq", "value"}},
		{"webhooks events update", []string{"Omitted fields retain existing values", "explicit null"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			app, out, errOut := newTestApp(t, nil)
			if code := app.Run(context.Background(), append(strings.Fields(tc.path), "--help")); code != 0 {
				t.Fatalf("code=%d stderr=%s", code, errOut)
			}
			for _, want := range tc.want {
				if !strings.Contains(strings.ToLower(out.String()), strings.ToLower(want)) {
					t.Errorf("missing contract %q", want)
				}
			}
		})
	}
}

func TestPublishedLocalInputExamples(t *testing.T) {
	for _, path := range []string{"config terminal-servers access-grants diff", "config terminal-servers access-grants set"} {
		for _, example := range strings.Split(jsonInputReferences[path].examples, "\n") {
			if _, err := decodeDesiredAccessGrants([]byte(example)); err != nil {
				t.Errorf("%s: %v", path, err)
			}
		}
	}
	dir := t.TempDir()
	for index, example := range strings.Split(manifestExamples, "\n") {
		path := filepath.Join(dir, fmt.Sprintf("example-%02d.json", index))
		if err := os.WriteFile(path, []byte(example), 0600); err != nil {
			t.Fatal(err)
		}
	}
	handlers := manifestHandlers()
	docs, err := loadManifestDocuments(manifestOptions{directories: []string{dir}}, handlers)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, doc := range docs {
		kinds[doc.Kind] = true
		if !strings.Contains(manifestInputHelp, doc.Kind+":") {
			t.Errorf("missing contract for %s", doc.Kind)
		}
	}
	for kind := range handlers {
		if !kinds[kind] {
			t.Errorf("missing example for %s", kind)
		}
	}
}

func TestValveHelpLookingValuesAreData(t *testing.T) {
	for _, value := range []string{"--help", "--version"} {
		app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "synthetic"})
		requests := 0
		app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			body, _ := io.ReadAll(r.Body)
			if string(body) != value {
				t.Errorf("body=%q want=%q", body, value)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		})}
		if code := app.Run(context.Background(), []string{"tools", "valves", "update", "tool-a", "--data", value}); code != 0 || requests != 1 || strings.Contains(out.String(), "Usage:") {
			t.Fatalf("code=%d requests=%d stdout=%s stderr=%s", code, requests, out, errOut)
		}
	}
}

func TestHelpDescribesPackageAndValveLimits(t *testing.T) {
	for path, required := range map[string][]string{
		"skills get":                   {"version_id", "root content"},
		"skills export":                {"supporting files", "SKILL.md-only", "ACL"},
		"skills update":                {"expected_version_id", "409", "base64", "operations", "SKILL.md"},
		"tools valves update":          {"oictl tools valves spec <tool-id>", "resource-defined"},
		"functions valves user update": {"oictl functions valves user spec <function-id>", "authenticated user"},
	} {
		app, out, errOut := newTestApp(t, nil)
		if code := app.Run(context.Background(), append(strings.Fields(path), "--help")); code != 0 {
			t.Fatalf("%s: code=%d stderr=%s", path, code, errOut)
		}
		for _, text := range required {
			if !strings.Contains(out.String(), text) {
				t.Errorf("%s missing %q", path, text)
			}
		}
	}
}
