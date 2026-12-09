package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManifestCompleteInventories(t *testing.T) {
	for _, tc := range []struct {
		kind      string
		wantCalls int
	}{
		{kind: "Knowledge", wantCalls: 2},
		{kind: "Skill", wantCalls: 3},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			calls := 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if strings.Contains(r.URL.Path, "/skills/id/") {
					_ = json.NewEncoder(w).Encode(map[string]any{"id": "wanted", "name": "wanted", "content": "source"})
					return
				}
				id := "first"
				if r.URL.Query().Get("page") == "2" {
					id = "wanted"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"id": id, "name": id}}, "total": 2})
			})
			state, err := manifestHandlers()[tc.kind].Lookup(context.Background(), app, globalOptions{}, manifestDocument{Metadata: manifestMetadata{Name: "wanted"}})
			if err != nil || state == nil || state.ID != "wanted" || calls != tc.wantCalls {
				t.Fatalf("state=%+v calls=%d err=%v", state, calls, err)
			}
		})
	}
	t.Run("Model unpaged array inventory", func(t *testing.T) {
		calls := 0
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.URL.RequestURI() != "/api/v1/models/all" {
				t.Errorf("unexpected request URI %q", r.URL.RequestURI())
			}
			_ = json.NewEncoder(w).Encode([]any{
				map[string]any{"id": "first", "name": "first"},
				map[string]any{"id": "wanted", "name": "wanted"},
			})
		})
		state, err := manifestHandlers()["Model"].Lookup(context.Background(), app, globalOptions{}, manifestDocument{Metadata: manifestMetadata{Name: "wanted"}})
		if err != nil || state == nil || state.ID != "wanted" || calls != 1 {
			t.Fatalf("state=%+v calls=%d err=%v", state, calls, err)
		}
	})
	t.Run("incomplete inventory", func(t *testing.T) {
		calls := 0
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"id": "same"}}, "total": 2})
		})
		_, err := manifestHandlers()["Knowledge"].(syncResourceHandler).List(context.Background(), app, globalOptions{})
		if err == nil || calls != 2 {
			t.Fatalf("incomplete list accepted calls=%d err=%v", calls, err)
		}
	})
	t.Run("user ambiguity and UUID precedence", func(t *testing.T) {
		uuid := "5f28fbfe-e317-43ad-b032-c0cdd5f6c367"
		calls := 0
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.URL.Query().Get("query") != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"users": []any{}, "total": 0})
				return
			}
			user := map[string]any{"id": "first", "name": "same", "email": uuid}
			if r.URL.Query().Get("page") == "2" {
				user = map[string]any{"id": uuid, "name": "same"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"users": []any{user}, "total": 2})
		})
		resolver := principalResolver{app: app}
		id, err := resolver.resolveUserID(context.Background(), "ref", uuid)
		if err != nil || id != uuid {
			t.Fatalf("UUID resolution id=%q err=%v", id, err)
		}
		if _, err := resolver.resolveUserID(context.Background(), "name", "same"); err == nil {
			t.Fatal("cross-page ambiguity accepted")
		}
		if calls != 2 {
			t.Fatalf("inventory not cached: calls=%d", calls)
		}
	})
}

