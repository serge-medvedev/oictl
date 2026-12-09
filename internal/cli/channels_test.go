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

func TestChannelRecordRequestsPayloadsOutputAndConfirmation(t *testing.T) {
	payload := t.TempDir() + "/channel.json"
	if err := os.WriteFile(payload, []byte(`{"name":"Ops","type":"group"}`), 0o600); err != nil {
		t.Fatalf("write channel payload: %v", err)
	}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath()+querySuffix(r.URL.RawQuery))
		if got := r.Header.Get("Authorization"); got != "Bearer sk-channels" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.EscapedPath() {
		case "/api/v1/channels/":
			if r.URL.RawQuery != "" {
				t.Fatalf("list query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[{"id":"channel-a"}]`)
		case "/api/v1/channels/channel%2Fone":
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `{"id":"channel/one"}`)
				return
			}
			fallthrough
		case "/api/v1/channels/channel%2Fone/update":
			if r.Method != http.MethodPost || string(body) != `{"name":"Updated"}` {
				t.Fatalf("update request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"updated":true}`)
		case "/api/v1/channels/create":
			if r.Method != http.MethodPost || string(body) != `{"name":"Ops","type":"group"}` {
				t.Fatalf("create request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"channel-a"}`)
		case "/api/v1/channels/channel-a/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("delete method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-channels"})
	commands := [][]string{
		{"channels", "list", "--output", "json"},
		{"channels", "get", "channel/one", "--output", "json"},
		{"channels", "create", "--file", payload, "--output", "json"},
		{"channels", "update", "channel/one", "--data", `{"name":"Updated"}`, "--output", "json"},
		{"channels", "delete", "channel-a", "--yes", "--output", "json"},
	}
	for _, args := range commands {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
	}
	for _, want := range []string{"GET /api/v1/channels/", "GET /api/v1/channels/channel%2Fone", "POST /api/v1/channels/create", "POST /api/v1/channels/channel%2Fone/update", "DELETE /api/v1/channels/channel-a/delete"} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}

	before := len(requests)
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"channels", "delete", "channel-a"}); code == 0 {
		t.Fatalf("delete without confirmation code=0, want non-zero")
	}
	if len(requests) != before || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("delete confirmation stderr=%q requests=%v", errOut.String(), requests[before:])
	}
}

func TestChannelNestedRequestsPayloadsAndConfirmation(t *testing.T) {
	messagePayload := t.TempDir() + "/message.json"
	if err := os.WriteFile(messagePayload, []byte(`{"content":"hello"}`), 0o600); err != nil {
		t.Fatalf("write message payload: %v", err)
	}
	requests := []string{}
	activeBodies := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		requests = append(requests, r.Method+" "+path+querySuffix(r.URL.RawQuery))
		if got := r.Header.Get("Authorization"); got != "Bearer sk-channels" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch path {
		case "/api/v1/channels/channel-a/members":
			if r.URL.Query().Get("page") != "3" || r.URL.Query().Get("query") != "alice" || r.URL.Query().Get("order_by") != "name" || r.URL.Query().Get("direction") != "asc" {
				t.Fatalf("members query = %s", r.URL.RawQuery)
			}
		case "/api/v1/channels/channel-a/update/members/add":
			if string(body) != `{"user_ids":["user-1"]}` {
				t.Fatalf("members add body = %q", string(body))
			}
		case "/api/v1/channels/channel-a/update/members/remove":
			if string(body) != `{"user_ids":["user-1"]}` {
				t.Fatalf("members remove body = %q", string(body))
			}
		case "/api/v1/channels/channel-a/members/active":
			activeBodies = append(activeBodies, string(body))
		case "/api/v1/channels/channel-a/messages":
			if r.URL.Query().Get("skip") != "5" || r.URL.Query().Get("limit") != "10" {
				t.Fatalf("messages query = %s", r.URL.RawQuery)
			}
		case "/api/v1/channels/channel-a/messages/post":
			if string(body) != `{"content":"hello"}` {
				t.Fatalf("message post body = %q", string(body))
			}
		case "/api/v1/channels/channel-a/messages/msg-1":
			if r.Method != http.MethodGet {
				t.Fatalf("message get method = %s", r.Method)
			}
		case "/api/v1/channels/channel-a/messages/msg-1/data":
		case "/api/v1/channels/channel-a/messages/msg-1/thread":
			if r.URL.Query().Get("skip") != "1" || r.URL.Query().Get("limit") != "2" {
				t.Fatalf("thread query = %s", r.URL.RawQuery)
			}
		case "/api/v1/channels/channel-a/messages/msg-1/update":
			if string(body) != `{"content":"updated"}` {
				t.Fatalf("message update body = %q", string(body))
			}
		case "/api/v1/channels/channel-a/messages/msg-1/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("message delete method = %s", r.Method)
			}
		case "/api/v1/channels/channel-a/messages/pinned":
			if r.URL.Query().Get("page") != "4" {
				t.Fatalf("pins query = %s", r.URL.RawQuery)
			}
		case "/api/v1/channels/channel-a/messages/msg-1/pin":
			if string(body) != `{"is_pinned":true}` && string(body) != `{"is_pinned":false}` {
				t.Fatalf("pin body = %q", string(body))
			}
		case "/api/v1/channels/channel-a/messages/msg-1/reactions/add":
			if string(body) != `{"name":"thumbs-up"}` {
				t.Fatalf("reaction add body = %q", string(body))
			}
		case "/api/v1/channels/channel-a/messages/msg-1/reactions/remove":
			if string(body) != `{"name":"eyes"}` {
				t.Fatalf("reaction remove body = %q", string(body))
			}
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-channels"})
	commands := [][]string{
		{"channels", "members", "list", "channel-a", "--page", "3", "--query", "alice", "--order-by", "name", "--direction", "asc", "--output", "json"},
		{"channels", "members", "add", "channel-a", "--data", `{"user_ids":["user-1"]}`, "--output", "json"},
		{"channels", "members", "remove", "channel-a", "--data", `{"user_ids":["user-1"]}`, "--output", "json"},
		{"channels", "members", "active", "channel-a", "--data", `{"is_active":false}`, "--output", "json"},
		{"channels", "members", "active", "channel-a", "--data", `{"active":false}`, "--output", "json"},
		{"channels", "messages", "list", "channel-a", "--skip", "5", "--limit", "10", "--output", "json"},
		{"channels", "messages", "post", "channel-a", "--file", messagePayload, "--output", "json"},
		{"channels", "messages", "get", "channel-a", "msg-1", "--output", "json"},
		{"channels", "messages", "data", "channel-a", "msg-1", "--output", "json"},
		{"channels", "messages", "thread", "channel-a", "msg-1", "--skip", "1", "--limit", "2", "--output", "json"},
		{"channels", "messages", "update", "channel-a", "msg-1", "--data", `{"content":"updated"}`, "--output", "json"},
		{"channels", "messages", "delete", "channel-a", "msg-1", "--yes", "--output", "json"},
		{"channels", "pins", "list", "channel-a", "--page", "4", "--output", "json"},
		{"channels", "pins", "set", "channel-a", "msg-1", "--output", "json"},
		{"channels", "pins", "unset", "channel-a", "msg-1", "--output", "json"},
		{"channels", "reactions", "add", "channel-a", "msg-1", "--data", `{"name":"thumbs-up"}`, "--output", "json"},
		{"channels", "reactions", "remove", "channel-a", "msg-1", "--data", `{"name":"eyes"}`, "--output", "json"},
	}
	for _, args := range commands {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
	}

	before := len(requests)
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"channels", "messages", "delete", "channel-a", "msg-1"}); code == 0 {
		t.Fatalf("message delete without confirmation code=0, want non-zero")
	}
	if len(requests) != before || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("message delete confirmation stderr=%q requests=%v", errOut.String(), requests[before:])
	}
	for _, want := range []string{"GET /api/v1/channels/channel-a/members?direction=asc&order_by=name&page=3&query=alice", "POST /api/v1/channels/channel-a/messages/msg-1/reactions/add", "POST /api/v1/channels/channel-a/messages/msg-1/pin"} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}
	if got, want := strings.Join(activeBodies, "\n"), `{"is_active":false}`+"\n"+`{"active":false}`; got != want {
		t.Fatalf("members active bodies = %q, want %q", got, want)
	}

	before = len(requests)
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"channels", "reactions", "add", "channel-a", "msg-1"}); code == 0 || len(requests) != before || !strings.Contains(errOut.String(), "a reaction payload is required") {
		t.Fatalf("reaction without body code=%d stderr=%q requests=%v", code, errOut.String(), requests[before:])
	}
}

