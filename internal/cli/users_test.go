package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestUsersSettingsGetAndUpdateRequests(t *testing.T) {
	payload := t.TempDir() + "/settings.json"
	if err := os.WriteFile(payload, []byte(`{"ui":{"theme":"dark"},"profile":{"name":"Ops"}}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		if got := r.Header.Get("Authorization"); got != "Bearer sk-users" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.URL.Path {
		case "/api/v1/users/user/settings":
			if r.Method != http.MethodGet {
				t.Fatalf("settings get method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"ui":{"theme":"light"}}`)
		case "/api/v1/users/user/settings/update":
			if r.Method != http.MethodPost {
				t.Fatalf("settings update method = %s", r.Method)
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != `{"ui":{"theme":"dark"},"profile":{"name":"Ops"}}` {
				t.Fatalf("settings update body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"updated":true}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-users"})
	if code := app.Run(context.Background(), []string{"users", "settings", "get"}); code != 0 {
		t.Fatalf("get code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"theme":"light"`) {
		t.Fatalf("get stdout = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "settings", "update", "--file", payload}); code != 0 {
		t.Fatalf("update code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"updated":true`) {
		t.Fatalf("update stdout = %q", out.String())
	}
	for _, want := range []string{"GET /api/v1/users/user/settings", "POST /api/v1/users/user/settings/update"} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}
}

func TestUsersSettingsValidationAndRemovedUISettingsExtension(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-users"})
	for _, tt := range []struct {
		args []string
		want string
	}{
		{args: []string{"users", "settings", "update"}, want: "a settings payload is required"},
		{args: []string{"users", "settings"}, want: "usage: oictl users settings <get|update>"},
		{args: []string{"users", "ui-settings", "patch", "user-1", "--data", `{"theme":"dark"}`}, want: `unknown command "ui-settings"`},
		{args: []string{"users", "ui-settings", "bulk-patch", "user-1", "--data", `{"theme":"dark"}`}, want: `unknown command "ui-settings"`},
	} {
		out.Reset()
		errOut.Reset()
		before := requests
		if code := app.Run(context.Background(), tt.args); code == 0 {
			t.Fatalf("%v code=0, want non-zero", tt.args)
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

func TestUsersSettingsSensitiveKeyGuard(t *testing.T) {
	sent := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent++
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "tool-secret") {
			t.Fatalf("body missing allowed sensitive value: %q", string(body))
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-users"})
	if code := app.Run(context.Background(), []string{"users", "settings", "update", "--data", `{"ui":{"toolServers":{"x":"tool-secret"}}}`}); code == 0 {
		t.Fatalf("settings sensitive update code=0, want non-zero")
	}
	if sent != 0 {
		t.Fatalf("sensitive settings update contacted server")
	}
	if !strings.Contains(errOut.String(), "toolServers") || !strings.Contains(errOut.String(), "--allow-sensitive-ui-keys") {
		t.Fatalf("sensitive settings stderr = %q", errOut.String())
	}
	if strings.Contains(errOut.String(), "tool-secret") {
		t.Fatalf("sensitive value leaked: %q", errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "settings", "update", "--allow-sensitive-ui-keys", "--data", `{"ui":{"toolServers":{"x":"tool-secret"}}}`}); code != 0 {
		t.Fatalf("allowed sensitive update code=%d stderr=%q", code, errOut.String())
	}
	if sent != 1 {
		t.Fatalf("allowed sensitive update sent = %d, want 1", sent)
	}
}

func TestUsersDirectoryListSearchRequestsHelpAndAuthorization(t *testing.T) {
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath()+querySuffix(r.URL.RawQuery))
		if got := r.Header.Get("Authorization"); got != "Bearer sk-users" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.URL.EscapedPath() {
		case "/api/v1/users/":
			if r.URL.Query().Get("page") != "2" || r.URL.Query().Get("query") != "alice" || r.URL.Query().Get("order_by") != "name" || r.URL.Query().Get("direction") != "asc" {
				t.Fatalf("list query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"users":[{"id":"user-1"}]}`)
		case "/api/v1/users/search":
			if r.URL.Query().Get("query") == "denied" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"detail":"denied sk-users"}`)
				return
			}
			if r.URL.Query().Get("page") != "1" || r.URL.Query().Get("query") != "alice" || r.URL.Query().Get("order_by") != "email" || r.URL.Query().Get("direction") != "desc" {
				t.Fatalf("search query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"users":[{"id":"user-2"}]}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-users"})
	if code := app.Run(context.Background(), []string{"users", "list", "--page", "2", "--query", "alice", "--order-by", "name", "--direction", "asc"}); code != 0 {
		t.Fatalf("list code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"user-1"`) {
		t.Fatalf("list stdout = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "search", "--query", "alice", "--page", "1", "--order-by", "email", "--direction", "desc"}); code != 0 {
		t.Fatalf("search code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"user-2"`) {
		t.Fatalf("search stdout = %q", out.String())
	}
	for _, want := range []string{"GET /api/v1/users/?direction=asc&order_by=name&page=2&query=alice", "GET /api/v1/users/search?direction=desc&order_by=email&page=1&query=alice"} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "search", "--query", "denied"}); code == 0 {
		t.Fatalf("denied search code=0, want non-zero")
	}
	if out.Len() != 0 {
		t.Fatalf("denied stdout=%q, want empty", out.String())
	}
	if !strings.Contains(errOut.String(), "403 Forbidden") || !strings.Contains(errOut.String(), "denied") || !strings.Contains(errOut.String(), "<redacted>") || strings.Contains(errOut.String(), "sk-users") {
		t.Fatalf("denied stderr = %q", errOut.String())
	}

	// Table mode unwraps explicit native "users" envelope and rejects foreign keys.
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "list", "--page", "2", "--query", "alice", "--order-by", "name", "--direction", "asc", "--output", "table"}); code != 0 || !strings.Contains(out.String(), "ID") || !strings.Contains(out.String(), "user-1") {
		t.Fatalf("list table code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	badApp, badOut, badErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"items":[{"id":"user-1"}]}`)
	})
	if code := badApp.Run(context.Background(), []string{"users", "list", "--output", "table"}); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "response must contain users") {
		t.Fatalf("wrong users envelope code=%d out=%q stderr=%q", code, badOut.String(), badErr.String())
	}
}

func TestUsersCRUDRequests(t *testing.T) {
	createPayload := []byte(`{"name":"New User","email":"new@example.test","password":"sensitive"}`)
	updatePayload := []byte(`{"name":"Updated User","role":"admin"}`)
	createFile := t.TempDir() + "/user.json"
	if err := os.WriteFile(createFile, createPayload, 0o600); err != nil {
		t.Fatalf("write create payload: %v", err)
	}
	assertPOSIXPrivateFileMode(t, createFile)
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-users-crud" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.Method + " " + r.URL.EscapedPath() {
		case "GET /api/v1/users/user%2Fone":
			_, _ = io.WriteString(w, `{"id":"user/one","name":"Operator","extra":{"preserved":true}}`)
		case "POST /api/v1/auths/add":
			body, _ := io.ReadAll(r.Body)
			if !bytes.Equal(body, createPayload) {
				t.Fatalf("create body = %q", body)
			}
			_, _ = io.WriteString(w, `{"id":"created","token":"issued-token"}`)
		case "POST /api/v1/users/user%2Ftwo/update":
			body, _ := io.ReadAll(r.Body)
			if !bytes.Equal(body, updatePayload) {
				t.Fatalf("update body = %q", body)
			}
			_, _ = io.WriteString(w, `{"id":"user/two","name":"Updated User","role":"admin"}`)
		case "DELETE /api/v1/users/user%2Fthree":
			_, _ = io.WriteString(w, `{"deleted":true,"id":"user/three"}`)
		default:
			t.Fatalf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-users-crud"})
	if code := app.Run(context.Background(), []string{"users", "get", "user/one"}); code != 0 {
		t.Fatalf("get code=%d stderr=%q", code, errOut.String())
	}
	if got := out.String(); got != `{"id":"user/one","name":"Operator","extra":{"preserved":true}}` {
		t.Fatalf("get stdout = %q", got)
	}
	if !containsRequest(requests, "GET /api/v1/users/user%2Fone") {
		t.Fatalf("get requests = %v", requests)
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "create", "--file", createFile}); code != 0 {
		t.Fatalf("create code=%d stderr=%q", code, errOut.String())
	}
	if got := out.String(); got != `{"id":"created","token":"issued-token"}` {
		t.Fatalf("create stdout = %q", got)
	}
	if !containsRequest(requests, "POST /api/v1/auths/add") {
		t.Fatalf("create requests = %v", requests)
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "update", "user/two", "--data", string(updatePayload)}); code != 0 {
		t.Fatalf("update code=%d stderr=%q", code, errOut.String())
	}
	if got := out.String(); got != `{"id":"user/two","name":"Updated User","role":"admin"}` {
		t.Fatalf("update stdout = %q", got)
	}
	if !containsRequest(requests, "POST /api/v1/users/user%2Ftwo/update") {
		t.Fatalf("update requests = %v", requests)
	}

	out.Reset()
	errOut.Reset()
	before := len(requests)
	if code := app.Run(context.Background(), []string{"users", "delete", "user/three"}); code == 0 {
		t.Fatal("unconfirmed delete code=0, want non-zero")
	}
	if len(requests) != before {
		t.Fatalf("unconfirmed delete sent requests: %v", requests[before:])
	}
	if !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("unconfirmed delete stderr = %q", errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"users", "delete", "user/three", "--yes"}); code != 0 {
		t.Fatalf("delete code=%d stderr=%q", code, errOut.String())
	}
	if got := out.String(); got != `{"deleted":true,"id":"user/three"}` {
		t.Fatalf("delete stdout = %q", got)
	}
	if !containsRequest(requests, "DELETE /api/v1/users/user%2Fthree") {
		t.Fatalf("delete requests = %v", requests)
	}
}

func TestUsersCRUDLocalValidationDoesNotContactServer(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
	}))
	defer server.Close()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "get missing id", args: []string{"users", "get"}, want: "usage: oictl users get <user-id>"},
		{name: "get extra id", args: []string{"users", "get", "one", "two"}, want: "usage: oictl users get <user-id>"},
		{name: "create missing payload", args: []string{"users", "create"}, want: "a user payload is required"},
		{name: "create positional", args: []string{"users", "create", "user", "--data", `{}`}, want: "usage: oictl users create"},
		{name: "update missing id", args: []string{"users", "update", "--data", `{}`}, want: "usage: oictl users update <user-id>"},
		{name: "update extra id", args: []string{"users", "update", "one", "two", "--data", `{}`}, want: "usage: oictl users update <user-id>"},
		{name: "update missing payload", args: []string{"users", "update", "one"}, want: "a user payload is required"},
		{name: "delete missing id", args: []string{"users", "delete", "--yes"}, want: "usage: oictl users delete <user-id>"},
		{name: "delete extra id", args: []string{"users", "delete", "one", "two", "--yes"}, want: "usage: oictl users delete <user-id>"},
		{name: "delete unconfirmed", args: []string{"users", "delete", "one"}, want: "destructive operation requires --yes"},
		{name: "unknown command", args: []string{"users", "unknown"}, want: `unknown command "unknown"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-users-crud"})
			before := requests
			if code := app.Run(context.Background(), tt.args); code == 0 {
				t.Fatalf("code=0, want non-zero")
			}
			if out.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", out.String())
			}
			if !strings.Contains(errOut.String(), tt.want) {
				t.Fatalf("stderr missing %q: %q", tt.want, errOut.String())
			}
			if requests != before {
				t.Fatalf("requests=%d, want %d", requests, before)
			}
		})
	}
}
