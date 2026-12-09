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

func TestModelGetMapsToModelEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/model" || r.URL.Query().Get("id") != "model-a" {
			t.Fatalf("request = %s", r.URL.String())
		}
		_, _ = io.WriteString(w, `{"id":"model-a"}`)
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	if code := app.Run(context.Background(), []string{"models", "get", "model-a"}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
}

func TestImperativeModelCreateAndUpdateEndpointsArePreserved(t *testing.T) {
	payload := t.TempDir() + "/model.json"
	if err := os.WriteFile(payload, []byte(`{"name":"Llama Ops"}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	importPayload := t.TempDir() + "/models-import.json"
	if err := os.WriteFile(importPayload, []byte(`{"models":[{"id":"imported","name":"Imported"}]}`), 0o600); err != nil {
		t.Fatalf("write import payload: %v", err)
	}
	syncPayload := t.TempDir() + "/models-sync.json"
	if err := os.WriteFile(syncPayload, []byte(`{"models":[{"id":"synced","name":"Synced"}]}`), 0o600); err != nil {
		t.Fatalf("write sync payload: %v", err)
	}
	seen := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.Method+" "+r.URL.Path] = true
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/models/create":
			if r.Method != http.MethodPost || string(body) != `{"name":"Llama Ops"}` {
				t.Errorf("create request = %s %s body=%q", r.Method, r.URL.Path, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"created"}`)
		case "/api/v1/models/import":
			if r.Method != http.MethodPost || string(body) != `{"models":[{"id":"imported","name":"Imported"}]}` {
				t.Errorf("import request = %s %s body=%q", r.Method, r.URL.Path, string(body))
			}
			_, _ = io.WriteString(w, `[{"id":"imported"}]`)
		case "/api/v1/models/sync":
			if r.Method != http.MethodPost || string(body) != `{"models":[{"id":"synced","name":"Synced"}]}` {
				t.Errorf("sync request = %s %s body=%q", r.Method, r.URL.Path, string(body))
			}
			_, _ = io.WriteString(w, `[{"id":"synced"}]`)
		case "/api/v1/models/model/update":
			if r.Method != http.MethodPost || !strings.Contains(string(body), `"id":"model-a"`) || !strings.Contains(string(body), `"name":"Llama Ops"`) {
				t.Errorf("update request = %s %s body=%q", r.Method, r.URL.Path, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"model-a"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	if code := app.Run(context.Background(), []string{"models", "create", "--file", payload}); code != 0 {
		t.Fatalf("create exit code = %d; stderr=%q", code, errOut.String())
	}
	if code := app.Run(context.Background(), []string{"models", "import", "--file", importPayload}); code != 0 {
		t.Fatalf("import exit code = %d; stderr=%q", code, errOut.String())
	}
	if code := app.Run(context.Background(), []string{"models", "sync", "--file", syncPayload}); code != 0 {
		t.Fatalf("sync exit code = %d; stderr=%q", code, errOut.String())
	}
	if code := app.Run(context.Background(), []string{"models", "update", "model-a", "--file", payload}); code != 0 {
		t.Fatalf("update exit code = %d; stderr=%q", code, errOut.String())
	}
	for _, want := range []string{"POST /api/v1/models/create", "POST /api/v1/models/import", "POST /api/v1/models/sync", "POST /api/v1/models/model/update"} {
		if !seen[want] {
			t.Fatalf("missing %s in %#v", want, seen)
		}
	}
}

func TestModelsExportWritesOutFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/export" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		_, _ = io.WriteString(w, `[{"id":"a"}]`)
	}))
	defer server.Close()
	outPath := t.TempDir() + "/models.json"

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	if code := app.Run(context.Background(), []string{"models", "export", "--out", outPath}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
	body, err := os.ReadFile(outPath)
	if err != nil || string(body) != `[{"id":"a"}]` {
		t.Fatalf("output file = %q, err=%v", string(body), err)
	}
}

func TestModelDeletePreservesHTTP401WithoutReclassification(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		body         string
		want, reject []string
	}{
		{
			name:   "openwebui not found detail stays 401",
			args:   []string{"models", "delete", "missing-model", "--output", "json"},
			body:   `{"detail":"We could not find what you're looking for :/"}`,
			want:   []string{"401 Unauthorized", "We could not find what you're looking for :/"},
			reject: []string{`model "missing-model" not found`},
		},
		{
			name:   "literal not found detail stays 401",
			args:   []string{"models", "delete", "missing-model"},
			body:   `{"detail":"Model not found"}`,
			want:   []string{"401 Unauthorized", "Model not found"},
			reject: []string{`model "missing-model" not found`},
		},
		{
			name:   "authorization failure redacts token",
			args:   []string{"models", "delete", "model-a"},
			body:   `{"detail":"Not authenticated sk-models"}`,
			want:   []string{"401 Unauthorized", "<redacted>"},
			reject: []string{"sk-models", `model "model-a" not found`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "sk-models"})
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/models/model/delete" {
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
				}
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Status:     "401 Unauthorized",
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
				}, nil
			})}
			if code := app.Run(context.Background(), tc.args); code == 0 {
				t.Fatalf("delete code=0 stdout=%q stderr=%q", out.String(), errOut.String())
			}
			if out.Len() != 0 {
				t.Fatalf("delete stdout=%q, want empty", out.String())
			}
			if strings.Count(errOut.String(), "401 Unauthorized") != 1 {
				t.Fatalf("delete stderr status count != 1: %q", errOut.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(errOut.String(), want) {
					t.Fatalf("delete stderr=%q missing %q", errOut.String(), want)
				}
			}
			for _, reject := range tc.reject {
				if strings.Contains(errOut.String(), reject) {
					t.Fatalf("delete stderr=%q unexpectedly contained %q", errOut.String(), reject)
				}
			}
		})
	}
}