func TestChannelTableEnvelopesAndBooleanDefaults(t *testing.T) {
	app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/channels/channel-a/members":
			_, _ = io.WriteString(w, `{"users":[{"id":"u1","name":"Alice"}],"total":1}`)
		case "/api/v1/channels/":
			// Foreign envelope key is NOT searched by renderTableValue; object renders as single row.
			_, _ = io.WriteString(w, `{"Resources":[{"id":"ch-foreign"}]}`)
		case "/api/v1/channels/channel-a/delete",
			"/api/v1/channels/channel-a/members/active",
			"/api/v1/channels/channel-a/messages/msg-1/delete",
			"/api/v1/channels/channel-a/messages/msg-1/reactions/add",
			"/api/v1/channels/channel-a/messages/msg-1/reactions/remove":
			_, _ = io.WriteString(w, `true`)
		case "/api/v1/channels/channel-a/update/members/remove":
			_, _ = io.WriteString(w, `1`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	})

	if code := app.Run(context.Background(), []string{"channels", "members", "list", "channel-a"}); code != 0 || !strings.Contains(out.String(), "Alice") {
		t.Fatalf("members list table code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"channels", "list"}); code != 0 || !strings.Contains(out.String(), "RESOURCES") {
		t.Fatalf("channels list foreign object code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"channels", "delete", "channel-a", "--yes"}, "true"},
		{[]string{"channels", "members", "active", "channel-a", "--data", `{"is_active":false}`}, "true"},
		{[]string{"channels", "members", "remove", "channel-a", "--data", `{"user_ids":["u1"]}`}, "1"},
		{[]string{"channels", "messages", "delete", "channel-a", "msg-1", "--yes"}, "true"},
		{[]string{"channels", "reactions", "add", "channel-a", "msg-1", "--data", `{"name":"thumbs-up"}`}, "true"},
		{[]string{"channels", "reactions", "remove", "channel-a", "msg-1", "--data", `{"name":"thumbs-up"}`}, "true"},
	} {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), tc.args); code != 0 || out.String() != tc.want {
			t.Fatalf("%v code=%d out=%q want=%q stderr=%q", tc.args, code, out.String(), tc.want, errOut.String())
		}
	}

	badApp, badOut, badErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"items":[{"id":"u1"}]}`)
	})
	if code := badApp.Run(context.Background(), []string{"channels", "members", "list", "channel-a"}); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "response must contain users") {
		t.Fatalf("wrong members envelope code=%d out=%q stderr=%q", code, badOut.String(), badErr.String())
	}
}
