package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestKnowledgeFileAddMapsToMembershipEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/knowledge/kb-a/file/add" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"file_id":"file-a"}` {
			t.Fatalf("body = %q", string(body))
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	if code := app.Run(context.Background(), []string{"knowledge", "files", "add", "kb-a", "file-a"}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
}

func TestKnowledgeExportWritesZipOutFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/knowledge/kb-a/export" || r.Method != http.MethodGet {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write([]byte("PK\x05\x06binary-export"))
	}))
	defer server.Close()
	outPath := t.TempDir() + "/knowledge.zip"

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	if code := app.Run(context.Background(), []string{"knowledge", "export", "kb-a", "--out", outPath}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
	body, err := os.ReadFile(outPath)
	if err != nil || string(body) != "PK\x05\x06binary-export" {
		t.Fatalf("output file = %q, err=%v", string(body), err)
	}
}

func TestKnowledgeSyncAllowsOnlyDiffAndCleanup(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	for _, action := range []string{"diff", "cleanup"} {
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"knowledge", "sync", action, "kb-a", "--data", `{}`}); code != 0 {
			t.Fatalf("sync %s code=%d stderr=%q", action, code, errOut.String())
		}
	}
	if len(paths) != 2 || paths[0] != "POST /api/v1/knowledge/kb-a/sync/diff" || paths[1] != "POST /api/v1/knowledge/kb-a/sync/cleanup" {
		t.Fatalf("paths = %v", paths)
	}

	before := len(paths)
	for _, bad := range []string{"arbitrary", "../other", "reindex"} {
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"knowledge", "sync", bad, "kb-a", "--data", `{}`}); code == 0 || !strings.Contains(errOut.String(), `unknown command `) {
			t.Fatalf("sync %q code=%d stderr=%q", bad, code, errOut.String())
		}
	}
	if len(paths) != before {
		t.Fatalf("invalid sync actions contacted server: %v", paths[before:])
	}
}

func TestKnowledgeBodylessEndpointsSendEmptyBody(t *testing.T) {
	cases := []struct {
		args   []string
		method string
		path   string
	}{
		{[]string{"knowledge", "reindex"}, http.MethodPost, "/api/v1/knowledge/reindex"},
		{[]string{"knowledge", "metadata-reindex"}, http.MethodPost, "/api/v1/knowledge/metadata/reindex"},
		{[]string{"knowledge", "get", "kb-a"}, http.MethodGet, "/api/v1/knowledge/kb-a"},
		{[]string{"knowledge", "export", "kb-a"}, http.MethodGet, "/api/v1/knowledge/kb-a/export"},
		{[]string{"knowledge", "delete", "kb-a"}, http.MethodDelete, "/api/v1/knowledge/kb-a/delete"},
		{[]string{"knowledge", "reset", "kb-a"}, http.MethodPost, "/api/v1/knowledge/kb-a/reset"},
		{[]string{"knowledge", "dirs", "delete", "kb-a", "dir-1"}, http.MethodDelete, "/api/v1/knowledge/kb-a/dirs/dir-1/delete"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				body, _ := io.ReadAll(r.Body)
				if r.Method != tc.method || r.URL.Path != tc.path || len(body) != 0 {
					t.Fatalf("got %s %s body=%q; want %s %s empty body", r.Method, r.URL.Path, string(body), tc.method, tc.path)
				}
				_, _ = io.WriteString(w, `true`)
			}))
			defer server.Close()

			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
			if code := app.Run(context.Background(), tc.args); code != 0 || calls != 1 {
				t.Fatalf("code=%d calls=%d stderr=%q", code, calls, errOut.String())
			}

			errOut.Reset()
			withBody := append(append([]string{}, tc.args...), "--data", `{}`)
			if code := app.Run(context.Background(), withBody); code == 0 || calls != 1 || !strings.Contains(errOut.String(), "--data is not supported") {
				t.Fatalf("with --data: code=%d calls=%d stderr=%q", code, calls, errOut.String())
			}
		})
	}
}

func TestKnowledgeScalarBooleanValidationDoesNotContactServer(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.WriteString(w, `{"items":[],"total":0}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	for _, valid := range [][]string{
		{"knowledge", "search-files", "--include-content", "true"},
		{"knowledge", "files", "list", "kb-a", "--include-content", "false"},
	} {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), valid); code != 0 {
			t.Fatalf("valid %v code=%d stderr=%q", valid, code, errOut.String())
		}
	}
	before := calls
	for _, invalid := range []struct {
		args []string
		want string
	}{
		{[]string{"knowledge", "search-files", "--include-content", "TRUE"}, "--include-content requires true or false"},
		{[]string{"knowledge", "search-files", "--include-content", "1"}, "--include-content requires true or false"},
		{[]string{"knowledge", "files", "list", "kb-a", "--include-content", " true "}, "--include-content requires true or false"},
		{[]string{"knowledge", "files", "list", "kb-a", "--include-content"}, "--include-content requires a value"},
	} {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), invalid.args); code == 0 || calls != before || out.Len() != 0 || !strings.Contains(errOut.String(), invalid.want) {
			t.Fatalf("invalid %v code=%d calls=%d/%d out=%q err=%q", invalid.args, code, calls, before, out.String(), errOut.String())
		}
	}
}
