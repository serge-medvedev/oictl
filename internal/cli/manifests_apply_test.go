package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestsDiffApplyDryRunSyncConfirmationAndHTTP(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "prompt.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"hello"},"spec":{"command":"hello","name":"Hello","content":"hi"},"access_grants":[]}`)

	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/prompts/list":
			_, _ = io.WriteString(w, `{"items":[{"id":"old","command":"old","name":"Old","content":"old"}],"total":1}`)
		case "/api/v1/prompts/create":
			if r.Method != http.MethodPost {
				t.Fatalf("method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"id":"new","command":"hello","content":"hi","access_grants":[]}`)
		case "/api/v1/prompts/id/new":
			_, _ = io.WriteString(w, `{"id":"new","command":"hello","content":"hi","access_grants":[]}`)
		case "/api/v1/prompts/id/new/access/update":
			_, _ = io.WriteString(w, `{"id":"new","command":"hello","content":"hi","access_grants":[]}`)
		case "/api/v1/prompts/id/old/delete":
			_, _ = io.WriteString(w, `true`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", manifest}); code != 0 {
		t.Fatalf("diff exit code = %d; stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "CREATE Prompt/hello") || containsRequest(requests, "POST ") {
		t.Fatalf("diff output=%q requests=%v", out.String(), requests)
	}

	out.Reset()
	errOut.Reset()
	requests = nil
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--dry-run", "--file", manifest}); code != 0 {
		t.Fatalf("dry-run exit code = %d; stderr=%q", code, errOut.String())
	}
	if containsRequest(requests, "POST ") || containsRequest(requests, "DELETE ") {
		t.Fatalf("dry-run mutated: %v", requests)
	}

	out.Reset()
	errOut.Reset()
	requests = nil
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", manifest}); code != 0 {
		t.Fatalf("apply exit code = %d; stderr=%q", code, errOut.String())
	}
	if !containsRequest(requests, "POST /api/v1/prompts/create") || containsRequest(requests, "DELETE ") {
		t.Fatalf("apply requests=%v", requests)
	}

	out.Reset()
	errOut.Reset()
	requests = nil
	code := app.Run(context.Background(), []string{"manifests", "sync", "--scope", "prompts", "--file", manifest})
	errText := errOut.String()
	if code == 0 {
		t.Fatalf("sync confirmation code=%d stderr=%q", code, errText)
	}
	if !strings.Contains(errText, "destructive sync actions") {
		t.Fatalf("sync confirmation stderr=%q", errText)
	}

	out.Reset()
	errOut.Reset()
	requests = nil
	if code := app.Run(context.Background(), []string{"manifests", "sync", "--scope", "prompts", "--yes", "--file", manifest}); code != 0 {
		t.Fatalf("sync exit code = %d; stderr=%q", code, errOut.String())
	}
	if !containsRequest(requests, "DELETE /api/v1/prompts/id/old/delete") {
		t.Fatalf("sync requests=%v", requests)
	}
}

func TestGlobalValveManifestApplyDryRunHTTPAndErrors(t *testing.T) {
	dir := t.TempDir()
	toolManifest := filepath.Join(dir, "tool-valve.json")
	functionManifest := filepath.Join(dir, "function-valve.json")
	writeManifest(t, toolManifest, `{"apiVersion":"oictl.openwebui/v1","kind":"ToolValve","metadata":{"name":"weather_tool"},"spec":{"enabled":true,"api_key":"secret"}}`)
	writeManifest(t, functionManifest, `{"apiVersion":"oictl.openwebui/v1","kind":"FunctionValve","metadata":{"name":"fn_a"},"spec":{"level":2}}`)

	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer sk" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/api/v1/tools/list":
			_, _ = io.WriteString(w, `[{"id":"weather_tool","name":"weather_tool"}]`)
		case "/api/v1/functions/list":
			_, _ = io.WriteString(w, `[{"id":"fn_a","name":"fn_a"}]`)
		case "/api/v1/tools/id/weather_tool/valves":
			_, _ = io.WriteString(w, `null`)
		case "/api/v1/functions/id/fn_a/valves":
			_, _ = io.WriteString(w, `{"level":1}`)
		case "/api/v1/tools/id/weather_tool/valves/update":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode tool valve body: %v", err)
			}
			if body["enabled"] != true || body["api_key"] != "secret" {
				t.Fatalf("tool valve update body = %#v", body)
			}
			_, _ = io.WriteString(w, `{"enabled":true,"api_key":"secret","normalized":true}`)
		case "/api/v1/functions/id/fn_a/valves/update":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode function valve body: %v", err)
			}
			if body["level"] != float64(2) {
				t.Fatalf("function valve update body = %#v", body)
			}
			_, _ = io.WriteString(w, `{"level":2}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--dry-run", "--directory", dir}); code != 0 {
		t.Fatalf("dry-run code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "CREATE ToolValve/weather_tool") || !strings.Contains(out.String(), "UPDATE FunctionValve/fn_a") || containsRequest(requests, "POST ") {
		t.Fatalf("dry-run output=%q requests=%v", out.String(), requests)
	}

	out.Reset()
	errOut.Reset()
	requests = nil
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
		t.Fatalf("apply code=%d stderr=%q", code, errOut.String())
	}
	for _, want := range []string{"POST /api/v1/tools/id/weather_tool/valves/update", "POST /api/v1/functions/id/fn_a/valves/update"} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}
	for _, request := range requests {
		if strings.Contains(request, "/valves/user") {
			t.Fatalf("user-scoped valve endpoint was called: %v", requests)
		}
	}

	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/tools/list":
			_, _ = io.WriteString(w, `[{"id":"weather_tool","name":"weather_tool"}]`)
		case "/api/v1/tools/id/weather_tool/valves":
			_, _ = io.WriteString(w, `null`)
		case "/api/v1/tools/id/weather_tool/valves/update":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"detail":"invalid valve"}`)
		default:
			t.Fatalf("unexpected error request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer errorServer.Close()
	errorDir := t.TempDir()
	errorManifest := filepath.Join(errorDir, "tool-valve.json")
	writeManifest(t, errorManifest, `{"apiVersion":"oictl.openwebui/v1","kind":"ToolValve","metadata":{"name":"weather_tool"},"spec":{"enabled":true}}`)
	errorApp, _, errorErr := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": errorServer.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := errorApp.Run(context.Background(), []string{"manifests", "apply", "--file", errorManifest}); code == 0 || !strings.Contains(errorErr.String(), "422 Unprocessable Entity") || !strings.Contains(errorErr.String(), "invalid valve") {
		t.Fatalf("error code=%d stderr=%q", code, errorErr.String())
	}
}

func TestManifestWorkflowsResolvePrincipalSelectors(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "prompt.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"hello"},"spec":{"command":"hello","content":"hi"},"access_grants":[{"principal_type":"user","principal_email":"user@example.com","permission":"read"}]}`)

	run := func(args []string, remoteGrants string) ([]string, string, string, int) {
		t.Helper()
		requests := []string{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests = append(requests, r.Method+" "+r.URL.String())
			switch r.URL.Path {
			case "/api/v1/users/":
				if r.URL.Query().Get("query") != "" {
					t.Fatalf("user query = %q", r.URL.Query().Get("query"))
				}
				_, _ = io.WriteString(w, `{"users":[{"id":"u1","email":"user@example.com","name":"User One"}],"total":1}`)
			case "/api/v1/prompts/list":
				_, _ = io.WriteString(w, `{"items":[{"id":"p1","command":"hello","name":"Hello","content":"hi","access_grants":`+remoteGrants+`},{"id":"old","command":"old","name":"Old","content":"old","access_grants":[]}],"total":2}`)
			case "/api/v1/prompts/id/p1/access/update":
				var body map[string][]accessGrant
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatalf("decode access body: %v", err)
				}
				grants := body["access_grants"]
				if len(grants) != 1 || grants[0].PrincipalID != "u1" || grants[0].PrincipalEmail != "" || grants[0].PrincipalName != "" || grants[0].PrincipalRef != "" {
					t.Fatalf("access grants body = %+v", grants)
				}
				_, _ = io.WriteString(w, `{"id":"p1","command":"hello","content":"hi","access_grants":[{"principal_type":"user","principal_id":"u1","permission":"read"}]}`)
			case "/api/v1/prompts/id/p1":
				_, _ = io.WriteString(w, `{"id":"p1","command":"hello","content":"hi","access_grants":[{"principal_type":"user","principal_id":"u1","permission":"read"}]}`)
			case "/api/v1/prompts/id/old/delete":
				_, _ = io.WriteString(w, `true`)
			default:
				t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
			}
		}))
		defer server.Close()

		app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
		fullArgs := append([]string{}, args...)
		for i, arg := range fullArgs {
			if arg == "SERVER_MANIFEST" {
				fullArgs[i] = manifest
			}
		}
		code := app.Run(context.Background(), fullArgs)
		return requests, out.String(), errOut.String(), code
	}

	requests, out, errText, code := run([]string{"manifests", "diff", "--file", "SERVER_MANIFEST", "--output", "json"}, `[{"principal_type":"user","principal_id":"u1","permission":"read"}]`)
	if code != 0 || !containsRequest(requests, "GET /api/v1/users/") || !strings.Contains(out, `"action": "unchanged"`) {
		t.Fatalf("diff code=%d out=%q err=%q requests=%v", code, out, errText, requests)
	}

	requests, _, errText, code = run([]string{"manifests", "apply", "--dry-run", "--file", "SERVER_MANIFEST"}, `[]`)
	if code != 0 || !containsRequest(requests, "GET /api/v1/users/") || containsRequest(requests, "POST ") || containsRequest(requests, "DELETE ") {
		t.Fatalf("dry-run code=%d err=%q requests=%v", code, errText, requests)
	}

	requests, _, errText, code = run([]string{"manifests", "apply", "--file", "SERVER_MANIFEST"}, `[]`)
	if code != 0 || !containsRequest(requests, "POST /api/v1/prompts/id/p1/access/update") {
		t.Fatalf("apply code=%d err=%q requests=%v", code, errText, requests)
	}

	requests, _, errText, code = run([]string{"manifests", "sync", "--scope", "prompts", "--file", "SERVER_MANIFEST"}, `[]`)
	if code == 0 || !containsRequest(requests, "GET /api/v1/users/") || containsRequest(requests, "DELETE ") || !strings.Contains(errText, "destructive sync actions") {
		t.Fatalf("sync confirmation code=%d err=%q requests=%v", code, errText, requests)
	}
}