// /api/v1/models/all is the administrative complete inventory including null-base records.
func TestManifestBaseModelInventory(t *testing.T) {
	var remote map[string]any
	creates, deletes := 0, 0
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/models/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
			return
		case "/api/v1/models/all":
			items := []any{}
			if remote != nil {
				items = append(items, remote, remote)
			}
			_ = json.NewEncoder(w).Encode(items)
			return
		case "/api/v1/models/create":
			creates++
			if remote != nil {
				http.Error(w, "duplicate ID", 401)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&remote)
		case "/api/v1/models/model/delete":
			deletes++
			remote = nil
			_ = json.NewEncoder(w).Encode(true)
			return
		}
		_ = json.NewEncoder(w).Encode(remote)
	})
	doc := manifestDocument{Kind: "Model", Metadata: manifestMetadata{Name: "base-record"}, Spec: map[string]any{"id": "base-record", "base_model_id": nil, "name": "Base", "meta": map[string]any{}, "params": map[string]any{}}}
	applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
	applyManifestTestPlan(t, app, []manifestDocument{doc}, []string{"Model"})
	if creates != 1 || deletes != 0 {
		t.Fatalf("duplicate create/prune: creates=%d deletes=%d", creates, deletes)
	}
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, nil, manifestHandlers(), []string{"Model"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 1 || plan.Actions[0].Action != "delete" {
		t.Fatalf("base omitted from prune: %+v", plan.Actions)
	}
	if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "sync"); err != nil {
		t.Fatal(err)
	}
	if remote != nil || deletes != 1 {
		t.Fatalf("base deletion not verified: %v deletes=%d", remote, deletes)
	}
}

func TestManifestBaseInventoryUnauthorizedFailsClosed(t *testing.T) {
	mutations := 0
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			mutations++
		}
		if r.URL.Path == "/api/v1/models/all" {
			http.Error(w, "admin required", 403)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
	})
	_, err := buildManifestPlan(context.Background(), app, globalOptions{}, nil, manifestHandlers(), []string{"Model"})
	if err == nil || mutations != 0 {
		t.Fatalf("incomplete unauthorized inventory accepted: err=%v mutations=%d", err, mutations)
	}
}

