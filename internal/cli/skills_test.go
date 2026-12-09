package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSkillsRequestsPayloadsOutputAndConfirmation(t *testing.T) {
	jsonPayload := t.TempDir() + "/skill.json"
	if err := os.WriteFile(jsonPayload, []byte(`{"id":"skill-a","name":"Skill A","content":"Do work"}`), 0o600); err != nil {
		t.Fatalf("write skill payload: %v", err)
	}
	accessPayload := t.TempDir() + "/access.json"
	if err := os.WriteFile(accessPayload, []byte(`{"access_grants":[]}`), 0o600); err != nil {
		t.Fatalf("write access payload: %v", err)
	}
	bulkOut := t.TempDir() + "/skills.json"
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-skills" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/skills/list":
			if r.URL.Query().Get("query") != "review" || r.URL.Query().Get("view_option") != "shared" || r.URL.Query().Get("page") != "2" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"items":[{"id":"skill-a","name":"Review","is_active":true}],"total":1}`)
		case "/api/v1/skills/id/skill-a":
			_, _ = io.WriteString(w, `{"id":"skill-a","name":"Review"}`)
		case "/api/v1/skills/create":
			if string(body) != `{"id":"skill-a","name":"Skill A","content":"Do work"}` {
				t.Fatalf("create body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"id":"skill-a"}`)
		case "/api/v1/skills/id/skill-a/update":
			if string(body) != `{"name":"Updated","content":"Better"}` {
				t.Fatalf("update body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"id":"skill-a"}`)
		case "/api/v1/skills/id/skill-a/access/update":
			if string(body) != `{"access_grants":[]}` {
				t.Fatalf("access body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"id":"skill-a","access_grants":[]}`)
		case "/api/v1/skills/id/skill-a/toggle":
			if r.Method != http.MethodPost {
				t.Fatalf("toggle method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"id":"skill-a","is_active":false}`)
		case "/api/v1/skills/id/skill-a/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("delete method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		case "/api/v1/skills/export":
			_, _ = io.WriteString(w, `[{"id":"skill-a"}]`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-skills"})
	if code := app.Run(context.Background(), []string{"skills", "list", "--query", "review", "--view-option", "shared", "--page", "2"}); code != 0 {
		t.Fatalf("list code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "ID") || !strings.Contains(out.String(), "skill-a") {
		t.Fatalf("list table = %q", out.String())
	}
	for _, args := range [][]string{
		{"skills", "get", "skill-a"},
		{"skills", "create", "--file", jsonPayload},
		{"skills", "update", "skill-a", "--data", `{"name":"Updated","content":"Better"}`},
		{"skills", "access-update", "skill-a", "--file", accessPayload},
		{"skills", "toggle", "skill-a"},
		{"skills", "export", "skill-a"},
		{"skills", "export", "--out", bulkOut},
	} {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
	}
	if body, err := os.ReadFile(bulkOut); err != nil || string(body) != `[{"id":"skill-a"}]` {
		t.Fatalf("bulk export file = %q, err=%v", string(body), err)
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"skills", "export"}); code != 0 || out.String() != `[{"id":"skill-a"}]` {
		t.Fatalf("bulk export stdout code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	errOut.Reset()
	before := len(requests)
	if code := app.Run(context.Background(), []string{"skills", "delete", "skill-a"}); code == 0 || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("delete without confirmation code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("delete without --yes contacted server: %v", requests[before:])
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"skills", "delete", "skill-a", "--yes"}); code != 0 || out.String() != "true" {
		t.Fatalf("delete code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}

	// Non-native bare array on skills list fails closed in table mode.
	badApp, badOut, badErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"id":"skill-a"}]`)
	})
	if code := badApp.Run(context.Background(), []string{"skills", "list"}); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "response must contain items") {
		t.Fatalf("bare array skills list code=%d out=%q stderr=%q", code, badOut.String(), badErr.String())
	}
}

func TestSkillsMarkdownManifestExport(t *testing.T) {
	dir := t.TempDir()
	outPath := dir + "/exported.md"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/skills/id/skill-a":
			_, _ = io.WriteString(w, `{"id":"skill-a","name":"Review Bot","description":"Helps review","content":"Use this skill for reviews.\n","is_active":false,"meta":{"tags":["ops","review"]}}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-skills"})
	if code := app.Run(context.Background(), []string{"skills", "export", "skill-a", "--format", "manifest", "--out", outPath}); code != 0 {
		t.Fatalf("export manifest code=%d stderr=%q", code, errOut.String())
	}
	body, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	for _, want := range []string{`id: "skill-a"`, `name: "Review Bot"`, `description: "Helps review"`, `is_active: false`, `  - "ops"`, `  - "review"`, "Use this skill for reviews."} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("export missing %q:\n%s", want, string(body))
		}
	}

	for _, badFormat := range []string{"MANIFEST", " manifest ", ""} {
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"skills", "export", "skill-a", "--format", badFormat, "--out", outPath}); code == 0 || !strings.Contains(errOut.String(), "unsupported skills export format") {
			t.Fatalf("bad format %q code=%d stderr=%q", badFormat, code, errOut.String())
		}
	}
}

func TestSkillMarkdownExportQuoting(t *testing.T) {
	original := map[string]any{"id": "s", "name": "Quoted \"name\" & <tag>", "description": "line one\nline two\\path\t雪", "content": "# Body\n", "meta": map[string]any{"tags": []string{"a,b", "x & y", `a\b`, "quote\"", "line\nbreak"}}}
	body, _ := json.Marshal(original)
	markdown, err := skillManifestFromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	want := "---\n" +
		`id: "s"` + "\n" +
		`name: "Quoted \"name\" \u0026 \u003ctag\u003e"` + "\n" +
		`description: "line one\nline two\\path\t雪"` + "\n" +
		"tags:\n" +
		`  - "a,b"` + "\n" +
		`  - "x \u0026 y"` + "\n" +
		`  - "a\\b"` + "\n" +
		`  - "quote\""` + "\n" +
		`  - "line\nbreak"` + "\n" +
		"---\n# Body\n"
	if string(markdown) != want {
		t.Fatalf("markdown mismatch:\ngot:\n%q\nwant:\n%q", string(markdown), want)
	}
}

// Single-skill export returns a package object that preserves multi-file packages on recreate.
func TestSingleSkillPackageRecreation(t *testing.T) {
	packageJSON := `{"id":"skill /α","name":"Package","description":"Keep all files","meta":{"tags":["x"]},"is_active":false,"files":[{"path":"SKILL.md","content":"# Instructions\nSee scripts/helper.py\n"},{"path":"scripts/helper.py","content":"print(\"fixture\")\n"}]}`
	for _, file := range []bool{false, true} {
		t.Run(map[bool]string{false: "stdout", true: "file"}[file], func(t *testing.T) {
			var exported, restored map[string]any
			if err := json.Unmarshal([]byte(packageJSON), &exported); err != nil {
				t.Fatal(err)
			}
			gets, posts := 0, 0
			app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts++
					if r.URL.Path != "/api/v1/skills/create" {
						t.Errorf("create path=%s", r.URL.Path)
					}
					var form map[string]any
					if err := json.NewDecoder(r.Body).Decode(&form); err != nil {
						t.Error(err)
					}
					files, ok := form["files"]
					if !ok {
						files = []any{map[string]any{"path": "SKILL.md", "content": form["content"]}}
					}
					restored = map[string]any{"files": files, "name": form["name"], "meta": form["meta"], "is_active": form["is_active"]}
					_ = json.NewEncoder(w).Encode(restored)
					return
				}
				gets++
				if r.URL.Path == "/api/v1/skills/export" {
					if q := r.URL.Query(); q.Get("ids") != "skill /α" || len(q) != 1 {
						t.Errorf("export query=%s", r.URL.RawQuery)
					}
					_, _ = io.WriteString(w, packageJSON)
				} else {
					_, _ = io.WriteString(w, `{"id":"skill /α","name":"Package","content":"# Instructions\nSee scripts/helper.py\n"}`)
				}
			})
			args := []string{"skills", "export", "skill /α"}
			path := filepath.Join(t.TempDir(), "skill.json")
			if file {
				args = append(args, "--out", path)
			}
			if code := app.Run(context.Background(), args); code != 0 {
				t.Fatalf("export code=%d stderr=%s", code, errOut)
			}
			data := []byte(out.String())
			if file {
				if out.Len() != 0 {
					t.Fatalf("unexpected stdout=%s", out)
				}
				var err error
				data, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				assertPOSIXPrivateFileMode(t, path)
			}
			var got map[string]any
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, exported) {
				t.Fatalf("incomplete export=%s", data)
			}
			out.Reset()
			if code := app.Run(context.Background(), []string{"skills", "create", "--data", string(data), "--output", "json"}); code != 0 {
				t.Fatalf("recreate code=%d stderr=%s", code, errOut)
			}
			if gets != 1 || posts != 1 || !reflect.DeepEqual(restored["files"], exported["files"]) || restored["is_active"] != false {
				t.Fatalf("gets=%d posts=%d restored=%v", gets, posts, restored)
			}
		})
	}
}
