package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatsRequestsPayloadsOutputAndConfirmation(t *testing.T) {
	payload := t.TempDir() + "/chats.json"
	if err := os.WriteFile(payload, []byte(`[{"id":"chat-import"}]`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-chat" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.URL.Path {
		case "/api/v1/chats/list":
			if r.URL.Query().Get("page") != "1" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[{"id":"c1","title":"Ops Review"}]`)
		case "/api/v1/chats/search":
			if r.URL.Query().Get("text") != "tag:ops" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[{"id":"c2","title":"Incident"}]`)
		case "/api/v1/chats/import":
			body, _ := io.ReadAll(r.Body)
			if string(body) != `[{"id":"chat-import"}]` {
				t.Fatalf("body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"imported":1}`)
		case "/api/v1/chats/c1/tags":
			body, _ := io.ReadAll(r.Body)
			if string(body) != `{"name":"ops"}` {
				t.Fatalf("tags body = %q", string(body))
			}
			_, _ = io.WriteString(w, `[{"name":"ops"}]`)
		case "/api/v1/chats/c1":
			if r.Method != http.MethodDelete {
				t.Fatalf("method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-chat"})
	if code := app.Run(context.Background(), []string{"chats", "list", "--page", "1"}); code != 0 {
		t.Fatalf("list code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "TITLE") || !strings.Contains(out.String(), "Ops Review") {
		t.Fatalf("table output = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"chats", "search", "--query", "tag:ops", "--output", "json"}); code != 0 || !strings.Contains(out.String(), "Incident") {
		t.Fatalf("search code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"chats", "import", "--file", payload}); code != 0 {
		t.Fatalf("import code=%d stderr=%q", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"chats", "tags", "set", "c1", "--data", `{"name":"ops"}`}); code != 0 {
		t.Fatalf("tags code=%d stderr=%q", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	before := len(requests)
	if code := app.Run(context.Background(), []string{"chats", "tags", "set", "c1"}); code == 0 || !strings.Contains(errOut.String(), "a chat tag payload is required") {
		t.Fatalf("missing tag payload code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("missing tag payload contacted server: %v", requests[before:])
	}
	out.Reset()
	errOut.Reset()
	before = len(requests)
	if code := app.Run(context.Background(), []string{"chats", "delete", "c1"}); code == 0 || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("delete without confirmation code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("delete without --yes contacted server: %v", requests[before:])
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"chats", "delete", "c1", "--yes"}); code != 0 || out.String() != "true" {
		t.Fatalf("delete code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}

func TestChatsRejectConflictingScopes(t *testing.T) {
	for _, flags := range [][]string{{"--user-id", "other", "--archived", "true"}, {"--user-id", "other", "--folder-id", "folder"}, {"--folder-id", "folder", "--archived", "true"}, {"--user-id", "other", "--archived", "false"}, {"--archived", "TRUE"}} {
		calls := 0
		app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = io.WriteString(w, `[]`) })
		code := app.Run(context.Background(), append([]string{"chats", "list"}, flags...))
		if code == 0 || calls != 0 {
			t.Errorf("flags=%v code=%d calls=%d stderr=%s", flags, code, calls, errOut)
		}
	}
}

func TestChatsExportScope(t *testing.T) {
	for _, tc := range []struct {
		name           string
		flags          []string
		path, response string
	}{
		{"own NDJSON", nil, "/api/v1/chats/all", "{\"id\":\"a\"}\n{\"id\":\"b\"}\n"},
		{"own single NDJSON", nil, "/api/v1/chats/all", "{\"id\":\"a\"}\n"},
		{"explicit admin", []string{"--all-users"}, "/api/v1/chats/all/db", `[{"id":"other"}]`},
		{"explicit chat", []string{"--chat-id", "chat"}, "/api/v1/chats/chat", `{"id":"chat","chat":{"messages":[]}}`},
	} {
		for _, file := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{true: " file", false: " stdout"}[file], func(t *testing.T) {
				app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != tc.path {
						t.Errorf("route %s %s want %s", r.Method, r.URL.Path, tc.path)
					}
					_, _ = io.WriteString(w, tc.response)
				})
				args := append([]string{"chats", "export"}, tc.flags...)
				path := filepath.Join(t.TempDir(), "export")
				if file {
					args = append(args, "--out", path)
				}
				code := app.Run(context.Background(), args)
				got := out.String()
				if file {
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					got = string(data)
				}
				if code != 0 || got != tc.response {
					t.Fatalf("code=%d got=%q want=%q stderr=%s", code, got, tc.response, errOut)
				}
			})
		}
	}
	calls := 0
	app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = io.WriteString(w, `{}`) })
	if code := app.Run(context.Background(), []string{"chats", "export", "--all-users", "--chat-id", "chat"}); code == 0 || calls != 0 {
		t.Fatalf("conflicting export code=%d calls=%d stderr=%s", code, calls, errOut)
	}
}

func TestChatTagDelete(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		valid bool
	}{
		{"json payload", []string{"--data", `{"name":"ops"}`}, true},
		{"missing payload", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]string
				err := json.NewDecoder(r.Body).Decode(&body)
				if r.Method != http.MethodDelete || r.URL.Path != "/api/v1/chats/chat/tags" || err != nil || body["name"] != "ops" {
					t.Errorf("request %s %s body=%v err=%v", r.Method, r.URL.Path, body, err)
				}
				_, _ = io.WriteString(w, `[]`)
			})
			code := app.Run(context.Background(), append([]string{"chats", "tags", "delete", "chat"}, tc.flags...))
			if tc.valid && (code != 0 || calls != 1) || !tc.valid && (code == 0 || calls != 0) {
				t.Errorf("flags=%v code=%d calls=%d stderr=%s", tc.flags, code, calls, errOut)
			}
		})
	}
}

func TestSearchRequiresQuery(t *testing.T) {
	for _, flags := range [][]string{nil, {"--query", ""}} {
		calls := 0
		app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = io.WriteString(w, `[]`) })
		if code := app.Run(context.Background(), append([]string{"chats", "search"}, flags...)); code == 0 || calls != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "required") {
			t.Errorf("flags=%v code=%d calls=%d stdout=%s stderr=%s", flags, code, calls, out, errOut)
		}
	}
}

func TestChatsCompactPayloads(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantBody string
	}{
		{"optional no body", []string{"chats", "compact", "c1", "--output", "json"}, ""},
		{"explicit json", []string{"chats", "compact", "c1", "--data", `{"model":"m1"}`, "--output", "json"}, `{"model":"m1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotBody string
			app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/chats/c1/compact" {
					t.Errorf("request = %s %s", r.Method, r.URL.Path)
				}
				body, _ := io.ReadAll(r.Body)
				gotBody = string(body)
				_, _ = io.WriteString(w, `{"ok":true}`)
			})
			if code := app.Run(context.Background(), tc.args); code != 0 || gotBody != tc.wantBody {
				t.Fatalf("code=%d gotBody=%q want=%q stderr=%s", code, gotBody, tc.wantBody, errOut)
			}
		})
	}
}