func TestManifestApplyCreatesSameSetValveOwnersFirstAndConverges(t *testing.T) {
	tests := []struct {
		ownerKind  string
		valveKind  string
		listPath   string
		createPath string
		getPath    string
		valvePath  string
	}{
		{ownerKind: "Function", valveKind: "FunctionValve", listPath: "/api/v1/functions/list", createPath: "/api/v1/functions/create", getPath: "/api/v1/functions/id/dep", valvePath: "/api/v1/functions/id/dep/valves"},
		{ownerKind: "Tool", valveKind: "ToolValve", listPath: "/api/v1/tools/list", createPath: "/api/v1/tools/create", getPath: "/api/v1/tools/id/dep", valvePath: "/api/v1/tools/id/dep/valves"},
	}
	for _, tt := range tests {
		t.Run(tt.ownerKind, func(t *testing.T) {
			dir := t.TempDir()
			writeManifest(t, filepath.Join(dir, "z-owner.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"`+tt.ownerKind+`","metadata":{"name":"dep"},"spec":{"id":"dep","name":"dep","content":"x","meta":{}}}`)
			writeManifest(t, filepath.Join(dir, "a-valve.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"`+tt.valveKind+`","metadata":{"name":"dep"},"spec":{"enabled":true}}`)

			ownerExists := true
			var valves map[string]any
			var writes []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case tt.listPath:
					if ownerExists {
						_, _ = io.WriteString(w, `[{"id":"dep","name":"dep","content":"x","meta":{}}]`)
					} else {
						_, _ = io.WriteString(w, `[]`)
					}
				case tt.createPath:
					writes = append(writes, "owner")
					ownerExists = true
					_, _ = io.WriteString(w, `{"id":"dep","name":"dep","content":"x","meta":{}}`)
				case tt.getPath:
					_, _ = io.WriteString(w, `{"id":"dep","name":"dep","content":"x","meta":{}}`)
				case tt.valvePath, tt.valvePath + "/update":
					if !ownerExists {
						w.WriteHeader(http.StatusNotFound)
						_, _ = io.WriteString(w, `{"detail":"owner missing"}`)
						return
					}
					if r.Method == http.MethodPost {
						writes = append(writes, "valve")
						if err := json.NewDecoder(r.Body).Decode(&valves); err != nil {
							t.Fatalf("decode valves: %v", err)
						}
					}
					if valves == nil {
						_, _ = io.WriteString(w, `null`)
					} else {
						_ = json.NewEncoder(w).Encode(valves)
					}
				default:
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
				}
			}))
			defer server.Close()

			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
			var diffOutput string
			for _, args := range [][]string{
				{"manifests", "diff", "--directory", dir},
				{"manifests", "apply", "--dry-run", "--directory", dir},
			} {
				out.Reset()
				errOut.Reset()
				writes = nil
				if code := app.Run(context.Background(), args); code != 0 {
					t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
				}
				if len(writes) != 0 {
					t.Fatalf("%v writes = %v", args, writes)
				}
				if diffOutput == "" {
					diffOutput = out.String()
				} else if out.String() != diffOutput {
					t.Fatalf("dry-run output %q differs from diff %q", out.String(), diffOutput)
				}
			}

			ownerExists = false
			out.Reset()
			errOut.Reset()
			writes = nil
			if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
				t.Fatalf("first apply code=%d stderr=%q", code, errOut.String())
			}
			if got, want := strings.Join(writes, ","), "owner,valve"; got != want {
				t.Fatalf("write order = %q, want %q", got, want)
			}
			ownerResult := "CREATE " + tt.ownerKind + "/dep"
			valveResult := "CREATE " + tt.valveKind + "/dep"
			if ownerIndex, valveIndex := strings.Index(out.String(), ownerResult), strings.Index(out.String(), valveResult); ownerIndex < 0 || valveIndex < 0 || ownerIndex > valveIndex {
				t.Fatalf("result order = %q", out.String())
			}

			writes = nil
			out.Reset()
			errOut.Reset()
			if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
				t.Fatalf("second apply code=%d stderr=%q", code, errOut.String())
			}
			if len(writes) != 0 {
				t.Fatalf("second apply writes = %v", writes)
			}
		})
	}
}

func TestManifestApplyValveOwnerResolutionUsesIDNotDisplayName(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, filepath.Join(dir, "owner.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Function","metadata":{"name":"owner"},"spec":{"id":"fn-id","name":"display name","content":"x"}}`)
	writeManifest(t, filepath.Join(dir, "valve.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"FunctionValve","metadata":{"name":"display name"},"spec":{"enabled":true}}`)

	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodDelete {
			writes++
		}
		switch r.URL.Path {
		case "/api/v1/functions/list":
			_, _ = io.WriteString(w, `[{"id":"fn-id","name":"display name","content":"x"}]`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code == 0 {
		t.Fatalf("code=0 stderr=%q", errOut.String())
	}
	if writes != 0 {
		t.Fatalf("invalid display-name owner caused %d writes", writes)
	}
	if !strings.Contains(errOut.String(), "could not be resolved") {
		t.Fatalf("stderr=%q", errOut.String())
	}
}

func TestManifestApplyUsesGeneratedSameSetGroupIDAndConverges(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, filepath.Join(dir, "z-group.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"sre"},"spec":{"name":"SRE","description":"Example group"}}`)
	writeManifest(t, filepath.Join(dir, "a-skill.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Skill","metadata":{"name":"skill-a"},"spec":{"id":"skill-a","name":"Skill A","content":"x"},"access_grants":[{"principal_type":"group","principal_ref":"group:sre","permission":"write"}]}`)

	groupExists := false
	var grants []accessGrant
	var writes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/groups/":
			if groupExists {
				_, _ = io.WriteString(w, `[{"id":"generated-group","name":"SRE","description":"Example group"}]`)
			} else {
				_, _ = io.WriteString(w, `[]`)
			}
		case "/api/v1/groups/create":
			writes = append(writes, "group")
			groupExists = true
			_, _ = io.WriteString(w, `{"id":"generated-group","name":"SRE","description":"Example group"}`)
		case "/api/v1/groups/id/generated-group":
			_, _ = io.WriteString(w, `{"id":"generated-group","name":"SRE","description":"Example group"}`)
		case "/api/v1/skills/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "skill-a", "name": "Skill A", "content": "x", "access_grants": grants}},
				"total": 1,
			})
		case "/api/v1/skills/id/skill-a/access/update":
			writes = append(writes, "grant")
			var body map[string][]accessGrant
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode grants: %v", err)
			}
			grants = body["access_grants"]
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "skill-a", "name": "Skill A", "content": "x", "access_grants": grants})
		case "/api/v1/skills/id/skill-a":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "skill-a", "name": "Skill A", "content": "x", "access_grants": grants})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
		t.Fatalf("first apply code=%d stderr=%q", code, errOut.String())
	}
	if got, want := strings.Join(writes, ","), "group,grant"; got != want {
		t.Fatalf("write order = %q, want %q", got, want)
	}
	if len(grants) != 1 || grants[0].PrincipalID != "generated-group" {
		t.Fatalf("resolved grants = %+v", grants)
	}
	if groupIndex, grantIndex := strings.Index(out.String(), "CREATE Group/sre"), strings.Index(out.String(), "REPLACE-GRANTS Skill/skill-a"); groupIndex < 0 || grantIndex < 0 || groupIndex > grantIndex {
		t.Fatalf("result order = %q", out.String())
	}

	writes = nil
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
		t.Fatalf("second apply code=%d stderr=%q", code, errOut.String())
	}
	if len(writes) != 0 {
		t.Fatalf("second apply writes = %v", writes)
	}
}

func TestGeneratedGroupManifestConvergesWithoutDependent(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "group.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"sre"},"spec":{"id":"sre","name":"SRE","description":"Example group"}}`)

	groupExists := false
	creates := 0
	updates := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/groups/":
			if groupExists {
				_, _ = io.WriteString(w, `[{"id":"generated-group","name":"SRE","description":"Example group"}]`)
			} else {
				_, _ = io.WriteString(w, `[]`)
			}
		case "/api/v1/groups/create":
			creates++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create body: %v", err)
			}
			if _, ok := body["id"]; ok {
				t.Fatalf("group create body contains declarative id: %#v", body)
			}
			groupExists = true
			_, _ = io.WriteString(w, `{"id":"generated-group","name":"SRE","description":"Example group"}`)
		case "/api/v1/groups/id/generated-group":
			if r.Method == http.MethodPost {
				updates++
			}
			_, _ = io.WriteString(w, `{"id":"generated-group","name":"SRE","description":"Example group"}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	for attempt := 1; attempt <= 2; attempt++ {
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", manifest}); code != 0 {
			t.Fatalf("apply %d code=%d stderr=%q", attempt, code, errOut.String())
		}
	}
	if creates != 1 {
		t.Fatalf("group create count = %d, want 1", creates)
	}
	if updates != 0 {
		t.Fatalf("group update count = %d, want 0", updates)
	}
}

func TestGroupManifestExactIDWinsNameCollision(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "group.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"sre"},"spec":{"id":"sre","name":"SRE","description":"Example group"}}`)
	groups := []string{
		`[{"id":"generated-group","name":"SRE","description":"Example group"},{"id":"sre","name":"Other","description":"Existing group"}]`,
		`[{"id":"sre","name":"Other","description":"Existing group"},{"id":"generated-group","name":"SRE","description":"Example group"}]`,
	}
	for index, response := range groups {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/groups/" {
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				_, _ = io.WriteString(w, response)
			}))
			defer server.Close()

			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
			if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", manifest}); code != 0 || !strings.Contains(out.String(), "id=sre") {
				t.Fatalf("exact ID did not win: stdout=%q stderr=%q", out.String(), errOut.String())
			}
		})
	}
}

func TestGeneratedGroupSyncDoesNotPruneMatchedServerID(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "group.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"sre"},"spec":{"id":"sre","name":"SRE","description":"Example group"}}`)

	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodDelete {
			writes++
		}
		if r.URL.Path != "/api/v1/groups/" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `[{"id":"generated-group","name":"SRE","description":"Example group"}]`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "sync", "--scope", "groups", "--yes", "--dry-run", "--file", manifest}); code != 0 {
		t.Fatalf("sync code=%d stderr=%q", code, errOut.String())
	}
	if writes != 0 {
		t.Fatalf("dry-run writes = %d", writes)
	}
	if strings.Contains(out.String(), "DELETE Group/") || !strings.Contains(out.String(), "UNCHANGED Group/sre id=generated-group") {
		t.Fatalf("sync plan = %q", out.String())
	}
}