func TestModelCreateForwardsSuppliedBodyVerbatim(t *testing.T) {
	t.Run("missing payload fails locally", func(t *testing.T) {
		app, calls := coreTestApp(t, `{"id":"created"}`)
		var diagnostics strings.Builder
		app.err = &diagnostics
		if code := app.Run(context.Background(), []string{"models", "create"}); code == 0 || *calls != 0 || !strings.Contains(diagnostics.String(), "a model payload is required") {
			t.Fatalf("code=%d requests=%d stderr=%q", code, *calls, diagnostics.String())
		}
	})

	for _, tc := range []struct {
		name       string
		payload    string
		statusCode int
		respBody   string
	}{
		{name: "minimal object without params", payload: `{ "id" : "m1" , "name" : "Model One" }`, statusCode: http.StatusOK, respBody: `{"id":"m1"}`},
		{name: "server owns schema validation", payload: `{"name":123}`, statusCode: http.StatusUnprocessableEntity, respBody: `{"detail":"invalid schema"}`},
		{name: "non-object body forwarded to server", payload: `[]`, statusCode: http.StatusUnprocessableEntity, respBody: `{"detail":"body must be object"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "sk-test"})
			var gotBody []byte
			calls := 0
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/models/create" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				gotBody, _ = io.ReadAll(r.Body)
				return &http.Response{
					StatusCode: tc.statusCode,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(tc.respBody)),
				}, nil
			})}
			code := app.Run(context.Background(), []string{"models", "create", "--data", tc.payload})
			if calls != 1 || string(gotBody) != tc.payload {
				t.Fatalf("calls=%d body=%q want=%q", calls, string(gotBody), tc.payload)
			}
			if tc.statusCode == http.StatusOK {
				if code != 0 || out.String() != tc.respBody || errOut.Len() != 0 {
					t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
				}
			} else if code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "422 Unprocessable Entity") || !strings.Contains(errOut.String(), tc.respBody) {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
			}
		})
	}
}

func TestModelDeleteBooleanResult(t *testing.T) {
	for _, result := range []string{`true`, `false`, `null`, `{}`} {
		t.Run(result, func(t *testing.T) {
			app, calls := coreTestApp(t, result)
			var out strings.Builder
			app.out = &out
			code := app.Run(context.Background(), []string{"models", "delete", "a"})
			if (code == 0) != (result == `true`) || *calls != 1 {
				t.Errorf("code=%d requests=%d", code, *calls)
			}
			if (result == `true` || result == `false`) && out.String() != result {
				t.Errorf("output=%q want=%q", out.String(), result)
			}
		})
	}
}

func TestModelBulkEnvelopes(t *testing.T) {
	payload := ` { "models" : [{"id":"a","name":"A","meta":{}},{"id":"b","params":{"temperature":0.2}}] } `
	for _, action := range []string{"import", "sync"} {
		t.Run(action+"/native-envelope-verbatim", func(t *testing.T) {
			app, _ := coreTestApp(t, `true`)
			var gotBody []byte
			app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				gotBody, _ = io.ReadAll(r.Body)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`true`)), Header: make(http.Header)}, nil
			})
			if code := app.Run(context.Background(), []string{"models", action, "--data", payload}); code != 0 {
				t.Fatalf("code=%d", code)
			}
			if string(gotBody) != payload {
				t.Fatalf("body=%q want verbatim %q", string(gotBody), payload)
			}
		})
		t.Run(action+"/local-option-before-action", func(t *testing.T) {
			app, calls := coreTestApp(t, `true`)
			if code := app.Run(context.Background(), []string{"models", "--data", payload, action}); code != 0 || *calls != 1 {
				t.Fatalf("code=%d calls=%d", code, *calls)
			}
		})
		for _, bare := range []string{`[{"id":"a","name":"A","meta":{}}]`, `[]`} {
			t.Run(action+"/reject-bare-array/"+bare, func(t *testing.T) {
				app, calls := coreTestApp(t, `true`)
				args := []string{"models", action, "--data", bare}
				if action == "sync" {
					args = append(args, "--yes")
				}
				if code := app.Run(context.Background(), args); code == 0 || *calls != 0 {
					t.Fatalf("bare array accepted: code=%d requests=%d", code, *calls)
				}
			})
		}
	}

	t.Run("import/empty-envelope-allowed", func(t *testing.T) {
		app, calls := coreTestApp(t, `true`)
		if code := app.Run(context.Background(), []string{"models", "import", "--data", `{"models":[]}`}); code != 0 || *calls != 1 {
			t.Fatalf("code=%d requests=%d", code, *calls)
		}
	})
}

func TestModelSyncInventorySafety(t *testing.T) {
	for _, payload := range []string{`{}`, `{"id":"a"}`, `{"models":null}`, `{"models":{}}`, `null`, `3`, `{`, `{"models":[null]}`, `{"models":[]}`, `[]`, `[{"id":"a"}]`} {
		t.Run(payload, func(t *testing.T) {
			app, calls := coreTestApp(t, `true`)
			if code := app.Run(context.Background(), []string{"models", "sync", "--data", payload}); code == 0 || *calls != 0 {
				t.Fatalf("code=%d requests=%d", code, *calls)
			}
		})
	}
	t.Run("empty-with-yes-false", func(t *testing.T) {
		app, calls := coreTestApp(t, `true`)
		if code := app.Run(context.Background(), []string{"models", "sync", "--data", `{"models":[]}`, "--yes=false"}); code == 0 || *calls != 0 {
			t.Fatalf("code=%d requests=%d", code, *calls)
		}
	})
	t.Run("removed-confirm-flag", func(t *testing.T) {
		app, calls := coreTestApp(t, `true`)
		if code := app.Run(context.Background(), []string{"models", "sync", "--data", `{"models":[]}`, "--confirm"}); code == 0 || *calls != 0 {
			t.Fatalf("code=%d requests=%d", code, *calls)
		}
	})
	for _, payload := range []string{`{"models":[]}`, `{"models":[{"id":"a"}]}`} {
		t.Run("confirmed/--yes/"+payload, func(t *testing.T) {
			app, calls := coreTestApp(t, `true`)
			if code := app.Run(context.Background(), []string{"models", "sync", "--data", payload, "--yes"}); code != 0 || *calls != 1 {
				t.Fatalf("code=%d requests=%d", code, *calls)
			}
		})
	}
}

func TestModelPayloadShapes(t *testing.T) {
	for _, action := range []string{"update", "toggle", "access-update", "delete"} {
		for _, payload := range []string{`null`, `42`, `"text"`, `[]`, `{`} {
			t.Run(action+"/"+payload, func(t *testing.T) {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("payload panicked: %v", r)
					}
				}()
				app, calls := coreTestApp(t, `true`)
				if code := app.Run(context.Background(), []string{"models", action, "A", "--data", payload}); code == 0 || *calls != 0 {
					t.Fatalf("code=%d requests=%d", code, *calls)
				}
			})
		}
	}
}

func TestModelTargetBindingAndConflicts(t *testing.T) {
	for _, action := range []string{"update", "toggle", "access-update", "delete"} {
		for _, conflict := range []string{`{"id":"B"}`, `{"id":123}`} {
			t.Run(action+"/conflict/"+conflict, func(t *testing.T) {
				app, calls := coreTestApp(t, `true`)
				if code := app.Run(context.Background(), []string{"models", action, "A", "--data", conflict}); code == 0 || *calls != 0 {
					t.Fatalf("code=%d requests=%d; conflicting target must fail before HTTP", code, *calls)
				}
			})
		}
		for _, tc := range []struct {
			name string
			args []string
		}{
			{"binds-omitted-id", []string{"models", action, "A", "--data", `{"name":"Model A"}`}},
			{"accepts-matching-id", []string{"models", action, "A", "--data", `{"id":"A","name":"Model A"}`}},
			{"option-before-action", []string{"models", "--data", `{"name":"Model A"}`, action, "A"}},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				app, _ := coreTestApp(t, `true`)
				var body map[string]any
				app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode body: %v", err)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`true`)), Header: make(http.Header)}, nil
				})
				if code := app.Run(context.Background(), tc.args); code != 0 || body["id"] != "A" || body["name"] != "Model A" {
					t.Fatalf("code=%d body=%#v", code, body)
				}
			})
		}
	}

	for _, action := range []string{"update", "access-update"} {
		t.Run(action+"/requires-body", func(t *testing.T) {
			app, calls := coreTestApp(t, `true`)
			if code := app.Run(context.Background(), []string{"models", action, "A"}); code == 0 || *calls != 0 {
				t.Fatalf("code=%d calls=%d", code, *calls)
			}
		})
	}
	for _, action := range []string{"toggle", "delete"} {
		t.Run(action+"/bodyless-binds-id", func(t *testing.T) {
			app, _ := coreTestApp(t, `true`)
			var body map[string]any
			app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode body: %v", err)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`true`)), Header: make(http.Header)}, nil
			})
			if code := app.Run(context.Background(), []string{"models", action, "A"}); code != 0 || body["id"] != "A" || len(body) != 1 {
				t.Fatalf("code=%d body=%#v", code, body)
			}
		})
	}
}
