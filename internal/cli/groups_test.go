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

func TestNativeGroupsRequestsPayloadsOutputAndAuth(t *testing.T) {
	dir := t.TempDir()
	payload := dir + "/group.json"
	if err := os.WriteFile(payload, []byte(`{"id":"group-a","name":"Group A"}`), 0o600); err != nil {
		t.Fatalf("write group payload: %v", err)
	}
	exportOut := dir + "/group-export.json"
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-groups" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/groups/":
			if r.Method != http.MethodGet || r.URL.Query().Get("share") != "true" {
				t.Fatalf("list request = %s %s", r.Method, r.URL.String())
			}
			_, _ = io.WriteString(w, `[{"id":"group-a","name":"Group A"}]`)
		case "/api/v1/groups/create":
			if r.Method != http.MethodPost || string(body) != `{"id":"group-a","name":"Group A"}` {
				t.Fatalf("create request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"group-a"}`)
		case "/api/v1/groups/id/group-a":
			if r.Method != http.MethodGet {
				t.Fatalf("get method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"id":"group-a","name":"Group A"}`)
		case "/api/v1/groups/id/group-a/info":
			if r.Method != http.MethodGet {
				t.Fatalf("info method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"id":"group-a","users":2}`)
		case "/api/v1/groups/id/group-a/export":
			if r.Method != http.MethodGet {
				t.Fatalf("export method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"id":"group-a","exported":true}`)
		case "/api/v1/groups/id/group-a/update":
			if r.Method != http.MethodPost || string(body) != `{"name":"Updated"}` {
				t.Fatalf("update request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"group-a","name":"Updated"}`)
		case "/api/v1/groups/id/group-a/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("delete method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		case "/api/v1/groups/id/group-a/preview":
			if r.Method != http.MethodGet {
				t.Fatalf("preview method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"resources":[{"id":"r1"}]}`)
		case "/api/v1/groups/id/group-a/users":
			if r.Method != http.MethodPost {
				t.Fatalf("users list method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"user-1","name":"User One"}]`)
		case "/api/v1/groups/id/group-a/users/add":
			if r.Method != http.MethodPost || string(body) != `{"user_ids":["user-1","user-2"]}` {
				t.Fatalf("users add request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"added":2}`)
		case "/api/v1/groups/id/group-a/users/remove":
			if r.Method != http.MethodPost || string(body) != `{"user_ids":["user-1","user-2"]}` {
				t.Fatalf("users remove request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"removed":2}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-groups"})
	commands := [][]string{
		{"groups", "list", "--share", "true"},
		{"groups", "create", "--file", payload},
		{"groups", "get", "group-a"},
		{"groups", "info", "group-a"},
		{"groups", "export", "group-a", "--out", exportOut},
		{"groups", "update", "group-a", "--data", `{"name":"Updated"}`},
		{"groups", "delete", "group-a", "--yes"},
		{"groups", "preview", "group-a"},
		{"groups", "users", "list", "group-a"},
		{"groups", "users", "add", "group-a", "--data", `{"user_ids":["user-1","user-2"]}`},
		{"groups", "users", "remove", "group-a", "--data", `{"user_ids":["user-1","user-2"]}`},
	}
	for _, args := range commands {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
	}
	if body, err := os.ReadFile(exportOut); err != nil || string(body) != `{"id":"group-a","exported":true}` {
		t.Fatalf("export file = %q, err=%v", string(body), err)
	}
	for _, want := range []string{
		"GET /api/v1/groups/?share=true", "POST /api/v1/groups/create", "GET /api/v1/groups/id/group-a", "GET /api/v1/groups/id/group-a/info", "GET /api/v1/groups/id/group-a/export", "POST /api/v1/groups/id/group-a/update", "DELETE /api/v1/groups/id/group-a/delete", "GET /api/v1/groups/id/group-a/preview", "POST /api/v1/groups/id/group-a/users", "POST /api/v1/groups/id/group-a/users/add", "POST /api/v1/groups/id/group-a/users/remove",
	} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}
}

func TestNativeGroupsValidationErrorsDoNotContactServerAndRedactToken(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path == "/api/v1/groups/id/missing" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"detail":"missing sk-groups"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()

	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"groups", "unknown"}, want: `unknown command "unknown"`},
		{args: []string{"groups", "create"}, want: "a group payload is required"},
		{args: []string{"groups", "update", "group-a"}, want: "a group payload is required"},
		{args: []string{"groups", "delete", "group-a"}, want: "requires --yes"},
		{args: []string{"groups", "users", "add", "group-a"}, want: "a group member payload is required"},
		{args: []string{"groups", "users", "remove", "group-a"}, want: "a group member payload is required"},
		{args: []string{"groups", "users", "add", "group-a", "user-1"}, want: "usage: oictl groups users <list|add|remove> <group-id>"},
		{args: []string{"groups", "users", "remove", "group-a", "user-1"}, want: "usage: oictl groups users <list|add|remove> <group-id>"},
		{args: []string{"groups", "list", "--share", "TRUE"}, want: "--share requires true or false"},
		{args: []string{"groups", "list", "--share", "1"}, want: "--share requires true or false"},
		{args: []string{"groups", "list", "--share", " true "}, want: "--share requires true or false"},
		{args: []string{"groups", "list", "--share"}, want: "--share requires a value"},
	}
	for _, tt := range tests {
		app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-groups"})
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

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-groups"})
	if code := app.Run(context.Background(), []string{"groups", "get", "missing", "--output", "json"}); code == 0 || !strings.Contains(errOut.String(), "404 Not Found") || !strings.Contains(errOut.String(), "<redacted>") || strings.Contains(errOut.String(), "sk-groups") {
		t.Fatalf("missing get code=%d stderr=%q", code, errOut.String())
	}
}

func TestNativeGroupsUseNormalTokenAndSCIMGroupsRemainSeparate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/groups/":
			if got := r.Header.Get("Authorization"); got != "Bearer normal-token" {
				t.Fatalf("native Authorization = %q", got)
			}
			_, _ = io.WriteString(w, `[]`)
		case "/api/v1/scim/v2/Groups":
			if got := r.Header.Get("Authorization"); got != "Bearer scim-token" {
				t.Fatalf("SCIM Authorization = %q", got)
			}
			_, _ = io.WriteString(w, `{"Resources":[]}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "normal-token"})
	if code := app.Run(context.Background(), []string{"groups", "list", "--output", "json"}); code != 0 {
		t.Fatalf("native groups code=%d stderr=%q", code, errOut.String())
	}
	errOut.Reset()
	app.getenv = func(key string) string {
		switch key {
		case "OPEN_WEBUI_URL":
			return server.URL
		case "OPEN_WEBUI_API_KEY":
			return "normal-token"
		case "OPEN_WEBUI_SCIM_TOKEN":
			return "scim-token"
		default:
			return ""
		}
	}
	if code := app.Run(context.Background(), []string{"scim", "groups", "list"}); code != 0 {
		t.Fatalf("scim groups code=%d stderr=%q", code, errOut.String())
	}
}