func TestManifestApplyComposesSameSetGroupToolAndValveDependencies(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, filepath.Join(dir, "a-valve.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"ToolValve","metadata":{"name":"tool"},"spec":{"enabled":true}}`)
	writeManifest(t, filepath.Join(dir, "b-tool.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Tool","metadata":{"name":"tool"},"spec":{"id":"tool","name":"tool","content":"x","meta":{}},"access_grants":[{"principal_type":"group","principal_ref":"group:sre","permission":"write"}]}`)
	writeManifest(t, filepath.Join(dir, "c-group.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"sre"},"spec":{"name":"SRE","description":"Example group"}}`)

	groupExists := false
	toolExists := false
	var grants []accessGrant
	var valves map[string]any
	var writes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/groups/":
			if groupExists {
				_, _ = io.WriteString(w, `[{"id":"generated-group","name":"SRE","description":"Example group"}]`)
			} else {
				_, _ = io.WriteString(w, `[]`)
			}
		case "/api/v1/groups/create":
			writes = append(writes, "group")
			groupExists = true
			_, _ = io.WriteString(w, `{"id":"generated-group","name":"SRE","description":"Example group"}`)
		case "/api/v1/groups/id/generated-group":
			_, _ = io.WriteString(w, `{"id":"generated-group","name":"SRE","description":"Example group"}`)
		case "/api/v1/tools/list":
			if toolExists {
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "tool", "name": "tool", "content": "x", "meta": map[string]any{}, "access_grants": grants}})
			} else {
				_, _ = io.WriteString(w, `[]`)
			}
		case "/api/v1/tools/create":
			writes = append(writes, "tool")
			toolExists = true
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "tool", "name": "tool", "content": "x", "meta": map[string]any{}, "access_grants": grants})
		case "/api/v1/tools/id/tool":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "tool", "name": "tool", "content": "x", "meta": map[string]any{}, "access_grants": grants})
		case "/api/v1/tools/id/tool/access/update":
			writes = append(writes, "grant")
			var body map[string][]accessGrant
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode grants: %v", err)
			}
			grants = body["access_grants"]
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "tool", "name": "tool", "content": "x", "access_grants": grants})
		case "/api/v1/tools/id/tool/valves":
			if !toolExists {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"detail":"owner missing"}`)
			} else if valves == nil {
				_, _ = io.WriteString(w, `null`)
			} else {
				_ = json.NewEncoder(w).Encode(valves)
			}
		case "/api/v1/tools/id/tool/valves/update":
			writes = append(writes, "valve")
			if err := json.NewDecoder(r.Body).Decode(&valves); err != nil {
				t.Fatalf("decode valves: %v", err)
			}
			_ = json.NewEncoder(w).Encode(valves)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
		t.Fatalf("first apply code=%d stderr=%q", code, errOut.String())
	}
	if got, want := strings.Join(writes, ","), "group,tool,grant,valve"; got != want {
		t.Fatalf("write order = %q, want %q", got, want)
	}
	if len(grants) != 1 || grants[0].PrincipalID != "generated-group" {
		t.Fatalf("resolved grants = %+v", grants)
	}
	previous := -1
	for _, result := range []string{"CREATE Group/sre", "CREATE Tool/tool", "CREATE ToolValve/tool"} {
		index := strings.Index(out.String(), result)
		if index <= previous {
			t.Fatalf("result order = %q", out.String())
		}
		previous = index
	}

	writes = nil
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
		t.Fatalf("second apply code=%d stderr=%q", code, errOut.String())
	}
	if len(writes) != 0 {
		t.Fatalf("second apply writes = %v", writes)
	}
}

func TestManifestApplyRejectsMissingOrDuplicateDependenciesBeforeMutation(t *testing.T) {
	tests := []struct {
		name      string
		manifests []string
		want      string
	}{
		{name: "missing valve owner", manifests: []string{
			`{"apiVersion":"oictl.openwebui/v1","kind":"FunctionValve","metadata":{"name":"dep"},"spec":{"enabled":true}}`,
		}},
		{name: "missing group", manifests: []string{
			`{"apiVersion":"oictl.openwebui/v1","kind":"Skill","metadata":{"name":"skill"},"spec":{"id":"skill","name":"skill","content":"x"},"access_grants":[{"principal_type":"group","principal_ref":"group:missing","permission":"read"}]}`,
		}},
		{name: "duplicate groups", want: "ambiguous", manifests: []string{
			`{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"a"},"spec":{"name":"SRE","description":"Example group"}}`,
			`{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"b"},"spec":{"name":"SRE","description":"Example group"}}`,
			`{"apiVersion":"oictl.openwebui/v1","kind":"Skill","metadata":{"name":"skill"},"spec":{"id":"skill","name":"skill","content":"x"},"access_grants":[{"principal_type":"group","principal_name":"SRE","permission":"read"}]}`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			filenames := []string{"a.json", "b.json", "c.json"}
			for index, body := range tt.manifests {
				writeManifest(t, filepath.Join(dir, filenames[index]), body)
			}
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost || r.Method == http.MethodDelete {
					writes++
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = io.WriteString(w, `{"detail":"mutation reached"}`)
					return
				}
				switch r.URL.Path {
				case "/api/v1/groups/", "/api/v1/functions/list":
					_, _ = io.WriteString(w, `[]`)
				case "/api/v1/skills/list":
					_, _ = io.WriteString(w, `{"items":[],"total":0}`)
				case "/api/v1/functions/id/dep/valves", "/api/v1/functions/id/shared/valves":
					_, _ = io.WriteString(w, `null`)
				default:
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
				}
			}))
			defer server.Close()

			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
			if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code == 0 {
				t.Fatalf("code=0 stderr=%q", errOut.String())
			}
			if writes != 0 {
				t.Fatalf("dependency failure caused %d writes; stderr=%q", writes, errOut.String())
			}
			if tt.want != "" && !strings.Contains(strings.ToLower(errOut.String()), tt.want) {
				t.Fatalf("stderr=%q, want %q", errOut.String(), tt.want)
			}
		})
	}
}

func TestManifestHTTPErrorAndServerFilteredGrant(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "prompt.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"hello"},"spec":{"command":"hello","name":"Hello","content":"hi"},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)

	t.Run("non-2xx", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"detail":"forbidden"}`)
		}))
		defer server.Close()
		app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
		if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", manifest}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") {
			t.Fatalf("code=%d stderr=%q", code, errOut.String())
		}
	})

	t.Run("server filtered grants", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/prompts/list":
				_, _ = io.WriteString(w, `{"items":[],"total":0}`)
			case "/api/v1/prompts/create":
				_, _ = io.WriteString(w, `{"id":"new","command":"hello","content":"hi","access_grants":[]}`)
			case "/api/v1/prompts/id/new":
				_, _ = io.WriteString(w, `{"id":"new","command":"hello","content":"hi","access_grants":[]}`)
			case "/api/v1/prompts/id/new/access/update":
				_, _ = io.WriteString(w, `{"id":"new","command":"hello","content":"hi","access_grants":[]}`)
			default:
				t.Fatalf("unexpected request %s", r.URL.Path)
			}
		}))
		defer server.Close()
		app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
		if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", manifest}); code == 0 || !strings.Contains(errOut.String(), "server filtered access grants") {
			t.Fatalf("code=%d stderr=%q", code, errOut.String())
		}
	})
}

func TestModelManifestUpdatePreservesCurrentAccessGrants(t *testing.T) {
	desiredGrants := []accessGrant{{PrincipalType: "user", PrincipalID: "*", Permission: "read"}}
	tests := []struct {
		name          string
		currentGrants []accessGrant
	}{
		{
			name:          "non-empty",
			currentGrants: []accessGrant{{PrincipalType: "group", PrincipalID: "ops", Permission: "write"}},
		},
		{name: "nil"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantGrants := normalizeAccessGrants(tt.currentGrants)
			model := map[string]any{
				"id":            "llama-ops",
				"name":          "Llama Ops",
				"meta":          map[string]any{},
				"params":        map[string]any{},
				"is_active":     false,
				"access_grants": wantGrants,
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/models/model/update":
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						http.Error(w, "invalid JSON", http.StatusBadRequest)
						return
					}
					if _, supplied := body["access_grants"]; supplied {
						http.Error(w, "model spec update must omit access_grants", http.StatusBadRequest)
						return
					}
					if body["id"] != "llama-ops" || body["is_active"] != false {
						http.Error(w, "unexpected model active update", http.StatusBadRequest)
						return
					}
					_ = json.NewEncoder(w).Encode(model)
				case "/api/v1/models/model":
					_ = json.NewEncoder(w).Encode(model)
				default:
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
				}
			}))
			defer server.Close()

			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
			current := resourceState{
				Name:         "llama-ops",
				ID:           "llama-ops",
				Spec:         map[string]any{"id": "llama-ops", "name": "Llama Ops", "meta": map[string]any{}, "params": map[string]any{}, "is_active": true},
				AccessGrants: tt.currentGrants,
			}
			desired := manifestDoc("Model", "llama-ops", map[string]any{"id": "llama-ops", "name": "Llama Ops", "meta": map[string]any{}, "params": map[string]any{}, "is_active": false}, desiredGrants)
			updated, err := (modelHandler{}).Update(context.Background(), app, globalOptions{}, current, desired)
			if err != nil {
				t.Fatalf("update model: %v; stderr=%s", err, errOut.String())
			}
			if !grantsEqual(updated.AccessGrants, wantGrants) {
				t.Fatalf("updated grants = %+v, want %+v", updated.AccessGrants, wantGrants)
			}
		})
	}
}

func TestModelManifestApplyUpdateAndRerun(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "model.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":{"description":"New managed description"},"params":{},"is_active":true},"access_grants":[{"principal_type":"group","principal_id":"example-users","permission":"read"}]}`)

	currentDescription := "Old managed description"
	currentGrants := []accessGrant{{PrincipalType: "group", PrincipalID: "legacy-ops", Permission: "write"}}
	desiredGrants := []accessGrant{{PrincipalType: "group", PrincipalID: "example-users", Permission: "read"}}
	listRequests := 0
	fetchRequests := 0
	updateRequests := 0
	accessUpdateRequests := 0
	mutationEndpoints := []string{}

	modelObject := func() map[string]any {
		return map[string]any{
			"id":   "llama-ops",
			"name": "Llama Ops",
			"meta": map[string]any{
				"description":       currentDescription,
				"capabilities":      nil,
				"knowledge":         nil,
				"profile_image_url": nil,
			},
			"params":        map[string]any{},
			"is_active":     true,
			"access_grants": currentGrants,
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/models/all":
			if r.Method != http.MethodGet || r.URL.RawQuery != "" {
				t.Fatalf("list request = %s %s", r.Method, r.URL.String())
			}
			listRequests++
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "other-model", "name": "Other", "meta": map[string]any{}, "params": map[string]any{}, "is_active": true},
				modelObject(),
			})
		case "/api/v1/models/model":
			if r.Method != http.MethodGet || r.URL.Query().Get("id") != "llama-ops" {
				t.Fatalf("model fetch = %s %s", r.Method, r.URL.String())
			}
			fetchRequests++
			_ = json.NewEncoder(w).Encode(modelObject())
		case "/api/v1/models/model/update":
			if r.Method != http.MethodPost {
				t.Fatalf("update method = %s, want POST", r.Method)
			}
			updateRequests++
			mutationEndpoints = append(mutationEndpoints, "update")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "invalid JSON", http.StatusBadRequest)
				return
			}
			if _, supplied := body["access_grants"]; supplied {
				http.Error(w, "spec update must omit access_grants", http.StatusBadRequest)
				return
			}
			meta, ok := body["meta"].(map[string]any)
			if !ok || stringValue(meta["description"]) != "New managed description" {
				http.Error(w, "missing updated description", http.StatusBadRequest)
				return
			}
			currentDescription = stringValue(meta["description"])
			_ = json.NewEncoder(w).Encode(modelObject())
		case "/api/v1/models/model/access/update":
			if r.Method != http.MethodPost {
				t.Fatalf("access update method = %s, want POST", r.Method)
			}
			accessUpdateRequests++
			mutationEndpoints = append(mutationEndpoints, "replace-grants")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "invalid JSON", http.StatusBadRequest)
				return
			}
			if body["id"] != "llama-ops" {
				http.Error(w, "wrong model id", http.StatusBadRequest)
				return
			}
			grantValues, ok := body["access_grants"].([]any)
			if !ok {
				http.Error(w, "access_grants must be a list", http.StatusUnprocessableEntity)
				return
			}
			decodedGrants, err := decodeAccessGrants(grantValues)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			updatedGrants := normalizeAccessGrants(decodedGrants)
			if !grantsEqual(updatedGrants, desiredGrants) {
				http.Error(w, "wrong declared access_grants", http.StatusBadRequest)
				return
			}
			currentGrants = updatedGrants
			_ = json.NewEncoder(w).Encode(modelObject())
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", manifest, "--output", "json"}); code != 0 {
		t.Fatalf("first apply code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"action": "update"`) || !strings.Contains(out.String(), `"action": "replace-grants"`) {
		t.Fatalf("first apply output = %q", out.String())
	}
	if updateRequests != 1 || accessUpdateRequests != 1 || fetchRequests != 2 {
		t.Fatalf("first apply request counts: update=%d access-update=%d fetch=%d", updateRequests, accessUpdateRequests, fetchRequests)
	}
	if got := strings.Join(mutationEndpoints, " -> "); got != "update -> replace-grants" {
		t.Fatalf("mutation endpoint order = %q, want %q", got, "update -> replace-grants")
	}
	if !grantsEqual(currentGrants, desiredGrants) {
		t.Fatalf("final grants = %#v, want %#v", currentGrants, desiredGrants)
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", manifest, "--output", "json"}); code != 0 {
		t.Fatalf("rerun apply code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"action": "unchanged"`) {
		t.Fatalf("rerun apply output = %q", out.String())
	}
	if updateRequests != 1 || accessUpdateRequests != 1 || fetchRequests != 2 {
		t.Fatalf("rerun mutated model: update=%d access-update=%d fetch=%d", updateRequests, accessUpdateRequests, fetchRequests)
	}
	if len(mutationEndpoints) != 2 {
		t.Fatalf("rerun mutation endpoints = %v, want no mutations after first apply", mutationEndpoints)
	}
	if listRequests != 2 {
		t.Fatalf("listRequests = %d, want 2", listRequests)
	}
}