func TestPrincipalUserInventoryCache(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "populated", true: "empty"}[empty], func(t *testing.T) {
			app, _, _ := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "synthetic-token"})
			requests := 0
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.URL.RequestURI() != "/api/v1/users/?page=1" {
					t.Errorf("unexpected inventory request: %s", r.URL)
				}
				body := `{"users":[{"id":"user-a","name":"Example A","email":"a@example.test"},{"id":"user-b","name":"Example B","email":"b@example.test"}],"total":2}`
				if empty {
					body = `{"users":[],"total":0}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
			})}
			resolver := principalResolver{app: app}
			for _, selector := range []string{"a@example.test", "b@example.test", "a@example.test"} {
				id, err := resolver.resolveUserID(context.Background(), "email", selector)
				if empty {
					if err == nil || !strings.Contains(err.Error(), "could not be resolved") {
						t.Fatalf("empty directory: id=%q err=%v", id, err)
					}
				} else if err != nil || id != "user-"+selector[:1] {
					t.Fatalf("selector=%q id=%q err=%v", selector, id, err)
				}
			}
			if requests != 1 {
				t.Fatalf("directory fetched %d times, want once across selectors", requests)
			}
		})
	}
}

func TestListAllResourcesContracts(t *testing.T) {
	t.Run("paginated endpoints use their native key and pagination", func(t *testing.T) {
		for _, tc := range []struct {
			path string
			key  string
		}{
			{"/api/v1/knowledge/", "items"},
			{"/api/v1/prompts/list", "items"},
			{"/api/v1/skills/list", "items"},
			{"/api/v1/users/", "users"},
		} {
			t.Run(tc.path, func(t *testing.T) {
				var uris []string
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					uris = append(uris, r.URL.RequestURI())
					if r.URL.Query().Get("page") == "2" {
						_ = json.NewEncoder(w).Encode(map[string]any{tc.key: []any{map[string]any{"id": "one"}, map[string]any{"id": "two"}}, "total": 2})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{tc.key: []any{map[string]any{"id": "one"}}, "total": 2})
				})
				objects, err := app.listAllResources(context.Background(), globalOptions{}, tc.path)
				if err != nil {
					t.Fatalf("listAllResources: %v", err)
				}
				if len(objects) != 2 || objects[0]["id"] != "one" || objects[1]["id"] != "two" {
					t.Fatalf("objects = %#v", objects)
				}
				if !reflect.DeepEqual(uris, []string{tc.path + "?page=1", tc.path + "?page=2"}) {
					t.Fatalf("uris = %v", uris)
				}
			})
		}
	})

	t.Run("unpaged array endpoints use bare arrays without page query", func(t *testing.T) {
		for _, path := range []string{
			"/api/v1/channels/list",
			"/api/v1/functions/list",
			"/api/v1/groups/",
			"/api/v1/models/all",
			"/api/v1/tools/list",
		} {
			t.Run(path, func(t *testing.T) {
				var seenURI string
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					seenURI = r.URL.RequestURI()
					_, _ = io.WriteString(w, `[{"id":"r1"},{"id":"r1"},{"id":"r2"}]`)
				})
				objects, err := app.listAllResources(context.Background(), globalOptions{}, path)
				if err != nil || len(objects) != 2 || objects[0]["id"] != "r1" || objects[1]["id"] != "r2" || seenURI != path {
					t.Fatalf("objects=%v uri=%q err=%v", objects, seenURI, err)
				}
			})
		}
	})

	t.Run("rejects wrong endpoint formats and legacy envelope fallbacks", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			path    string
			body    string
			wantErr string
		}{
			{"unsupported endpoint", "/api/v1/unknown/", `[]`, "unsupported inventory endpoint"},
			{"active-only prompts root unsupported", "/api/v1/prompts/", `[]`, "unsupported inventory endpoint"},
			{"array on knowledge", "/api/v1/knowledge/", `[{"id":"a"}]`, "decode inventory /api/v1/knowledge/"},
			{"array on prompts list", "/api/v1/prompts/list", `[{"id":"a"}]`, "decode inventory /api/v1/prompts/list"},
			{"array on skills", "/api/v1/skills/list", `[{"id":"a"}]`, "decode inventory /api/v1/skills/list"},
			{"array on users", "/api/v1/users/", `[{"id":"a"}]`, "decode inventory /api/v1/users/"},
			{"items key on users", "/api/v1/users/", `{"items":[{"id":"a"}],"total":1}`, `missing "users"`},
			{"data key on users", "/api/v1/users/", `{"data":[{"id":"a"}],"total":1}`, `missing "users"`},
			{"results key on users", "/api/v1/users/", `{"results":[{"id":"a"}],"total":1}`, `missing "users"`},
			{"users key on knowledge", "/api/v1/knowledge/", `{"users":[{"id":"a"}],"total":1}`, `missing "items"`},
			{"data key on knowledge", "/api/v1/knowledge/", `{"data":[{"id":"a"}],"total":1}`, `missing "items"`},
			{"results key on skills", "/api/v1/skills/list", `{"results":[{"id":"a"}],"total":1}`, `missing "items"`},
			{"envelope on models all", "/api/v1/models/all", `{"items":[{"id":"a"}],"total":1}`, "decode inventory /api/v1/models/all"},
			{"envelope on groups", "/api/v1/groups/", `{"items":[{"id":"a"}],"total":1}`, "decode inventory /api/v1/groups/"},
			{"null items on knowledge", "/api/v1/knowledge/", `{"items":null,"total":0}`, `invalid "items" array`},
			{"null items on prompts list", "/api/v1/prompts/list", `{"items":null,"total":0}`, `invalid "items" array`},
			{"null users on users", "/api/v1/users/", `{"users":null,"total":0}`, `invalid "users" array`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				requests := 0
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					requests++
					_, _ = io.WriteString(w, tc.body)
				})
				_, err := app.listAllResources(context.Background(), globalOptions{}, tc.path)
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
				}
				if tc.path == "/api/v1/unknown/" && requests != 0 {
					t.Fatalf("unsupported endpoint made %d HTTP requests", requests)
				}
			})
		}
	})

	t.Run("fail-closed error contracts", func(t *testing.T) {
		cases := []struct {
			name    string
			path    string
			pages   []string
			wantErr string
		}{
			{"empty body", "/api/v1/knowledge/", []string{"   "}, "invalid inventory from"},
			{"null body", "/api/v1/knowledge/", []string{"null"}, "invalid inventory from"},
			{"malformed json", "/api/v1/knowledge/", []string{"{bad"}, "decode inventory"},
			{"scalar string", "/api/v1/knowledge/", []string{`"hello"`}, "decode inventory /api/v1/knowledge/"},
			{"scalar number", "/api/v1/knowledge/", []string{"42"}, "decode inventory /api/v1/knowledge/"},
			{"scalar bool", "/api/v1/knowledge/", []string{"true"}, "decode inventory /api/v1/knowledge/"},
			{"invalid array element", "/api/v1/groups/", []string{"[123]"}, "decode inventory /api/v1/groups/"},
			{"null array element", "/api/v1/groups/", []string{"[null]"}, "entries must be JSON objects"},
			{"missing id", "/api/v1/groups/", []string{`[{"name":"no-id"}]`}, "resource missing id"},
			{"empty id", "/api/v1/groups/", []string{`[{"id":""}]`}, "resource missing id"},
			{"non-string id", "/api/v1/groups/", []string{`[{"id":123}]`}, "resource missing id"},
			{"envelope missing items key", "/api/v1/knowledge/", []string{`{"total":0}`}, `missing "items"`},
			{"envelope invalid items type", "/api/v1/knowledge/", []string{`{"items":"bad","total":1}`}, "decode inventory /api/v1/knowledge/"},
			{"envelope missing total", "/api/v1/knowledge/", []string{`{"items":[]}`}, "is missing total"},
			{"envelope null total", "/api/v1/knowledge/", []string{`{"items":[],"total":null}`}, "is missing total"},
			{"envelope negative total", "/api/v1/knowledge/", []string{`{"items":[],"total":-1}`}, "has invalid total"},
			{"envelope float total", "/api/v1/knowledge/", []string{`{"items":[],"total":1.5}`}, "has invalid total"},
			{"envelope string total", "/api/v1/knowledge/", []string{`{"items":[],"total":"1"}`}, "has invalid total"},
			{"total changed mid-pagination", "/api/v1/knowledge/", []string{`{"items":[{"id":"a"}],"total":2}`, `{"items":[{"id":"b"}],"total":3}`}, "total changed during pagination"},
			{"lost pagination envelope", "/api/v1/knowledge/", []string{`{"items":[{"id":"a"}],"total":2}`, `[{"id":"b"}]`}, "decode inventory /api/v1/knowledge/"},
			{"exceeds declared total", "/api/v1/knowledge/", []string{`{"items":[{"id":"a"},{"id":"b"}],"total":1}`}, "exceeds declared total"},
			{"no progress on empty page", "/api/v1/knowledge/", []string{`{"items":[{"id":"a"}],"total":2}`, `{"items":[],"total":2}`}, "pagination made no progress"},
			{"no progress on duplicate page", "/api/v1/knowledge/", []string{`{"items":[{"id":"a"}],"total":2}`, `{"items":[{"id":"a"}],"total":2}`}, "pagination made no progress"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				idx := 0
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					body := tc.pages[len(tc.pages)-1]
					if idx < len(tc.pages) {
						body = tc.pages[idx]
					}
					idx++
					_, _ = io.WriteString(w, body)
				})
				_, err := app.listAllResources(context.Background(), globalOptions{}, tc.path)
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("CLI manifests diff surfaces exact inventory codec errors", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "prompt.json")
		writeManifest(t, path, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"sample"},"spec":{"command":"sample","name":"Sample","content":"hello"}}`)
		for _, tc := range []struct {
			name, body, want string
		}{
			{"scalar string", `"hello"`, "decode inventory /api/v1/prompts/list:"},
			{"unexpected bare array", `[{"id":"p1"}]`, "decode inventory /api/v1/prompts/list:"},
			{"missing total", `{"items":[]}`, "inventory /api/v1/prompts/list is missing total"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, tc.body)
				})
				var out, errOut bytes.Buffer
				app.out, app.err = &out, &errOut
				if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", path}); code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.want) {
					t.Fatalf("code=%d stdout=%q stderr=%q want=%q", code, out.String(), errOut.String(), tc.want)
				}
			})
		}
	})
}
