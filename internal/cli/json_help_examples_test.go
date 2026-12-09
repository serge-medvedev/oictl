package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Run published JSON examples through the CLI against local HTTP fixtures.
func TestJSONHelpPublishedExamplesRealCLI(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "oictl")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "./cmd/oictl")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	env := []string{
		"HOME=" + dir,
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
		"APPDATA=" + filepath.Join(dir, "appdata"),
	}
	run := func(t *testing.T, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = env
		var out, errOut bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errOut
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %v stdout=%s stderr=%s", args, err, out.String(), errOut.String())
		}
		return out.String()
	}
	// Extract published help examples in-process (cached per key) to avoid
	// redundant help-only subprocesses while keeping every command execution and
	// the offline stdin/out help check running through the compiled CLI binary.
	helpCache := map[string][]string{}
	examplesFor := func(key string) []string {
		t.Helper()
		if cached, ok := helpCache[key]; ok {
			return cached
		}
		app, out, errOut := newTestApp(t, nil)
		if code := app.Run(context.Background(), append(strings.Fields(key), "--help")); code != 0 {
			t.Fatalf("%s --help: code=%d stderr=%s", key, code, errOut.String())
		}
		text := out.String()
		_, section, ok := strings.Cut(text, "Examples:\n")
		if !ok {
			t.Fatalf("%s: missing examples", key)
		}
		if strings.Contains(text, "\nSource:") {
			t.Fatalf("%s: published help contains an internal reference footer", key)
		}
		block, _, _ := strings.Cut(section, "\nOptions:\n")
		var lines []string
		for _, line := range strings.Split(strings.TrimSpace(block), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				lines = append(lines, trimmed)
			}
		}
		helpCache[key] = lines
		return lines
	}
	example := func(key string, idx int) string {
		t.Helper()
		lines := examplesFor(key)
		if idx >= len(lines) {
			t.Fatalf("%s: missing example index %d (have %d)", key, idx, len(lines))
		}
		return lines[idx]
	}
	manifestExample := func(kind string) string {
		t.Helper()
		for _, raw := range examplesFor("manifests apply") {
			var doc struct {
				Kind string `json:"kind"`
			}
			if err := json.Unmarshal([]byte(raw), &doc); err == nil && doc.Kind == kind {
				return raw
			}
		}
		t.Fatalf("manifests apply help missing %s example", kind)
		return ""
	}
	cases := []struct {
		key                string
		args               []string
		method, path, want string
	}{
		{"users create", []string{"users", "create"}, "POST", "/api/v1/auths/add", `{"name":"Example User","email":"user@example.com","password":"example-password"}`},
		{"config terminal-servers set", []string{"config", "terminal-servers", "set"}, "POST", "/api/v1/configs/terminal_servers", `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell","url":"https://terminal.example.com","config":{"access_grants":[]}}]}`},
		{"models import", []string{"models", "import"}, "POST", "/api/v1/models/import", `{"models":[{"id":"example-model","name":"Example Model","meta":{},"params":{}}]}`},
		{"knowledge files batch-add", []string{"knowledge", "files", "batch-add", "knowledge-a"}, "POST", "/api/v1/knowledge/knowledge-a/files/batch/add", `[{"file_id":"file-a","directory_id":null}]`},
		{"automations create", []string{"automations", "create"}, "POST", "/api/v1/automations/create", `{"name":"Example schedule","data":{"prompt":"Summarize the day","model_id":"example-model","rrule":"FREQ=DAILY;BYHOUR=9;BYMINUTE=0;BYSECOND=0","terminal":{"server_id":"shell-a","cwd":"/tmp"}},"is_active":false}`},
		{"skills create", []string{"skills", "create"}, "POST", "/api/v1/skills/create", `{"id":"example-skill","name":"Example Skill","content":"# Example\nDescribe the result.","meta":{"tags":["example"]}}`},
		{"skills update", []string{"skills", "update", "example-skill"}, "POST", "/api/v1/skills/id/example-skill/update", `{"id":"example-skill","name":"Example Skill","description":"Updated description"}`},
		{"scim users patch", []string{"scim", "users", "patch", "example-user", "--scim-token", "example-scim-token"}, "PATCH", "/api/v1/scim/v2/Users/example-user", `{"Operations":[{"op":"replace","path":"active","value":false}]}`},
		{"users settings update", []string{"users", "settings", "update"}, "POST", "/api/v1/users/user/settings/update", `{"ui":{"theme":"dark"}}`},
		{"scim users create", []string{"scim", "users", "create", "--scim-token", "example-scim-token"}, "POST", "/api/v1/scim/v2/Users", `{"userName":"user@example.com","displayName":"Example User","emails":[{"value":"user@example.com","primary":true}],"active":true}`},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			payload := example(tc.key, 0)
			var mu sync.Mutex
			requests := 0
			var observed string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				requests++
				b, _ := io.ReadAll(r.Body)
				observed = string(b)
				if r.Method != tc.method || r.URL.Path != tc.path {
					t.Errorf("wire %s %s; expected %s %s", r.Method, r.URL.Path, tc.method, tc.path)
				}
				assertJSONHelpEqual(t, tc.want, observed)
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{}`)
			}))
			defer server.Close()
			args := append([]string{"--base-url", server.URL, "--token", "example-token", "--output", "json"}, tc.args...)
			run(t, append(args, "--data", payload)...)
			mu.Lock()
			defer mu.Unlock()
			if requests != 1 {
				t.Errorf("requests=%d", requests)
			}
			t.Logf("published example accepted: %s %s (%d request)", tc.method, tc.path, requests)
		})
	}
	t.Run("current package and patch alternatives", func(t *testing.T) {
		for _, tc := range []struct {
			key          string
			idx          int
			args         []string
			method, path string
		}{
			{"skills create", 1, []string{"skills", "create"}, "POST", "/api/v1/skills/create"},
			{"skills update", 1, []string{"skills", "update", "example-skill"}, "POST", "/api/v1/skills/id/example-skill/update"},
			{"skills update", 2, []string{"skills", "update", "example-skill"}, "POST", "/api/v1/skills/id/example-skill/update"},
			{"scim users patch", 1, []string{"scim", "users", "patch", "example-user", "--scim-token", "example-scim-token"}, "PATCH", "/api/v1/scim/v2/Users/example-user"},
			{"scim users patch", 2, []string{"scim", "users", "patch", "example-user", "--scim-token", "example-scim-token"}, "PATCH", "/api/v1/scim/v2/Users/example-user"},
			{"scim users patch", 3, []string{"scim", "users", "patch", "example-user", "--scim-token", "example-scim-token"}, "PATCH", "/api/v1/scim/v2/Users/example-user"},
			{"users settings update", 1, []string{"users", "settings", "update"}, "POST", "/api/v1/users/user/settings/update"},
		} {
			payload := example(tc.key, tc.idx)
			var doc map[string]any
			if err := json.Unmarshal([]byte(payload), &doc); err != nil {
				t.Fatal(err)
			}
			if tc.key == "skills create" {
				files, ok := doc["files"].([]any)
				if !ok || len(files) != 2 {
					t.Fatalf("not a multi-file package: %s", payload)
				}
				if files[0].(map[string]any)["path"] != "SKILL.md" || files[1].(map[string]any)["path"] != "scripts/helper.py" {
					t.Fatalf("unexpected package: %s", payload)
				}
			}
			if tc.key == "skills update" && tc.idx == 2 && doc["expected_version_id"] == nil {
				t.Fatal("unversioned file operation example")
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.method || r.URL.Path != tc.path {
					t.Errorf("unexpected wire %s %s", r.Method, r.URL.Path)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				assertJSONHelpEqual(t, payload, string(body))
				io.WriteString(w, `{}`)
			}))
			args := append([]string{"--base-url", server.URL, "--token", "example-token", "--output", "json"}, tc.args...)
			run(t, append(args, "--data", payload)...)
			server.Close()
		}
	})
	t.Run("multipart metadata", func(t *testing.T) {
		payload := example("files upload", 0)
		file := filepath.Join(dir, "example.txt")
		os.WriteFile(file, []byte("file bytes"), 0600)
		requests := 0
		var mu sync.Mutex
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			requests++
			if r.Method != "POST" || r.URL.Path != "/api/v1/files/" {
				t.Errorf("unexpected upload %s %s", r.Method, r.URL.Path)
			}
			if err := r.ParseMultipartForm(1024 * 1024); err != nil {
				t.Error(err)
				return
			}
			defer r.MultipartForm.RemoveAll()
			assertJSONHelpEqual(t, `{"file_hash":"example-checksum","language":"en"}`, r.FormValue("metadata"))
			f, _, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			if string(b) != "file bytes" {
				t.Errorf("file=%q", b)
			}
			io.WriteString(w, `{"id":"file-a"}`)
		}))
		defer server.Close()
		run(t, "--base-url", server.URL, "--token", "example-token", "files", "upload", file, "--metadata", payload)
		mu.Lock()
		defer mu.Unlock()
		if requests != 1 {
			t.Errorf("requests=%d", requests)
		}
	})
	t.Run("manifest apply", func(t *testing.T) {
		payload := manifestExample("Model")
		path := filepath.Join(dir, "model.json")
		os.WriteFile(path, []byte(payload), 0600)
		var mu sync.Mutex
		requests := []string{}
		created := false
		state := `{"id":"example-model","name":"Example Model","meta":{},"params":{},"is_active":true,"access_grants":[]}`
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			requests = append(requests, r.Method+" "+r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			switch r.Method + " " + r.URL.Path {
			case "GET /api/v1/models/all":
				if created {
					fmt.Fprintf(w, `[%s]`, state)
				} else {
					io.WriteString(w, `[]`)
				}
			case "POST /api/v1/models/create":
				b, _ := io.ReadAll(r.Body)
				assertJSONHelpEqual(t, `{"id":"example-model","name":"Example Model","meta":{},"params":{}}`, string(b))
				created = true
				io.WriteString(w, state)
			case "GET /api/v1/models/model":
				if r.URL.Query().Get("id") != "example-model" {
					t.Error("wrong resolved ID")
				}
				io.WriteString(w, state)
			default:
				t.Errorf("unexpected manifest request %s %s", r.Method, r.URL.Path)
				http.Error(w, "unexpected", 400)
			}
		}))
		defer server.Close()
		run(t, "--base-url", server.URL, "--token", "example-token", "manifests", "apply", "--file", path)
		mu.Lock()
		defer mu.Unlock()
		if !created {
			t.Error("manifest example did not create")
		}
		mutations := 0
		for _, r := range requests {
			if strings.HasPrefix(r, "POST ") {
				mutations++
			}
		}
		if mutations != 1 {
			t.Errorf("mutations=%d requests=%v", mutations, requests)
		}
		t.Logf("published manifest execution: %v", requests)
	})
	// Real executable stdin remains open without data. Help must not block on reads.
	t.Run("offline stdin and out", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		outPath := filepath.Join(dir, "not-created.json")
		cmd := exec.CommandContext(ctx, bin, "users", "create", "--file", "-", "--out", outPath, "--help")
		cmd.Env = env
		pipe, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		defer pipe.Close()
		if b, err := cmd.CombinedOutput(); err != nil || !bytes.Contains(b, []byte("Input:")) {
			t.Fatalf("inert help %v: %s", err, b)
		}
		if _, err := os.Stat(outPath); !os.IsNotExist(err) {
			t.Errorf("help created --out: %v", err)
		}
	})
}

func assertJSONHelpEqual(t *testing.T, want, got string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(want), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(got), &b); err != nil {
		t.Errorf("bad JSON %q: %v", got, err)
		return
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("wire JSON\n got: %s\nwant: %s", got, want)
	}
}