func TestModelManifestApplyCreateUpdateDeleteAndGrants(t *testing.T) {
	dir := t.TempDir()
	model := filepath.Join(dir, "model.json")
	writeManifest(t, model, `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","base_model_id":"llama3","meta":{},"params":{},"is_active":false},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)

	deleted := false
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/models/all":
			if deleted {
				_, _ = io.WriteString(w, `[{"id":"llama-ops","name":"Llama Ops","meta":{},"params":{},"is_active":false}]`)
				return
			}
			_, _ = io.WriteString(w, `[{"id":"old-model","name":"Old","meta":{},"params":{},"is_active":true}]`)
		case "/api/v1/models/create":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create body: %v", err)
			}
			if body["id"] != "llama-ops" || body["name"] != "Llama Ops" || body["is_active"] != false || body["access_grants"] != nil {
				t.Fatalf("create body = %#v", body)
			}
			_, _ = io.WriteString(w, `{"id":"llama-ops","name":"Llama Ops","base_model_id":"llama3","meta":{},"params":{},"is_active":false,"access_grants":[]}`)
		case "/api/v1/models/model":
			if r.URL.Query().Get("id") != "llama-ops" {
				t.Fatalf("get query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"id":"llama-ops","name":"Llama Ops","base_model_id":"llama3","meta":{},"params":{},"is_active":false,"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
		case "/api/v1/models/model/access/update":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode access body: %v", err)
			}
			if body["id"] != "llama-ops" {
				t.Fatalf("access body = %#v", body)
			}
			_, _ = io.WriteString(w, `{"id":"llama-ops","name":"Llama Ops","base_model_id":"llama3","meta":{},"params":{},"is_active":false,"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
		case "/api/v1/models/model/delete":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode delete body: %v", err)
			}
			if body["id"] != "old-model" {
				t.Fatalf("delete body = %#v", body)
			}
			deleted = true
			_, _ = io.WriteString(w, `true`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "sync", "--scope", "models", "--yes", "--file", model}); code != 0 {
		t.Fatalf("sync code=%d stderr=%q", code, errOut.String())
	}
	for _, want := range []string{"POST /api/v1/models/create", "POST /api/v1/models/model/access/update", "POST /api/v1/models/model/delete"} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}
}

func TestFunctionManifestApplyReconcilesActiveState(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		exists, initial, desiredBool bool
	}{
		{"new inactive", false, true, false},
		{"active to inactive", true, true, false},
		{"inactive to active", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testFunctionManifestActivationReconciliation(t, tc.exists, tc.initial, tc.desiredBool)
		})
	}
}

func testFunctionManifestActivationReconciliation(t *testing.T, exists bool, initialActive bool, desiredActive bool) {
	t.Helper()
	wasExisting := exists
	manifest := filepath.Join(t.TempDir(), "function.json")
	writeManifest(t, manifest, fmt.Sprintf(`{"apiVersion":"oictl.openwebui/v1","kind":"Function","metadata":{"name":"fn_a"},"spec":{"id":"fn_a","name":"Fn","content":"print(1)","meta":{},"is_active":%t}}`, desiredActive))

	active := initialActive
	createCount := 0
	updateCount := 0
	toggleCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFunction := func() {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "fn_a", "name": "Fn", "content": "print(1)", "meta": map[string]any{}, "is_active": active})
		}
		switch r.URL.Path {
		case "/api/v1/functions/list":
			if !exists {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "fn_a", "name": "Fn", "content": "print(1)", "meta": map[string]any{}, "is_active": active}})
		case "/api/v1/functions/create":
			createCount++
			exists = true
			active = true // Open WebUI creates Functions active even when FunctionForm says false.
			assertFunctionManifestActivePayload(t, r, desiredActive)
			writeFunction()
		case "/api/v1/functions/id/fn_a/update":
			updateCount++
			assertFunctionManifestActivePayload(t, r, desiredActive)
			writeFunction() // FunctionForm is accepted, but Open WebUI leaves activation unchanged.
		case "/api/v1/functions/id/fn_a/toggle":
			if r.Method != http.MethodPost {
				t.Fatalf("toggle method = %s, want POST", r.Method)
			}
			toggleCount++
			active = !active
			writeFunction()
		case "/api/v1/functions/id/fn_a":
			writeFunction()
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", manifest}); code != 0 {
		t.Fatalf("apply code=%d stderr=%q", code, errOut.String())
	}
	if active != desiredActive {
		t.Fatalf("active = %t after apply, want %t", active, desiredActive)
	}
	if toggleCount != 1 {
		t.Fatalf("toggle count = %d, want 1", toggleCount)
	}
	wantCreateCount, wantUpdateCount := 1, 0
	if wasExisting {
		wantCreateCount, wantUpdateCount = 0, 1
	}
	if createCount != wantCreateCount || updateCount != wantUpdateCount {
		t.Fatalf("create count = %d, update count = %d; want %d and %d", createCount, updateCount, wantCreateCount, wantUpdateCount)
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", manifest}); code != 0 {
		t.Fatalf("convergence diff code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "UNCHANGED Function/fn_a") {
		t.Fatalf("convergence diff = %q", out.String())
	}
	if toggleCount != 1 {
		t.Fatalf("convergence diff toggled Function: count=%d", toggleCount)
	}
}

func assertFunctionManifestActivePayload(t *testing.T, r *http.Request, desired bool) {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatalf("decode FunctionForm: %v", err)
	}
	if body["is_active"] != desired {
		t.Fatalf("FunctionForm is_active = %#v, want %t", body["is_active"], desired)
	}
}

