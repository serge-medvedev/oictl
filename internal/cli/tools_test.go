package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestToolsRequestsPayloadsRawExportAndForbiddenErrors(t *testing.T) {
	dir := t.TempDir()
	payload := dir + "/tool.json"
	if err := os.WriteFile(payload, []byte(`{"id":"weather_tool","name":"Weather","content":"class Tools: pass","meta":{"description":"Weather"}}`), 0o600); err != nil {
		t.Fatalf("write tool payload: %v", err)
	}
	accessPayload := dir + "/access.json"
	if err := os.WriteFile(accessPayload, []byte(`{"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`), 0o600); err != nil {
		t.Fatalf("write access payload: %v", err)
	}
	rawOut := dir + "/tools.json"
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-tools" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/tools/list":
			if r.Method != http.MethodGet {
				t.Fatalf("list method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"weather_tool","name":"Weather"}]`)
		case "/api/v1/tools/id/weather_tool":
			if r.Method != http.MethodGet {
				t.Fatalf("get method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"id":"weather_tool","name":"Weather"}`)
		case "/api/v1/tools/create":
			if r.Method != http.MethodPost || string(body) != `{"id":"weather_tool","name":"Weather","content":"class Tools: pass","meta":{"description":"Weather"}}` {
				t.Fatalf("create request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"weather_tool"}`)
		case "/api/v1/tools/id/weather_tool/update":
			if r.Method != http.MethodPost || string(body) != `{"name":"Updated","content":"class Tools: pass"}` {
				t.Fatalf("update request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"weather_tool","name":"Updated"}`)
		case "/api/v1/tools/id/weather_tool/access/update":
			if r.Method != http.MethodPost || string(body) != `{"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}` {
				t.Fatalf("access request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"weather_tool","access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
		case "/api/v1/tools/load/url":
			if r.Method != http.MethodPost || string(body) != `{"url":"https://example.invalid/weather.py"}` {
				t.Fatalf("load-url request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"name":"Weather","content":"class Tools: pass"}`)
		case "/api/v1/tools/id/weather_tool/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("delete method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		case "/api/v1/tools/export":
			if r.Method != http.MethodGet {
				t.Fatalf("export method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"weather_tool"}]`)
		case "/api/v1/tools/id/denied":
			http.Error(w, `{"detail":"forbidden"}`, http.StatusForbidden)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-tools"})
	for _, args := range [][]string{
		{"tools", "list"},
		{"tools", "get", "weather_tool"},
		{"tools", "create", "--file", payload},
		{"tools", "update", "weather_tool", "--data", `{"name":"Updated","content":"class Tools: pass"}`},
		{"tools", "access-update", "weather_tool", "--file", accessPayload},
		{"tools", "load-url", "--data", `{"url":"https://example.invalid/weather.py"}`},
		{"tools", "delete", "weather_tool"},
		{"tools", "export", "--out", rawOut},
	} {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
	}
	if body, err := os.ReadFile(rawOut); err != nil || string(body) != `[{"id":"weather_tool"}]` {
		t.Fatalf("raw export file = %q, err=%v", string(body), err)
	}
	for _, want := range []string{"GET /api/v1/tools/list", "GET /api/v1/tools/id/weather_tool", "POST /api/v1/tools/create", "POST /api/v1/tools/id/weather_tool/update", "POST /api/v1/tools/id/weather_tool/access/update", "POST /api/v1/tools/load/url", "DELETE /api/v1/tools/id/weather_tool/delete", "GET /api/v1/tools/export"} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"tools", "get", "denied"}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") || !strings.Contains(errOut.String(), "forbidden") {
		t.Fatalf("forbidden code=%d stderr=%q", code, errOut.String())
	}
}

func TestToolsManifestExportShapeFilesAndLoading(t *testing.T) {
	dir := t.TempDir()
	singleOut := dir + "/weather.json"
	manifestDir := dir + "/manifests"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/tools/id/weather_tool":
			_, _ = io.WriteString(w, `{"id":"weather_tool","name":"Weather","content":"class Tools: pass","meta":{"description":"Weather"},"user_id":"u1","specs":[{"name":"ignored"}],"created_at":1,"updated_at":2,"write_access":true,"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`)
		case "/api/v1/tools/export":
			_, _ = io.WriteString(w, `[{"id":"z_tool","name":"Z","content":"z","access_grants":[]},{"id":"weather/tool","name":"Weather","content":"class Tools: pass","meta":{"description":"Weather"},"created_at":1}]`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-tools"})
	if code := app.Run(context.Background(), []string{"tools", "export", "weather_tool", "--manifest", "--out", singleOut}); code != 0 {
		t.Fatalf("single export code=%d stderr=%q", code, errOut.String())
	}
	doc, err := readManifestDocument(singleOut)
	if err != nil {
		t.Fatalf("read single manifest: %v", err)
	}
	if doc.APIVersion != manifestAPIVersion || doc.Kind != "Tool" || doc.Metadata.Name != "weather_tool" {
		t.Fatalf("manifest identity = %#v", doc)
	}
	for _, want := range []string{"id", "name", "content", "meta"} {
		if _, ok := doc.Spec[want]; !ok {
			t.Fatalf("manifest spec missing %q: %#v", want, doc.Spec)
		}
	}
	for _, generated := range []string{"user_id", "specs", "created_at", "updated_at", "write_access"} {
		if _, ok := doc.Spec[generated]; ok {
			t.Fatalf("manifest spec included generated field %q: %#v", generated, doc.Spec)
		}
	}
	if doc.AccessGrants == nil || len(doc.AccessGrants) != 1 || doc.AccessGrants[0].PrincipalID != "*" {
		t.Fatalf("access grants = %+v", doc.AccessGrants)
	}

	errOut.Reset()
	if code := app.Run(context.Background(), []string{"tools", "export", "--manifest", "--directory", manifestDir}); code != 0 {
		t.Fatalf("directory export code=%d stderr=%q", code, errOut.String())
	}
	entries, err := os.ReadDir(manifestDir)
	if err != nil {
		t.Fatalf("read manifest dir: %v", err)
	}
	if len(entries) != 2 || entries[0].Name() != "weather_tool.json" || entries[1].Name() != "z_tool.json" {
		names := []string{}
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("manifest files = %v", names)
	}
	docs, err := loadManifestDocuments(manifestOptions{directories: []string{manifestDir}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load exported manifests: %v", err)
	}
	if len(docs) != 2 || docs[0].Kind != "Tool" || docs[1].Kind != "Tool" {
		t.Fatalf("loaded docs = %+v", docs)
	}
}

func TestToolsValidationErrorsDoNotContactServer(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()

	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"tools", "unknown"}, want: `unknown command "unknown"`},
		{args: []string{"tools", "get"}, want: "tool id is required"},
		{args: []string{"tools", "delete"}, want: "tool id is required"},
		{args: []string{"tools", "create"}, want: "a JSON payload is required"},
		{args: []string{"tools", "update", "weather_tool"}, want: "a JSON payload is required"},
		{args: []string{"tools", "access-update", "weather_tool"}, want: "a JSON payload is required"},
		{args: []string{"tools", "load-url"}, want: "a JSON payload is required"},
		{args: []string{"tools", "export", "--manifest"}, want: "--directory is required"},
	}
	for _, tt := range tests {
		app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-tools"})
		before := requests
		if code := app.Run(context.Background(), tt.args); code == 0 {
			t.Fatalf("%v exit code = 0, want non-zero", tt.args)
		}
		if out.Len() != 0 {
			t.Fatalf("%v stdout = %q, want empty", tt.args, out.String())
		}
		if !strings.Contains(errOut.String(), tt.want) {
			t.Fatalf("%v stderr missing %q:\n%s", tt.args, tt.want, errOut.String())
		}
		if requests != before {
			t.Fatalf("%v contacted server", tt.args)
		}
	}
}

func TestToolManifestExportAndAccessGrants(t *testing.T) {
	t.Run("toolManifestFromObject access_grants edge cases", func(t *testing.T) {
		cases := []struct {
			name     string
			raw      string
			wantErr  string
			hasField bool
			wantLen  int
		}{
			{"omitted", `{"id":"t1","name":"Tool"}`, "", false, 0},
			{"null", `{"id":"t1","access_grants":null}`, "", true, 0},
			{"empty", `{"id":"t1","access_grants":[]}`, "", true, 0},
			{"resolved with server metadata", `{"id":"t1","access_grants":[{"id":"g1","principal_type":"user","principal_id":"u1","permission":"read"},{"principal_type":"user","principal_id":"u1","permission":"read"}]}`, "", true, 1},
			{"local selector field rejected", `{"id":"t1","access_grants":[{"principal_type":"user","principal_ref":"user:a@example.test","permission":"write"}]}`, "decode tool access_grants:", false, 0},
			{"missing principal_id rejected", `{"id":"t1","access_grants":[{"principal_type":"user","permission":"read"}]}`, "decode tool access_grants:", false, 0},
			{"invalid principal_type rejected", `{"id":"t1","access_grants":[{"principal_type":"org","principal_id":"o1","permission":"read"}]}`, "decode tool access_grants:", false, 0},
			{"invalid permission rejected", `{"id":"t1","access_grants":[{"principal_type":"user","principal_id":"u1","permission":"admin"}]}`, "decode tool access_grants:", false, 0},
			{"null element", `{"id":"t1","access_grants":[null]}`, "decode tool access_grants:", false, 0},
			{"non-array", `{"id":"t1","access_grants":"bad"}`, "decode tool access_grants:", false, 0},
			{"object instead of array", `{"id":"t1","access_grants":{}}`, "decode tool access_grants:", false, 0},
			{"non-object element", `{"id":"t1","access_grants":["bad"]}`, "decode tool access_grants:", false, 0},
			{"non-string field", `{"id":"t1","access_grants":[{"principal_type":123,"principal_id":"u1","permission":"read"}]}`, "decode tool access_grants:", false, 0},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var tool map[string]any
				if err := json.Unmarshal([]byte(tc.raw), &tool); err != nil {
					t.Fatal(err)
				}
				body, id, err := toolManifestFromObject(tool)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("err=%v want substring %q", err, tc.wantErr)
					}
					return
				}
				if err != nil || id != "t1" {
					t.Fatalf("id=%q err=%v", id, err)
				}
				var decoded map[string]json.RawMessage
				if err := json.Unmarshal(body, &decoded); err != nil {
					t.Fatal(err)
				}
				rawGrants, ok := decoded["access_grants"]
				if ok != tc.hasField {
					t.Fatalf("has access_grants=%t want=%t body=%s", ok, tc.hasField, body)
				}
				if tc.hasField {
					var grants []accessGrant
					if err := json.Unmarshal(rawGrants, &grants); err != nil || len(grants) != tc.wantLen {
						t.Fatalf("grants=%+v err=%v wantLen=%d", grants, err, tc.wantLen)
					}
				}
			})
		}
	})

	t.Run("decodeToolExport accepts native JSON arrays only", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			body    string
			wantLen int
			wantErr string
		}{
			{"empty array", `[]`, 0, ""},
			{"native array", `[{"id":"a"},{"id":"b"}]`, 2, ""},
			{"tools envelope rejected", `{"tools":[{"id":"a"},{"id":"b"}]}`, 0, "tools export response must be a JSON array"},
			{"items envelope rejected", `{"items":[{"id":"a"}]}`, 0, "tools export response must be a JSON array"},
			{"data envelope rejected", `{"data":[{"id":"a"}]}`, 0, "tools export response must be a JSON array"},
			{"results envelope rejected", `{"results":[{"id":"a"}]}`, 0, "tools export response must be a JSON array"},
			{"single object rejected", `{"id":"a"}`, 0, "tools export response must be a JSON array"},
			{"null rejected", `null`, 0, "tools export response must be a JSON array"},
			{"scalar rejected", `true`, 0, "tools export response must be a JSON array"},
			{"null element rejected", `[null]`, 0, "tools export entries must be JSON objects"},
			{"non-object element rejected", `["bad"]`, 0, "decode tools export:"},
			{"invalid json", `{`, 0, "decode tools export:"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rows, err := decodeToolExport([]byte(tc.body))
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("err=%v want %q", err, tc.wantErr)
					}
					return
				}
				if err != nil || len(rows) != tc.wantLen {
					t.Fatalf("rows=%v err=%v wantLen=%d", rows, err, tc.wantLen)
				}
			})
		}
	})
}