func TestAdditionalManifestKindsApplyUseExpectedEndpoints(t *testing.T) {
	dir := t.TempDir()
	channel := filepath.Join(dir, "channel.json")
	function := filepath.Join(dir, "function.json")
	group := filepath.Join(dir, "group.json")
	knowledge := filepath.Join(dir, "knowledge.json")
	skill := filepath.Join(dir, "skill.json")
	tool := filepath.Join(dir, "tool.json")
	writeManifest(t, channel, `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"channel-a"},"spec":{"name":"Channel A"},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
	writeManifest(t, function, `{"apiVersion":"oictl.openwebui/v1","kind":"Function","metadata":{"name":"fn_a"},"spec":{"id":"fn_a","name":"Fn","content":"print(1)","meta":{}}}`)
	writeManifest(t, group, `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"group-a"},"spec":{"id":"group-a","name":"Group A","description":"Example group"}}`)
	writeManifest(t, knowledge, `{"apiVersion":"oictl.openwebui/v1","kind":"Knowledge","metadata":{"name":"kb"},"spec":{"name":"kb","description":"new"}}`)
	writeManifest(t, skill, `{"apiVersion":"oictl.openwebui/v1","kind":"Skill","metadata":{"name":"skill-a"},"spec":{"id":"skill-a","name":"Skill A","content":"Do work"},"access_grants":[{"principal_type":"group","principal_id":"ops","permission":"write"}]}`)
	writeManifest(t, tool, `{"apiVersion":"oictl.openwebui/v1","kind":"Tool","metadata":{"name":"hammer"},"spec":{"id":"hammer","name":"hammer","content":"new","meta":{}},"access_grants":[]}`)

	seen := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.Method+" "+r.URL.Path] = true
		switch r.URL.Path {
		case "/api/v1/channels/list", "/api/v1/functions/list", "/api/v1/groups/", "/api/v1/tools/list":
			_, _ = io.WriteString(w, `[]`)
		case "/api/v1/skills/list":
			_, _ = io.WriteString(w, `{"items":[],"total":0}`)
		case "/api/v1/knowledge/":
			_, _ = io.WriteString(w, `{"items":[{"id":"kb-id","name":"kb","description":"old"}],"total":1}`)
		case "/api/v1/knowledge/kb-id", "/api/v1/knowledge/kb-id/update":
			_, _ = io.WriteString(w, `{"id":"kb-id","name":"kb","description":"new"}`)
		case "/api/v1/channels/create":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode channel create: %v", err)
			}
			if body["name"] != "Channel A" || body["access_grants"] == nil {
				t.Fatalf("channel create body = %#v", body)
			}
			_, _ = io.WriteString(w, `{"id":"channel-a","name":"Channel A","access_grants":[]}`)
		case "/api/v1/channels/channel-a", "/api/v1/channels/channel-a/update":
			_, _ = io.WriteString(w, `{"id":"channel-a","name":"Channel A","access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
		case "/api/v1/functions/create":
			_, _ = io.WriteString(w, `{"id":"fn_a","name":"Fn","content":"print(1)"}`)
		case "/api/v1/functions/id/fn_a":
			_, _ = io.WriteString(w, `{"id":"fn_a","name":"Fn","content":"print(1)"}`)
		case "/api/v1/groups/create":
			_, _ = io.WriteString(w, `{"id":"group-a","name":"Group A","description":"Example group"}`)
		case "/api/v1/groups/id/group-a":
			_, _ = io.WriteString(w, `{"id":"group-a","name":"Group A","description":"Example group"}`)
		case "/api/v1/skills/create":
			_, _ = io.WriteString(w, `{"id":"skill-a","name":"Skill A","content":"Do work","access_grants":[]}`)
		case "/api/v1/skills/id/skill-a":
			_, _ = io.WriteString(w, `{"id":"skill-a","name":"Skill A","content":"Do work","access_grants":[{"principal_type":"group","principal_id":"ops","permission":"write"}]}`)
		case "/api/v1/skills/id/skill-a/access/update":
			_, _ = io.WriteString(w, `{"id":"skill-a","name":"Skill A","content":"Do work","access_grants":[{"principal_type":"group","principal_id":"ops","permission":"write"}]}`)
		case "/api/v1/tools/create", "/api/v1/tools/id/tool-id", "/api/v1/tools/id/tool-id/access/update":
			_, _ = io.WriteString(w, `{"id":"tool-id","name":"hammer","content":"new","access_grants":[]}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
		t.Fatalf("apply code=%d stderr=%q", code, errOut.String())
	}
	for _, want := range []string{
		"POST /api/v1/channels/create", "POST /api/v1/channels/channel-a/update",
		"POST /api/v1/functions/create", "GET /api/v1/functions/id/fn_a",
		"POST /api/v1/groups/create", "GET /api/v1/groups/id/group-a",
		"POST /api/v1/knowledge/kb-id/update", "GET /api/v1/knowledge/kb-id",
		"POST /api/v1/skills/create", "POST /api/v1/skills/id/skill-a/access/update",
		"POST /api/v1/tools/create", "GET /api/v1/tools/id/tool-id", "POST /api/v1/tools/id/tool-id/access/update",
	} {
		if !seen[want] {
			t.Fatalf("missing endpoint %s in %#v", want, seen)
		}
	}
}

func TestChannelGrantReplacementUsesChannelUpdatePayload(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "channel.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"channel-a"},"spec":{"name":"Channel New"},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)

	channelName := "Channel Old"
	channelGrants := any([]map[string]any{{"principal_type": "group", "principal_id": "ops", "permission": "read"}})
	updates := []string{}
	writeChannel := func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "channel-a", "name": channelName, "access_grants": channelGrants})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/channels/list":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "channel-a", "name": channelName, "access_grants": channelGrants, "created_at": 1}})
		case "/api/v1/channels/channel-a/update":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode channel update: %v", err)
			}
			if body["created_at"] != nil {
				t.Fatalf("channel update included server metadata: %#v", body)
			}
			if grants, ok := body["access_grants"]; ok {
				updates = append(updates, "replace-grants")
				channelGrants = grants
			} else {
				updates = append(updates, "update")
			}
			if name, ok := body["name"].(string); ok {
				channelName = name
			}
			writeChannel(w)
		case "/api/v1/channels/channel-a":
			writeChannel(w)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", manifest}); code != 0 {
		t.Fatalf("apply code=%d stderr=%q", code, errOut.String())
	}
	if len(updates) != 2 || updates[0] != "replace-grants" || updates[1] != "replace-grants" {
		t.Fatalf("channel update order = %v", updates)
	}
	if channelName != "Channel New" {
		t.Fatalf("channel name = %q", channelName)
	}
	wantGrants := []accessGrant{{PrincipalType: "user", PrincipalID: "*", Permission: "read"}}
	decodedGrants, _ := decodeAccessGrants(channelGrants)
	if got := normalizeAccessGrants(decodedGrants); !grantsEqual(wantGrants, got) {
		t.Fatalf("channel grants = %#v", got)
	}
}

func TestTerminalServerConnectionManifestPlanApplyAndGrantPreservation(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, filepath.Join(dir, "new.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"TerminalServerConnection","metadata":{"name":"new-shell"},"spec":{"id":"new-shell","url":"https://new","path":"/ws"},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
	writeManifest(t, filepath.Join(dir, "ops.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"TerminalServerConnection","metadata":{"name":"ops-shell"},"spec":{"url":"https://new-ops","config":{"keep":true}},"access_grants":[{"principal_type":"group","principal_id":"ops","permission":"write"}]}`)
	writeManifest(t, filepath.Join(dir, "preserve.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"TerminalServerConnection","metadata":{"name":"preserve"},"spec":{"url":"https://preserve-new"}}`)
	writeManifest(t, filepath.Join(dir, "same.json"), `{"apiVersion":"oictl.openwebui/v1","kind":"TerminalServerConnection","metadata":{"name":"same"},"spec":{"url":"https://same"},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)

	connections := []map[string]any{
		{
			"id":   "ops-shell",
			"name": "Ops Shell",
			"url":  "https://old-ops",
			"config": map[string]any{
				"keep":          true,
				"access_grants": []any{map[string]any{"principal_type": "group", "principal_id": "old", "permission": "read"}},
			},
		},
		{
			"id":   "preserve",
			"name": "Preserve",
			"url":  "https://preserve-old",
			"config": map[string]any{
				"access_grants": []any{map[string]any{"principal_type": "group", "principal_id": "keep", "permission": "read"}},
			},
		},
		{
			"id":   "same",
			"name": "Same",
			"url":  "https://same",
			"config": map[string]any{
				"access_grants": []any{map[string]any{"principal_type": "user", "principal_id": "*", "permission": "read"}},
			},
		},
		{"id": "remote-only", "name": "Remote Only", "url": "https://remote"},
	}
	postCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/configs/terminal_servers" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{terminalServerConnectionsKey: connections, "OTHER": map[string]any{"keep": true}})
		case http.MethodPost:
			postCount++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode terminal config post: %v", err)
			}
			if _, ok := body["OTHER"].(map[string]any); !ok {
				t.Fatalf("unknown config missing from post: %#v", body)
			}
			encoded, _ := json.Marshal(body[terminalServerConnectionsKey])
			if err := json.Unmarshal(encoded, &connections); err != nil {
				t.Fatalf("decode posted connections: %v", err)
			}
			_ = json.NewEncoder(w).Encode(body)
		default:
			t.Fatalf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "diff", "--directory", dir}); code != 0 {
		t.Fatalf("diff code=%d stderr=%q", code, errOut.String())
	}
	for _, want := range []string{"CREATE TerminalServerConnection/new-shell", "UPDATE TerminalServerConnection/ops-shell", "REPLACE-GRANTS TerminalServerConnection/ops-shell", "UPDATE TerminalServerConnection/preserve", "UNCHANGED TerminalServerConnection/same"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("diff missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code != 0 {
		t.Fatalf("apply code=%d stderr=%q", code, errOut.String())
	}
	if postCount == 0 {
		t.Fatal("apply did not post terminal server config")
	}
	byID := map[string]map[string]any{}
	for _, conn := range connections {
		byID[stringValue(conn["id"])] = conn
	}
	newGrants, err := terminalServerAccessGrants(byID["new-shell"])
	if err != nil || byID["new-shell"] == nil || byID["new-shell"]["id"] != "new-shell" || byID["new-shell"]["url"] != "https://new" || len(newGrants) != 1 {
		t.Fatalf("new connection = %#v grants=%+v err=%v", byID["new-shell"], newGrants, err)
	}
	if _, synthesizedName := byID["new-shell"]["name"]; synthesizedName {
		t.Fatalf("new connection synthesized omitted name: %#v", byID["new-shell"])
	}
	opsGrants, err := terminalServerAccessGrants(byID["ops-shell"])
	if err != nil || byID["ops-shell"]["url"] != "https://new-ops" || len(opsGrants) != 1 || opsGrants[0].PrincipalID != "ops" {
		t.Fatalf("updated ops connection = %#v grants=%+v err=%v", byID["ops-shell"], opsGrants, err)
	}
	if grants, err := terminalServerAccessGrants(byID["preserve"]); err != nil || len(grants) != 1 || grants[0].PrincipalID != "keep" {
		t.Fatalf("preserved grants = %#v err=%v", grants, err)
	}
	if byID["remote-only"] == nil {
		t.Fatalf("remote-only terminal server was pruned: %#v", byID)
	}
}

func TestManifestModelDeleteConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		remains     bool
		wantError   bool
	}{{"false", "false", true, true}, {"true but remains", "true", true, true}, {"confirmed", "true", false, false}, {"invalid", "{}", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					_, _ = w.Write([]byte(tc.reply))
					return
				}
				items := []any{}
				if tc.remains {
					items = append(items, map[string]any{"id": "model"})
				}
				_ = json.NewEncoder(w).Encode(items)
			})
			err := (modelHandler{}).Delete(context.Background(), app, globalOptions{}, resourceState{ID: "model"})
			if (err != nil) != tc.wantError {
				t.Fatalf("err=%v wantError=%v", err, tc.wantError)
			}
		})
	}
}

func TestManifestEssentialFormsLifecycle(t *testing.T) {
	for _, kind := range []string{"Tool", "Function", "Prompt"} {
		t.Run(kind, func(t *testing.T) {
			var remote map[string]any
			mutations := 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					var form map[string]any
					_ = json.NewDecoder(r.Body).Decode(&form)
					required := []string{"name", "content"}
					if kind == "Prompt" {
						required = append(required, "command")
					} else {
						required = append(required, "id", "meta")
					}
					for _, key := range required {
						if _, ok := form[key]; !ok {
							http.Error(w, "missing required "+key, 422)
							return
						}
					}
					mutations++
					remote = form
					if kind == "Prompt" {
						remote["id"] = "prompt-uuid"
					} else {
						meta := map[string]any{"description": nil, "manifest": map[string]any{}}
						if kind == "Tool" {
							meta["has_user_valves"] = false
						}
						for k, v := range form["meta"].(map[string]any) {
							meta[k] = v
						}
						remote["meta"] = meta
					}
					if kind == "Function" {
						remote["is_active"] = false
						remote["is_global"] = false
					}
				}
				if strings.HasSuffix(r.URL.Path, "/list") {
					items := []any{}
					if remote != nil {
						summary := copySpec(remote)
						if kind == "Tool" {
							summary["content"] = nil
						}
						items = append(items, summary)
					}
					if kind == "Prompt" {
						_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "total": len(items)})
					} else {
						_ = json.NewEncoder(w).Encode(items)
					}
				} else {
					_ = json.NewEncoder(w).Encode(remote)
				}
			})
			spec := map[string]any{"name": "sample", "content": "source"}
			if kind == "Prompt" {
				spec["command"] = "sample"
			} else {
				spec["id"] = "sample"
				spec["meta"] = map[string]any{}
			}
			docs := []manifestDocument{{Kind: kind, APIVersion: manifestAPIVersion, Metadata: manifestMetadata{Name: "sample"}, Spec: spec}}
			if err := validateManifestDocument(&docs[0], manifestHandlers()); err != nil {
				t.Fatal(err)
			}
			apply := func() {
				t.Helper()
				plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply"); err != nil {
					t.Fatal(err)
				}
			}
			apply()
			apply()
			if mutations != 1 {
				t.Fatalf("second create/apply mutated: %d", mutations)
			}
			docs[0].Spec = map[string]any{"content": "changed"}
			apply()
			apply()
			if mutations != 2 {
				t.Fatalf("partial source update did not converge: %d", mutations)
			}
			if remote["name"] != "sample" {
				t.Fatalf("required name not preserved: %+v", remote)
			}
			docs[0].Spec = map[string]any{"name": "Renamed"}
			apply()
			apply()
			if mutations != 3 || remote["name"] != "Renamed" || remote["content"] != "changed" {
				t.Fatalf("omitted source was not preserved/convergent: %+v mutations=%d", remote, mutations)
			}
		})
	}
}

func TestManifestFunctionGlobalLifecycle(t *testing.T) {
	for _, stuck := range []bool{false, true} {
		t.Run(stringValue(stuck), func(t *testing.T) {
			remote := map[string]any{"id": "fn", "name": "Function", "content": "source", "meta": map[string]any{}, "is_active": false, "is_global": false}
			toggles, mutations := 0, 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					mutations++
					if strings.HasSuffix(r.URL.Path, "/toggle/global") {
						toggles++
						if !stuck {
							remote["is_global"] = !remote["is_global"].(bool)
						}
					} else {
						var form map[string]any
						_ = json.NewDecoder(r.Body).Decode(&form)
						for _, key := range []string{"id", "name", "content", "meta"} {
							if value, ok := form[key]; ok {
								remote[key] = value
							}
						}
					}
				}
				if strings.HasSuffix(r.URL.Path, "/list") {
					_ = json.NewEncoder(w).Encode([]any{remote})
				} else {
					_ = json.NewEncoder(w).Encode(remote)
				}
			})
			docs := []manifestDocument{{Kind: "Function", Metadata: manifestMetadata{Name: "fn"}, Spec: map[string]any{"name": "Function", "content": "source", "is_global": true}}}
			plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
			if err != nil {
				t.Fatal(err)
			}
			err = executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply")
			if stuck {
				if err == nil {
					t.Fatal("nonconvergent global toggle reported success")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if toggles != 1 || remote["is_global"] != true || remote["is_active"] != false {
				t.Fatalf("state=%+v toggles=%d", remote, toggles)
			}
			before := mutations
			plan, err = buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err = executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply"); err != nil {
				t.Fatal(err)
			}
			if mutations != before {
				t.Fatalf("second apply mutated %d -> %d", before, mutations)
			}
		})
	}
}

func TestManifestToolDeferredContent(t *testing.T) {
	remote := map[string]any{"id": "tool", "name": "Tool", "content": "old", "meta": map[string]any{}}
	details, mutations := 0, 0
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mutations++
			_ = json.NewDecoder(r.Body).Decode(&remote)
		}
		if r.URL.Path == "/api/v1/tools/list" {
			summary := copySpec(remote)
			summary["content"] = nil
			_ = json.NewEncoder(w).Encode([]any{summary})
		} else {
			details++
			_ = json.NewEncoder(w).Encode(remote)
		}
	})
	docs := []manifestDocument{{Kind: "Tool", Metadata: manifestMetadata{Name: "tool"}, Spec: map[string]any{"id": "tool", "name": "Tool", "content": "new", "meta": map[string]any{}}}}
	for apply := 0; apply < 2; apply++ {
		plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply"); err != nil {
			t.Fatal(err)
		}
	}
	if mutations != 1 || details < 2 {
		t.Fatalf("mutations=%d details=%d", mutations, details)
	}
}

func TestManifestChannelLifecycle(t *testing.T) {
	var remote map[string]any
	mutations := 0
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mutations++
			var form map[string]any
			_ = json.NewDecoder(r.Body).Decode(&form)
			if remote == nil {
				remote = map[string]any{"id": "channel-uuid"}
			}
			// ChannelForm is replacement-style, including nullable unmanaged fields.
			for _, key := range []string{"name", "description", "is_private", "data", "meta"} {
				remote[key] = form[key]
			}
			if r.URL.Path == "/api/v1/channels/create" {
				remote["name"] = strings.ToLower(stringValue(remote["name"]))
			}
			if value, ok := form["access_grants"]; ok {
				remote["access_grants"] = value
			}
		}
		switch r.URL.Path {
		case "/api/v1/channels/":
			_ = json.NewEncoder(w).Encode([]any{}) // Not a member.
		case "/api/v1/channels/list":
			items := []any{}
			if remote != nil {
				items = append(items, remote)
			}
			_ = json.NewEncoder(w).Encode(items)
		default:
			_ = json.NewEncoder(w).Encode(remote)
		}
	})
	docs := []manifestDocument{{Kind: "Channel", Metadata: manifestMetadata{Name: "ops-room"}, Spec: map[string]any{"name": "Ops Room", "description": "original", "is_private": true, "data": map[string]any{"keep": true}, "meta": map[string]any{"image": "keep"}}}}
	apply := func() {
		t.Helper()
		plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply"); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	apply()
	if mutations != 1 {
		t.Fatalf("second apply did not converge: mutations=%d", mutations)
	}
	if remote["name"] != "ops room" {
		t.Fatalf("creation did not lowercase the channel name: %+v", remote)
	}
	docs[0].Spec = map[string]any{"name": "Ops Room", "description": "changed"}
	apply()
	apply()
	if remote["name"] != "Ops Room" {
		t.Fatalf("update did not preserve the channel name verbatim: %+v", remote)
	}
	if mutations != 2 || remote["is_private"] != true || !jsonEqual(remote["data"], map[string]any{"keep": true}) || !jsonEqual(remote["meta"], map[string]any{"image": "keep"}) {
		t.Fatalf("partial update lost state: %+v mutations=%d", remote, mutations)
	}
	docs[0].AccessGrants = []accessGrant{{PrincipalType: "group", PrincipalID: "ops", Permission: "read"}}
	apply()
	apply()
	if mutations != 3 || remote["is_private"] != true || remote["description"] != "changed" {
		t.Fatalf("grant update lost state: %+v mutations=%d", remote, mutations)
	}
}

func TestManifestOmittedActivePreserved(t *testing.T) {
	for _, kind := range []string{"Model", "Skill"} {
		t.Run(kind, func(t *testing.T) {
			remote := map[string]any{"id": "sample", "name": "Old", "content": "source", "meta": map[string]any{}, "params": map[string]any{}, "is_active": false}
			mutations := 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					mutations++
					var form map[string]any
					_ = json.NewDecoder(r.Body).Decode(&form)
					remote["is_active"] = true
					for key, value := range form {
						remote[key] = value
					}
				}
				if strings.HasSuffix(r.URL.Path, "/list") {
					_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{remote}, "total": 1})
				} else if strings.HasSuffix(r.URL.Path, "/all") {
					_ = json.NewEncoder(w).Encode([]any{remote})
				} else {
					_ = json.NewEncoder(w).Encode(remote)
				}
			})
			spec := map[string]any{"id": "sample", "name": "New"}
			if kind == "Model" {
				spec["meta"] = map[string]any{}
				spec["params"] = map[string]any{}
			}
			docs := []manifestDocument{{Kind: kind, Metadata: manifestMetadata{Name: "sample"}, Spec: spec}}
			for apply := 0; apply < 2; apply++ {
				plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply"); err != nil {
					t.Fatal(err)
				}
			}
			if remote["is_active"] != false || mutations != 1 {
				t.Fatalf("stored=%+v mutations=%d", remote, mutations)
			}
			docs[0].Spec["is_active"] = true
			plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply"); err != nil {
				t.Fatal(err)
			}
			if remote["is_active"] != true {
				t.Fatalf("explicit activation not applied: %+v", remote)
			}
		})
	}
}

func TestManifestTerminalPreservesNestedACL(t *testing.T) {
	for _, config := range []any{map[string]any{"keep": false}, nil} {
		t.Run(stringValue(config), func(t *testing.T) {
			remote := map[string]any{"id": "term", "name": "term", "url": "http://terminal", "config": map[string]any{"keep": true, "access_grants": []accessGrant{{PrincipalType: "group", PrincipalID: "ops", Permission: "read"}}}}
			stored := map[string]any{"TERMINAL_SERVER_CONNECTIONS": []any{remote}, "ENABLE_TERMINAL_SERVER": true}
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					_ = json.NewDecoder(r.Body).Decode(&stored)
				}
				_ = json.NewEncoder(w).Encode(stored)
			})
			handler := terminalServerConnectionHandler{}
			current, err := handler.stateFromConnection(remote)
			if err != nil {
				t.Fatal(err)
			}
			desired := manifestDocument{Kind: "TerminalServerConnection", Metadata: manifestMetadata{Name: "term"}, Spec: map[string]any{"config": config}}
			updated, err := handler.Update(context.Background(), app, globalOptions{}, *current, desired)
			if err != nil {
				t.Fatal(err)
			}
			if !grantsEqual(updated.AccessGrants, current.AccessGrants) {
				t.Fatalf("ACL lost: %+v", updated)
			}
			plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, []manifestDocument{desired}, manifestHandlers(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Actions) != 1 || plan.Actions[0].Action != "unchanged" {
				t.Fatalf("second terminal apply did not converge: %+v", plan.Actions)
			}
		})
	}
}

// Managed grants already matching the plan must still be checked after content
// actions; otherwise a server-side side effect could be reported as success.
func TestManifestACLVerifiedAfterContent(t *testing.T) {
	remote := map[string]any{"id": "sample", "command": "sample", "name": "Sample", "content": "old", "access_grants": []accessGrant{{PrincipalType: "group", PrincipalID: "desired", Permission: "read"}}}
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			remote["content"] = "new"
			remote["access_grants"] = []accessGrant{}
		}
		if r.URL.Path == "/api/v1/prompts/list" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{remote}, "total": 1})
		} else {
			_ = json.NewEncoder(w).Encode(remote)
		}
	})
	doc := manifestDocument{Kind: "Prompt", Metadata: manifestMetadata{Name: "sample"}, Spec: map[string]any{"content": "new"}, AccessGrants: []accessGrant{{PrincipalType: "group", PrincipalID: "desired", Permission: "read"}}}
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, []manifestDocument{doc}, manifestHandlers(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "apply"); err == nil {
		t.Fatal("final ACL mismatch reported success after content mutation")
	}
}

func applyManifestTestPlan(t *testing.T, app *App, docs []manifestDocument, prune []string) manifestPlan {
	t.Helper()
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), prune)
	if err != nil {
		t.Fatal(err)
	}
	if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "sync"); err != nil {
		t.Fatal(err)
	}
	return plan
}

// Omitted ACL preserves storage; dedicated ACL writes replace storage.
func TestManifestACLFinalAuthority(t *testing.T) {
	for _, kind := range []string{"Prompt", "Tool"} {
		for _, managed := range []bool{true, false} {
			t.Run(kind+"/managed="+stringValue(managed), func(t *testing.T) {
				resource := strings.ToLower(kind) + "s"
				listPath := "/api/v1/" + resource + "/list"
				old := []accessGrant{{PrincipalType: "group", PrincipalID: "old", Permission: "read"}}
				if !managed {
					old = []accessGrant{{PrincipalType: "user", PrincipalID: "*", Permission: "read"}}
				}
				remote := map[string]any{"id": "sample", "command": "sample", "name": "Sample", "content": "old", "meta": map[string]any{}, "access_grants": old}
				var actions []string
				contentACL := false
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPost {
						var form map[string]any
						_ = json.NewDecoder(r.Body).Decode(&form)
						if strings.HasSuffix(r.URL.Path, "/access/update") {
							actions = append(actions, "grants")
							remote["access_grants"] = form["access_grants"]
						} else {
							actions = append(actions, "content")
							if grants, supplied := form["access_grants"]; supplied {
								contentACL = true
								filtered := []accessGrant{}
								decodedGrants, _ := decodeAccessGrants(grants)
								for _, grant := range decodedGrants {
									if grant.PrincipalID != "*" {
										filtered = append(filtered, grant)
									}
								}
								remote["access_grants"] = filtered
							}
							for _, key := range []string{"name", "content", "command", "meta"} {
								if v, ok := form[key]; ok {
									remote[key] = v
								}
							}
						}
					}
					if r.URL.Path == listPath {
						if kind == "Prompt" {
							_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{remote}, "total": 1})
						} else {
							_ = json.NewEncoder(w).Encode([]any{remote})
						}
					} else {
						_ = json.NewEncoder(w).Encode(remote)
					}
				})
				doc := manifestDocument{Kind: kind, Metadata: manifestMetadata{Name: "sample"}, Spec: map[string]any{"content": "new"}}
				if managed {
					doc.AccessGrants = []accessGrant{{PrincipalType: "group", PrincipalID: "new", Permission: "read"}}
				}
				applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
				want := old
				if managed {
					want = doc.AccessGrants
				}
				remoteGrants, _ := decodeAccessGrants(remote["access_grants"])
				if !grantsEqual(remoteGrants, want) {
					t.Fatalf("final ACL=%v want=%v actions=%v", remote["access_grants"], want, actions)
				}
				if contentACL {
					t.Fatal("ordinary content payload resubmitted ACL")
				}
				if managed && !jsonEqual(actions, []string{"content", "grants"}) {
					t.Fatalf("unsafe order: %v", actions)
				}
				if remote["content"] != "new" {
					t.Fatalf("source not persisted: %v", remote)
				}
				before := len(actions)
				applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
				if len(actions) != before {
					t.Fatalf("repeat apply mutated: %v", actions)
				}
			})
		}
	}
}

// Required strings are full-form replacements; omitted grants preserve storage.
func TestManifestRequiredPartialUpdates(t *testing.T) {
	for _, kind := range []string{"Group", "Knowledge"} {
		for _, field := range []string{"name", "description"} {
			t.Run(kind+"/"+field, func(t *testing.T) {
				resource := strings.ToLower(kind) + "s"
				if kind == "Knowledge" {
					resource = "knowledge"
				}
				remote := map[string]any{"id": "record-uuid", "name": "Existing name", "description": "Existing description", "permissions": map[string]any{"keep": true}, "access_grants": []accessGrant{{PrincipalType: "user", PrincipalID: "*", Permission: "read"}}}
				mutations := 0
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPost {
						mutations++
						var form map[string]any
						_ = json.NewDecoder(r.Body).Decode(&form)
						for _, required := range []string{"name", "description"} {
							if _, ok := form[required].(string); !ok {
								http.Error(w, "missing "+required, 422)
								return
							}
						}
						if _, supplied := form["access_grants"]; supplied {
							t.Error("unmanaged grants submitted")
						}
						remote["name"], remote["description"] = form["name"], form["description"]
					}
					if r.URL.Path == "/api/v1/knowledge/" {
						_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{remote}, "total": 1})
					} else if r.URL.Path == "/api/v1/"+resource+"/" {
						_ = json.NewEncoder(w).Encode([]any{remote})
					} else {
						_ = json.NewEncoder(w).Encode(remote)
					}
				})
				doc := manifestDocument{Kind: kind, Metadata: manifestMetadata{Name: "record-uuid"}, Spec: map[string]any{field: "Changed"}}
				applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
				omitted := "name"
				if field == "name" {
					omitted = "description"
				}
				if remote[omitted] != "Existing "+omitted {
					t.Fatalf("omitted %s overwritten: %v", omitted, remote)
				}
				applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
				if mutations != 1 {
					t.Fatalf("nonconvergent partial update: %d", mutations)
				}
			})
		}
	}
}

func TestManifestTerminalRenameStableReadback(t *testing.T) {
	remote := map[string]any{"id": "term", "name": "Old", "url": "https://terminal.example.com", "config": map[string]any{"keep": true, "access_grants": []accessGrant{{PrincipalType: "group", PrincipalID: "ops", Permission: "read"}}}}
	stored := map[string]any{"ENABLE_TERMINAL_SERVER": true, "TERMINAL_SERVER_CONNECTIONS": []any{remote}}
	mutations := 0
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mutations++
			_ = json.NewDecoder(r.Body).Decode(&stored)
		}
		_ = json.NewEncoder(w).Encode(stored)
	})
	handler := terminalServerConnectionHandler{}
	if aliasMatch, err := handler.Lookup(context.Background(), app, globalOptions{}, manifestDocument{Kind: "TerminalServerConnection", Metadata: manifestMetadata{Name: "Old"}, Spec: map[string]any{"name": "New"}}); err != nil || aliasMatch != nil {
		t.Fatalf("display-name alias matched connection: match=%+v err=%v", aliasMatch, err)
	}
	doc := manifestDocument{Kind: "TerminalServerConnection", Metadata: manifestMetadata{Name: "term"}, Spec: map[string]any{"name": "New"}}
	current, err := handler.Lookup(context.Background(), app, globalOptions{}, doc)
	if err != nil || current == nil {
		t.Fatalf("lookup=%v err=%v", current, err)
	}
	updated, err := handler.Update(context.Background(), app, globalOptions{}, *current, doc)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != "term" || updated.Spec["name"] != "New" || !grantsEqual(updated.AccessGrants, current.AccessGrants) {
		t.Fatalf("rename lost identity/ACL: %+v", updated)
	}
	applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
	if mutations != 1 {
		t.Fatalf("stable ID repeat mutated: %d", mutations)
	}
}

func TestManifestHandlerAndPrincipalResolverContracts(t *testing.T) {
	t.Run("group cache handles empty directory without refetching", func(t *testing.T) {
		requests := 0
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			requests++
			_, _ = io.WriteString(w, `[]`)
		})
		resolver := principalResolver{app: app}
		for i := 0; i < 3; i++ {
			if _, err := resolver.resolveGroupID(context.Background(), "name", "Missing"); err == nil || !strings.Contains(err.Error(), "could not be resolved") {
				t.Fatalf("resolveGroupID err = %v", err)
			}
		}
		if requests != 1 {
			t.Fatalf("groups fetched %d times, want 1", requests)
		}
	})

	t.Run("grantSelector and splitPrincipalRef edge cases", func(t *testing.T) {
		for _, tc := range []struct {
			grant    accessGrant
			wantKind string
			wantSel  string
		}{
			{accessGrant{PrincipalEmail: "a@example.test"}, "email", "a@example.test"},
			{accessGrant{PrincipalName: "Example"}, "name", "Example"},
			{accessGrant{PrincipalRef: "group:Example"}, "ref", "Example"},
			{accessGrant{PrincipalRef: "GROUP:Example"}, "ref", "GROUP:Example"},
			{accessGrant{PrincipalRef: "user:"}, "ref", ""},
			{accessGrant{PrincipalRef: "other:raw"}, "ref", "other:raw"},
			{accessGrant{PrincipalRef: "plain-ref"}, "ref", "plain-ref"},
			{accessGrant{}, "", ""},
		} {
			kind, sel := grantSelector(tc.grant)
			if kind != tc.wantKind || sel != tc.wantSel {
				t.Fatalf("grantSelector(%+v) = (%q, %q), want (%q, %q)", tc.grant, kind, sel, tc.wantKind, tc.wantSel)
			}
		}
	})

	t.Run("function toggle error paths", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			desired  map[string]any
			current  map[string]any
			response map[string]any
			wantErr  string
		}{
			{
				name:     "non-boolean is_active",
				desired:  map[string]any{"is_active": "yes"},
				response: map[string]any{"id": "fn_a", "is_active": false, "is_global": false},
				wantErr:  "Function spec.is_active must be a boolean",
			},
			{
				name:     "missing boolean is_active",
				desired:  map[string]any{"is_active": true},
				response: map[string]any{"id": "fn_a", "is_global": false},
				wantErr:  "Function response is missing boolean is_active",
			},
			{
				name:     "non-boolean is_global",
				desired:  map[string]any{"is_global": 1},
				response: map[string]any{"id": "fn_a", "is_active": false, "is_global": false},
				wantErr:  "Function spec.is_global must be a boolean",
			},
			{
				name:     "missing boolean is_global",
				desired:  map[string]any{"is_global": true},
				response: map[string]any{"id": "fn_a", "is_active": false},
				wantErr:  "Function response is missing boolean is_global",
			},
			{
				name:     "stuck is_active toggle",
				desired:  map[string]any{"is_active": true},
				response: map[string]any{"id": "fn_a", "is_active": false, "is_global": false},
				wantErr:  "Function activation did not converge: got is_active=false, want true",
			},
			{
				name:     "missing is_active after toggle",
				desired:  map[string]any{"is_active": true},
				current:  map[string]any{"id": "fn_a", "is_active": false, "is_global": false},
				response: map[string]any{"id": "fn_a", "is_global": false},
				wantErr:  "Function response is missing boolean is_active",
			},
			{
				name:     "stuck is_global toggle",
				desired:  map[string]any{"is_global": true},
				response: map[string]any{"id": "fn_a", "is_active": false, "is_global": false},
				wantErr:  "Function global state did not converge: want is_global=true",
			},
			{
				name:     "missing is_global after toggle",
				desired:  map[string]any{"is_global": true},
				current:  map[string]any{"id": "fn_a", "is_active": false, "is_global": false},
				response: map[string]any{"id": "fn_a", "is_active": false},
				wantErr:  "Function global state did not converge: want is_global=true",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewEncoder(w).Encode(tc.response)
				})
				h := manifestHandlers()["Function"].(functionHandler)
				start := tc.current
				if start == nil {
					start = tc.response
				}
				current := resourceState{ID: "fn_a", Spec: start}
				_, err := h.reconcileState(context.Background(), app, globalOptions{}, current, manifestDocument{Spec: tc.desired})
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			})
		}

		for _, tc := range []struct {
			name     string
			readback map[string]any
		}{
			{"CLI stuck is_global toggle", map[string]any{"id": "fn_a", "name": "Func", "content": "print(1)", "meta": map[string]any{}, "is_active": false, "is_global": false}},
			{"CLI missing is_global after toggle", map[string]any{"id": "fn_a", "name": "Func", "content": "print(1)", "meta": map[string]any{}, "is_active": false}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "fn.json")
				writeManifest(t, path, `{"apiVersion":"oictl.openwebui/v1","kind":"Function","metadata":{"name":"fn_a"},"spec":{"name":"Func","content":"print(1)","meta":{},"is_global":true}}`)
				toggled := false
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Method == http.MethodGet && r.URL.Path == "/api/v1/functions/list":
						_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "fn_a", "name": "Func"}})
					case r.Method == http.MethodGet && r.URL.Path == "/api/v1/functions/id/fn_a":
						if !toggled {
							_ = json.NewEncoder(w).Encode(map[string]any{"id": "fn_a", "name": "Func", "content": "print(1)", "meta": map[string]any{}, "is_active": false, "is_global": false})
							return
						}
						_ = json.NewEncoder(w).Encode(tc.readback)
					case r.Method == http.MethodPost && r.URL.Path == "/api/v1/functions/id/fn_a/update":
						_ = json.NewEncoder(w).Encode(map[string]any{"id": "fn_a", "name": "Func", "content": "print(1)", "meta": map[string]any{}, "is_active": false, "is_global": false})
					case r.Method == http.MethodPost && r.URL.Path == "/api/v1/functions/id/fn_a/toggle/global":
						toggled = true
						_ = json.NewEncoder(w).Encode(tc.readback)
					default:
						http.NotFound(w, r)
					}
				})
				var out, errOut bytes.Buffer
				app.out, app.err = &out, &errOut
				if code := app.Run(context.Background(), []string{"manifests", "apply", "--file", path}); code != 1 || !strings.Contains(errOut.String(), "Function global state did not converge: want is_global=true") {
					t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
				}
			})
		}
	})

	t.Run("writePlan empty and unsupported format", func(t *testing.T) {
		var buf bytes.Buffer
		if err := writePlan(&buf, manifestPlan{}, ""); err != nil || buf.String() != "No changes\n" {
			t.Fatalf("empty plan = %q err=%v", buf.String(), err)
		}
		if err := writePlan(&buf, manifestPlan{}, "xml"); err == nil || !strings.Contains(err.Error(), "unsupported output format") {
			t.Fatalf("invalid format err = %v", err)
		}
	})

	t.Run("canonical sync flags and rejection of removed aliases", func(t *testing.T) {
		dir := t.TempDir()
		writeManifest(t, filepath.Join(dir, "prompt.yaml"), "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: kept\nspec:\n  command: kept\n  content: hello\n")
		deleted := 0
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				deleted++
				_, _ = io.WriteString(w, `true`)
				return
			}
			_, _ = io.WriteString(w, `{"items":[{"id":"p1","command":"kept","name":"Kept","content":"hello"},{"id":"p2","command":"extra","name":"Extra","content":"bye"}],"total":2}`)
		})
		if code := app.Run(context.Background(), []string{"manifests", "sync", "--scope", "prompts", "--directory", dir, "--yes"}); code != 0 || deleted != 1 {
			t.Fatalf("canonical sync failed: code=%d deleted=%d err=%v", code, deleted, app.err)
		}

		ymlDir := t.TempDir()
		writeManifest(t, filepath.Join(ymlDir, "prompt.yml"), "apiVersion: oictl.openwebui/v1\nkind: Prompt\nmetadata:\n  name: kept\nspec:\n  command: kept\n  content: hello\n")
		for _, tc := range []struct {
			name string
			args []string
		}{
			{"removed --dir flag", []string{"manifests", "sync", "--scope", "prompts", "--dir", dir, "--yes"}},
			{"removed --confirm flag", []string{"manifests", "sync", "--scope", "prompts", "--directory", dir, "--confirm"}},
			{"removed singular scope", []string{"manifests", "sync", "--scope", "prompt", "--directory", dir, "--yes"}},
			{"removed .yml file extension", []string{"manifests", "diff", "--file", filepath.Join(ymlDir, "prompt.yml")}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				requests := 0
				rejectApp := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					requests++
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				})
				if code := rejectApp.Run(context.Background(), tc.args); code == 0 || requests != 0 {
					t.Fatalf("%s accepted: code=%d requests=%d err=%v", tc.name, code, requests, rejectApp.err)
				}
			})
		}
	})

	t.Run("lookup hydration boundaries across endpoint kinds", func(t *testing.T) {
		for _, tc := range []struct {
			kind          string
			wantDetailGet bool
		}{
			{"Function", true},
			{"Skill", true},
			{"Tool", true},
			{"Prompt", false},
			{"Group", false},
			{"Knowledge", false},
			{"Channel", false},
		} {
			t.Run(tc.kind, func(t *testing.T) {
				var paths []string
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					paths = append(paths, r.URL.Path)
					item := map[string]any{"id": "rec-1", "name": "rec-1", "command": "rec-1", "content": "body"}
					if r.URL.Path == "/api/v1/skills/list" || r.URL.Path == "/api/v1/knowledge/" || r.URL.Path == "/api/v1/prompts/list" {
						_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{item}, "total": 1})
						return
					}
					if strings.HasSuffix(r.URL.Path, "/list") || strings.HasSuffix(r.URL.Path, "/") {
						_ = json.NewEncoder(w).Encode([]any{item})
						return
					}
					_ = json.NewEncoder(w).Encode(item)
				})
				state, err := manifestHandlers()[tc.kind].Lookup(context.Background(), app, globalOptions{}, manifestDocument{Kind: tc.kind, Metadata: manifestMetadata{Name: "rec-1"}, Spec: map[string]any{}})
				if err != nil || state == nil || state.ID != "rec-1" {
					t.Fatalf("Lookup state=%+v err=%v paths=%v", state, err, paths)
				}
				gotDetail := len(paths) == 2
				if gotDetail != tc.wantDetailGet {
					t.Fatalf("%s lookup detail fetch=%v (paths=%v), want %v", tc.kind, gotDetail, paths, tc.wantDetailGet)
				}
			})
		}
	})

	t.Run("valve lookup null object and invalid json", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			body    string
			wantNil bool
			wantErr bool
		}{
			{"null", " null \n", true, false},
			{"object", `{"threshold":0.5}`, false, false},
			{"invalid", `{bad`, true, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, tc.body)
				})
				state, err := manifestHandlers()["FunctionValve"].Lookup(context.Background(), app, globalOptions{}, manifestDocument{Kind: "FunctionValve", Metadata: manifestMetadata{Name: "fn_a"}})
				if (err != nil) != tc.wantErr {
					t.Fatalf("err=%v wantErr=%v", err, tc.wantErr)
				}
				if (state == nil) != tc.wantNil {
					t.Fatalf("state=%+v wantNil=%v", state, tc.wantNil)
				}
			})
		}
	})

	t.Run("malformed POST responses fail closed instead of inventing desired state", func(t *testing.T) {
		handlers := manifestHandlers()
		t.Run("endpoint handler null body", func(t *testing.T) {
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, `null`)
			})
			doc := manifestDoc("Prompt", "p1", map[string]any{"command": "p1", "name": "P1", "content": "hi"}, nil)
			if _, err := handlers["Prompt"].Create(context.Background(), app, globalOptions{}, doc); err == nil {
				t.Fatal("null POST response accepted")
			}
		})
		t.Run("endpoint handler missing id", func(t *testing.T) {
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, `{"command":"p1","name":"P1","content":"hi"}`)
			})
			doc := manifestDoc("Prompt", "p1", map[string]any{"command": "p1", "name": "P1", "content": "hi"}, nil)
			if _, err := handlers["Prompt"].Create(context.Background(), app, globalOptions{}, doc); err == nil || !strings.Contains(err.Error(), "missing id") {
				t.Fatalf("err = %v, want missing id", err)
			}
		})
		t.Run("model handler null body", func(t *testing.T) {
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, `null`)
			})
			doc := manifestDoc("Model", "m1", map[string]any{"id": "m1", "name": "M1", "meta": map[string]any{}, "params": map[string]any{}}, nil)
			if _, err := handlers["Model"].Create(context.Background(), app, globalOptions{}, doc); err == nil {
				t.Fatal("null Model POST response accepted")
			}
		})
		t.Run("valve handler null body", func(t *testing.T) {
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, `null`)
			})
			doc := manifestDoc("ToolValve", "tool-1", map[string]any{"enabled": true}, nil)
			if _, err := handlers["ToolValve"].Create(context.Background(), app, globalOptions{}, doc); err == nil {
				t.Fatal("null valve POST response accepted")
			}
		})
		t.Run("terminal server handler malformed POST body", func(t *testing.T) {
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = io.WriteString(w, `{"TERMINAL_SERVER_CONNECTIONS":[]}`)
					return
				}
				_, _ = io.WriteString(w, `{"unexpected":true}`)
			})
			doc := manifestDoc("TerminalServerConnection", "term", map[string]any{"id": "term", "url": "https://terminal.example.com"}, nil)
			if _, err := handlers["TerminalServerConnection"].Create(context.Background(), app, globalOptions{}, doc); err == nil || !strings.Contains(err.Error(), "TERMINAL_SERVER_CONNECTIONS") {
				t.Fatalf("err = %v, want terminal server config decode error", err)
			}
		})
	})

	t.Run("synthetic unsupported delete and grant actions fail closed", func(t *testing.T) {
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			t.Fatalf("unexpected HTTP request %s %s", r.Method, r.URL.Path)
		})
		handlers := manifestHandlers()
		cur := resourceState{ID: "x"}
		if err := executeManifestPlan(context.Background(), app, globalOptions{}, manifestPlan{Actions: []planAction{
			{Action: "delete", Kind: "ToolValve", Name: "x", ID: "x", Current: &cur, Handler: handlers["ToolValve"]},
		}}, "sync"); err == nil || !strings.Contains(err.Error(), "do not support delete") {
			t.Fatalf("valve delete err = %v", err)
		}
		if err := executeManifestPlan(context.Background(), app, globalOptions{}, manifestPlan{Actions: []planAction{
			{Action: "delete", Kind: "TerminalServerConnection", Name: "x", ID: "x", Current: &cur, Handler: handlers["TerminalServerConnection"]},
		}}, "sync"); err == nil || !strings.Contains(err.Error(), "do not support delete") {
			t.Fatalf("terminal delete err = %v", err)
		}
		doc := manifestDocument{Kind: "Group", Metadata: manifestMetadata{Name: "x"}, AccessGrants: []accessGrant{}}
		if err := executeManifestPlan(context.Background(), app, globalOptions{}, manifestPlan{Actions: []planAction{
			{Action: "replace-grants", Kind: "Group", Name: "x", ID: "x", Current: &cur, Desired: &doc, Handler: handlers["Group"]},
		}}, "apply"); err == nil || !strings.Contains(err.Error(), "access grants are unsupported") {
			t.Fatalf("group replace-grants err = %v", err)
		}
	})

	t.Run("end-to-end apply and sync fail closed without mutation on malformed remote ACL", func(t *testing.T) {
		dir := t.TempDir()
		promptPath := filepath.Join(dir, "prompt.json")
		writeManifest(t, promptPath, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"hello"},"spec":{"command":"hello","name":"Hello","content":"hi"},"access_grants":[]}`)
		termPath := filepath.Join(dir, "terminal.json")
		writeManifest(t, termPath, `{"apiVersion":"oictl.openwebui/v1","kind":"TerminalServerConnection","metadata":{"name":"shell-a"},"spec":{"id":"shell-a","url":"https://a"},"access_grants":[]}`)

		for _, tc := range []struct {
			name    string
			args    []string
			body    string
			wantErr string
		}{
			{
				name:    "apply prompt empty remote grant",
				args:    []string{"manifests", "apply", "--file", promptPath},
				body:    `{"items":[{"id":"p1","command":"hello","name":"Hello","content":"old","access_grants":[{}]}],"total":1}`,
				wantErr: `access grant field "principal_type" is required`,
			},
			{
				name:    "sync prompt local selector in remote grant",
				args:    []string{"manifests", "sync", "--scope", "prompts", "--yes", "--file", promptPath},
				body:    `{"items":[{"id":"p1","command":"hello","name":"Hello","content":"old","access_grants":[{"principal_type":"group","principal_name":"Ops","permission":"read"}]}],"total":1}`,
				wantErr: "local selector field",
			},
			{
				name:    "apply terminal empty remote grant",
				args:    []string{"manifests", "apply", "--file", termPath},
				body:    `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","url":"https://a","config":{"access_grants":[{}]}}]}`,
				wantErr: `access grant field "principal_type" is required`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				mutations := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet {
						mutations++
						t.Errorf("unexpected mutation %s %s", r.Method, r.URL.Path)
					}
					_, _ = io.WriteString(w, tc.body)
				}))
				defer server.Close()

				app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
				code := app.Run(context.Background(), tc.args)
				if code == 0 || mutations != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.wantErr) {
					t.Fatalf("code=%d mutations=%d stdout=%q stderr=%q wantErr=%q", code, mutations, out.String(), errOut.String(), tc.wantErr)
				}
			})
		}
	})
}
