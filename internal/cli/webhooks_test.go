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

func TestChannelWebhookEnsureReusesCreatesAndDetectsDuplicates(t *testing.T) {
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-ensure" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.EscapedPath() {
		case "/api/v1/channels/existing/webhooks":
			if r.Method != http.MethodGet {
				t.Fatalf("existing method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"wh-existing","name":"ci-bot","token":"existing-token","url":"https://example.test/api/v1/channels/webhooks/wh-existing/existing-token"},{"id":"wh-other","name":"other"}]`)
		case "/api/v1/channels/existing/webhooks/create":
			t.Fatalf("ensure existing should not create")
		case "/api/v1/channels/missing/webhooks":
			if r.Method != http.MethodGet {
				t.Fatalf("missing list method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"wh-other","name":"other"}]`)
		case "/api/v1/channels/missing/webhooks/create":
			if r.Method != http.MethodPost || string(body) != `{"name":"ci-bot","profile_image_url":"https://images.example/bot.png"}` {
				t.Fatalf("create request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"wh-new","name":"ci-bot","token":"new-token","url":"https://example.test/api/v1/channels/webhooks/wh-new/new-token"}`)
		case "/api/v1/channels/duplicate/webhooks":
			if r.Method != http.MethodGet {
				t.Fatalf("duplicate list method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"wh-a","name":"ci-bot","token":"dup-token-a","url":"https://example.test/api/v1/channels/webhooks/wh-a/dup-token-a"},{"id":"wh-b","name":"ci-bot","token":"dup-token-b","url":"https://example.test/api/v1/channels/webhooks/wh-b/dup-token-b"}]`)
		case "/api/v1/channels/duplicate/webhooks/create":
			t.Fatalf("ensure duplicate should not create")
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-ensure"})
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "existing", "--name", " ci-bot "}); code != 0 {
		t.Fatalf("ensure existing code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "wh-existing") || strings.Contains(out.String(), "existing-token") || strings.Contains(out.String(), "/api/v1/channels/webhooks/wh-existing/existing-token") {
		t.Fatalf("ensure existing output = %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "missing", "--name", "ci-bot", "--data", `{"name":"ci-bot","profile_image_url":"https://images.example/bot.png"}`}); code != 0 {
		t.Fatalf("ensure missing code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "wh-new") || strings.Contains(out.String(), "new-token") || strings.Contains(out.String(), "/api/v1/channels/webhooks/wh-new/new-token") {
		t.Fatalf("ensure create output = %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	beforeMissingBody := len(requests)
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "missing", "--name", "ci-bot"}); code == 0 || !strings.Contains(errOut.String(), "a channel webhook payload is required") {
		t.Fatalf("ensure missing without body code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != beforeMissingBody+1 || requests[beforeMissingBody] != "GET /api/v1/channels/missing/webhooks" {
		t.Fatalf("ensure missing without body sent unexpected requests: %v", requests[beforeMissingBody:])
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "duplicate", "--name", "ci-bot"}); code == 0 || !strings.Contains(errOut.String(), "ambiguous") {
		t.Fatalf("ensure duplicate code=%d stderr=%q", code, errOut.String())
	}
	for _, leaked := range []string{"dup-token-a", "dup-token-b", "/api/v1/channels/webhooks/wh-a/dup-token-a", "/api/v1/channels/webhooks/wh-b/dup-token-b"} {
		if strings.Contains(errOut.String(), leaked) {
			t.Fatalf("duplicate error leaked %q: %q", leaked, errOut.String())
		}
	}

	before := len(requests)
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "missing"}); code == 0 || !strings.Contains(errOut.String(), "--name is required") {
		t.Fatalf("ensure missing name code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("ensure missing name contacted server: %v", requests[before:])
	}
}

func TestChannelWebhookEnsureURLModes(t *testing.T) {
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-url" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.URL.EscapedPath() {
		case "/api/v1/channels/channel-url/webhooks":
			if r.Method != http.MethodGet {
				t.Fatalf("url list method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"wh-url","name":"ci-bot","token":"channel-secret-token","url":"https://example.test/api/v1/channels/webhooks/wh-url/channel-secret-token"}]`)
		case "/api/v1/channels/channel-url/webhooks/create":
			t.Fatalf("ensure url should not create")
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	env := map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-url"}
	app, out, errOut := newTestApp(t, env)
	wantURL := server.URL + "/api/v1/channels/webhooks/wh-url/channel-secret-token\n"
	wantURLValue := strings.TrimSuffix(wantURL, "\n")
	assertSecretSafe := func(label string) {
		t.Helper()
		combined := out.String() + errOut.String()
		for _, leaked := range []string{"channel-secret-token", wantURLValue} {
			if strings.Contains(combined, leaked) {
				t.Fatalf("%s leaked %q: stdout=%q stderr=%q", label, leaked, out.String(), errOut.String())
			}
		}
	}
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--show-url"}); code != 0 {
		t.Fatalf("ensure show-url code=%d stderr=%q", code, errOut.String())
	}
	if out.String() != wantURL {
		t.Fatalf("ensure show-url = %q, want %q", out.String(), wantURL)
	}

	out.Reset()
	errOut.Reset()
	outFile := t.TempDir() + "/webhook-url.txt"
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--out", outFile}); code != 0 {
		t.Fatalf("ensure out code=%d stderr=%q", code, errOut.String())
	}
	if out.Len() != 0 || strings.Contains(errOut.String(), "channel-secret-token") {
		t.Fatalf("ensure out leaked stdout=%q stderr=%q", out.String(), errOut.String())
	}
	written, err := os.ReadFile(outFile)
	if err != nil || string(written) != wantURL {
		t.Fatalf("written url = %q err=%v", string(written), err)
	}

	out.Reset()
	errOut.Reset()
	jsonOutFile := t.TempDir() + "/webhook-url.txt"
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--out", jsonOutFile, "--output", "json"}); code != 0 {
		t.Fatalf("ensure out json code=%d stderr=%q", code, errOut.String())
	}
	written, err = os.ReadFile(jsonOutFile)
	if err != nil || string(written) != wantURL {
		t.Fatalf("json written url = %q err=%v", string(written), err)
	}
	var jsonOutput map[string]any
	if err := json.Unmarshal([]byte(out.String()), &jsonOutput); err != nil {
		t.Fatalf("json stdout invalid: %v output=%q", err, out.String())
	}
	if jsonOutput["id"] != "wh-url" || jsonOutput["name"] != "ci-bot" || jsonOutput["token"] != nil || jsonOutput["url"] != nil || strings.Contains(out.String(), "channel-secret-token") || strings.Contains(out.String(), wantURLValue) || strings.Contains(out.String(), "<redacted>") {
		t.Fatalf("json stdout unsafe or incomplete: %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	tableOutFile := t.TempDir() + "/webhook-url.txt"
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--out", tableOutFile, "--output", "table"}); code != 0 {
		t.Fatalf("ensure out table code=%d stderr=%q", code, errOut.String())
	}
	written, err = os.ReadFile(tableOutFile)
	if err != nil || string(written) != wantURL {
		t.Fatalf("table written url = %q err=%v", string(written), err)
	}
	if !strings.Contains(out.String(), "ID") || !strings.Contains(out.String(), "wh-url") || !strings.Contains(out.String(), "ci-bot") || strings.Contains(out.String(), "channel-secret-token") || strings.Contains(out.String(), wantURLValue) || strings.Contains(out.String(), "<redacted>") {
		t.Fatalf("table stdout unsafe or incomplete: %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--verify-url"}); code != 0 {
		t.Fatalf("ensure verify code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "verified") || strings.Contains(out.String(), "channel-secret-token") || strings.Contains(out.String(), "/api/v1/channels/webhooks/wh-url/channel-secret-token") {
		t.Fatalf("ensure verify output = %q", out.String())
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "expected URL implies verify", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--expected-url", wantURLValue}},
		{name: "verify with expected URL", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--verify-url", "--expected-url", wantURLValue}},
		{name: "expected URL env implies verify", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--expected-url-env", "WEBHOOK_URL"}},
		{name: "verify with expected URL env", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--verify-url", "--expected-url-env", "WEBHOOK_URL"}},
	} {
		env["WEBHOOK_URL"] = wantURLValue
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), tc.args); code != 0 {
			t.Fatalf("%s code=%d stderr=%q", tc.name, code, errOut.String())
		}
		if !strings.Contains(out.String(), "matched expected URL") {
			t.Fatalf("%s output = %q", tc.name, out.String())
		}
		assertSecretSafe(tc.name)
	}

	out.Reset()
	errOut.Reset()
	mismatchURL := "https://example.invalid/api/v1/channels/webhooks/wh-url/other-secret-token"
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--expected-url", mismatchURL}); code == 0 || !strings.Contains(errOut.String(), "did not match expected URL") {
		t.Fatalf("ensure expected URL mismatch code=%d stderr=%q", code, errOut.String())
	}
	for _, leaked := range []string{"channel-secret-token", wantURLValue, mismatchURL} {
		if strings.Contains(out.String()+errOut.String(), leaked) {
			t.Fatalf("expected URL mismatch leaked %q: stdout=%q stderr=%q", leaked, out.String(), errOut.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot"}); code != 0 {
		t.Fatalf("ensure default code=%d stderr=%q", code, errOut.String())
	}
	if strings.Contains(out.String(), "channel-secret-token") || strings.Contains(out.String(), "/api/v1/channels/webhooks/wh-url/channel-secret-token") {
		t.Fatalf("ensure default leaked output = %q", out.String())
	}

	before := len(requests)
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--show-url", "--verify-url"}); code == 0 || !strings.Contains(errOut.String(), "use only one") {
		t.Fatalf("ensure URL exclusivity code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("exclusive URL modes contacted server: %v", requests[before:])
	}

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "show with expected URL", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--show-url", "--expected-url", wantURLValue}, want: "use only one"},
		{name: "out with expected URL", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--out", t.TempDir() + "/url.txt", "--expected-url", wantURLValue}, want: "use only one"},
		{name: "conflicting expected sources", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--verify-url", "--expected-url", wantURLValue, "--expected-url-env", "WEBHOOK_URL"}, want: "use only one of --expected-url or --expected-url-env"},
		{name: "missing expected URL env", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--expected-url-env", "MISSING_WEBHOOK_URL"}, want: "environment variable MISSING_WEBHOOK_URL is required"},
		{name: "empty expected URL env name", args: []string{"webhooks", "channels", "ensure", "channel-url", "--name", "ci-bot", "--expected-url-env", ""}, want: "non-empty environment variable name"},
	} {
		before = len(requests)
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), tc.args); code == 0 || !strings.Contains(errOut.String(), tc.want) {
			t.Fatalf("%s code=%d stderr=%q", tc.name, code, errOut.String())
		}
		if len(requests) != before {
			t.Fatalf("%s contacted server: %v", tc.name, requests[before:])
		}
		assertSecretSafe(tc.name)
	}
}

func TestChannelWebhookCommandsRedactionAndURLReveal(t *testing.T) {
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-webhook" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.EscapedPath() {
		case "/api/v1/channels/channel-a/webhooks":
			if r.Method != http.MethodGet {
				t.Fatalf("list method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"wh-1","name":"CI","profile_image_url":"https://images.example/bot.png","token":"channel-secret-token","url":"https://example.test/api/v1/channels/webhooks/wh-1/channel-secret-token"}]`)
		case "/api/v1/channels/channel-a/webhooks/create":
			if r.Method != http.MethodPost || string(body) != `{"name":"CI","profile_image_url":"https://images.example/bot.png"}` {
				t.Fatalf("create request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"wh-1","name":"CI","token":"channel-secret-token"}`)
		case "/api/v1/channels/channel-a/webhooks/wh-1/update":
			if r.Method != http.MethodPost || string(body) != `{"name":"Deploy","profile_image_url":"https://images.example/bot.png"}` {
				t.Fatalf("update request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"wh-1","name":"Deploy","token":"channel-secret-token"}`)
		case "/api/v1/channels/channel-a/webhooks/wh-1/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("delete method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		case "/api/v1/channels/denied/webhooks":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"detail":"no sk-webhook","token":"channel-secret-token","url":"https://example.test/api/v1/channels/webhooks/wh-1/channel-secret-token"}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-webhook"})
	for _, args := range [][]string{
		{"webhooks", "channels", "list", "channel-a"},
		{"webhooks", "channels", "get", "channel-a", "wh-1"},
		{"webhooks", "channels", "create", "channel-a", "--data", `{"name":"CI","profile_image_url":"https://images.example/bot.png"}`},
		{"webhooks", "channels", "update", "channel-a", "wh-1", "--data", `{"name":"Deploy","profile_image_url":"https://images.example/bot.png"}`},
	} {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
		if strings.Contains(out.String(), "channel-secret-token") || strings.Contains(out.String(), "/api/v1/channels/webhooks/wh-1/channel-secret-token") {
			t.Fatalf("default output leaked webhook secret for %v: %q", args, out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "create", "channel-a", "--data", `{"name":"CI","profile_image_url":"https://images.example/bot.png"}`, "--output", "json"}); code != 0 {
		t.Fatalf("json create code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "channel-secret-token") {
		t.Fatalf("json output should preserve server response: %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "url", "channel-a", "wh-1", "--show-url"}); code != 0 {
		t.Fatalf("url reveal code=%d stderr=%q", code, errOut.String())
	}
	wantURL := server.URL + "/api/v1/channels/webhooks/wh-1/channel-secret-token\n"
	if out.String() != wantURL {
		t.Fatalf("url reveal = %q, want %q", out.String(), wantURL)
	}

	out.Reset()
	errOut.Reset()
	outFile := t.TempDir() + "/webhook-url.txt"
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "url", "channel-a", "wh-1", "--out", outFile}); code != 0 {
		t.Fatalf("url out code=%d stderr=%q", code, errOut.String())
	}
	if out.Len() != 0 || strings.Contains(errOut.String(), "channel-secret-token") {
		t.Fatalf("url out leaked stdout=%q stderr=%q", out.String(), errOut.String())
	}
	written, err := os.ReadFile(outFile)
	if err != nil || string(written) != wantURL {
		t.Fatalf("written url = %q err=%v", string(written), err)
	}

	before := len(requests)
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "delete", "channel-a", "wh-1"}); code == 0 {
		t.Fatalf("delete without --yes code=0")
	}
	if len(requests) != before || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("delete confirmation stderr=%q requests=%v", errOut.String(), requests[before:])
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "delete", "channel-a", "wh-1", "--yes"}); code != 0 {
		t.Fatalf("delete code=%d stderr=%q", code, errOut.String())
	}

	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "list", "denied"}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") {
		t.Fatalf("forbidden code=%d stderr=%q", code, errOut.String())
	}
	for _, leaked := range []string{"sk-webhook", "channel-secret-token", "/api/v1/channels/webhooks/wh-1/channel-secret-token"} {
		if strings.Contains(errOut.String(), leaked) {
			t.Fatalf("forbidden error leaked %q: %q", leaked, errOut.String())
		}
	}
}

func TestEventWebhookCommandsLifecycleAndRedaction(t *testing.T) {
	payload := t.TempDir() + "/event-webhook.json"
	if err := os.WriteFile(payload, []byte(`{"name":"Audit","url":"https://hooks.example/secret","enabled":true}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-events" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.EscapedPath() {
		case "/api/events":
			if r.Method != http.MethodGet {
				t.Fatalf("catalog method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"name":"chat.created","description":"Chat created"}]`)
		case "/api/events/webhooks":
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `[{"id":"ev-1","name":"Audit","enabled":true,"url":"https://hooks.example/secret","events":["chat.created"]}]`)
				return
			}
			if r.Method != http.MethodPost || string(body) != `{"name":"Audit","url":"https://hooks.example/secret","enabled":true}` {
				t.Fatalf("create request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"id":"ev-1","name":"Audit","url":"https://hooks.example/secret","enabled":true}`)
		case "/api/events/webhooks/ev-1":
			if r.Method == http.MethodDelete {
				_, _ = io.WriteString(w, `true`)
				return
			}
			if r.Method != http.MethodPut {
				t.Fatalf("event update method = %s", r.Method)
			}
			var decoded map[string]any
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatalf("decode update body %q: %v", string(body), err)
			}
			if _, ok := decoded["enabled"].(bool); !ok {
				t.Fatalf("enabled not preserved/set in body: %#v", decoded)
			}
			if decoded["name"] != "Audit" || decoded["url"] != "https://hooks.example/secret" {
				t.Fatalf("fields not preserved in body: %#v", decoded)
			}
			_ = json.NewEncoder(w).Encode(decoded)
		case "/api/events/webhooks/bad":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"detail":"invalid url","url":"https://hooks.example/secret"}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-events"})
	for _, args := range [][]string{
		{"webhooks", "events", "catalog"},
		{"webhooks", "events", "list"},
		{"webhooks", "events", "get", "ev-1"},
		{"webhooks", "events", "create", "--file", payload},
		{"webhooks", "events", "enable", "ev-1"},
		{"webhooks", "events", "disable", "ev-1"},
	} {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
		if strings.Contains(out.String(), "https://hooks.example/secret") {
			t.Fatalf("default output leaked event URL for %v: %q", args, out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "events", "get", "ev-1", "--output", "json"}); code != 0 {
		t.Fatalf("event json get code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "https://hooks.example/secret") {
		t.Fatalf("json output should preserve destination URL: %q", out.String())
	}

	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "events", "update", "bad", "--data", `{"url":"not-a-url"}`}); code == 0 || !strings.Contains(errOut.String(), "400 Bad Request") {
		t.Fatalf("invalid payload code=%d stderr=%q", code, errOut.String())
	}
	if strings.Contains(errOut.String(), "https://hooks.example/secret") {
		t.Fatalf("validation error leaked destination URL: %q", errOut.String())
	}
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer sk-events" {
			t.Fatalf("Authorization = %q", got)
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"detail":"no sk-events","url":"https://hooks.example/secret"}`)
	}))
	defer denied.Close()
	deniedApp, _, deniedErr := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": denied.URL, "OPEN_WEBUI_API_KEY": "sk-events"})
	if code := deniedApp.Run(context.Background(), []string{"webhooks", "events", "list"}); code == 0 || !strings.Contains(deniedErr.String(), "403 Forbidden") {
		t.Fatalf("denied code=%d stderr=%q", code, deniedErr.String())
	}
	if strings.Contains(deniedErr.String(), "sk-events") || strings.Contains(deniedErr.String(), "https://hooks.example/secret") {
		t.Fatalf("authorization error leaked secret: %q", deniedErr.String())
	}

	before := len(requests)
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "events", "delete", "ev-1"}); code == 0 || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("delete without --yes code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("delete without --yes contacted server")
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"webhooks", "events", "delete", "ev-1", "--yes"}); code != 0 {
		t.Fatalf("delete code=%d stderr=%q", code, errOut.String())
	}
}

func TestWebhookEnsureCreateIdentity(t *testing.T) {
	for _, source := range []string{"data", "file"} {
		t.Run(source, func(t *testing.T) {
			gets, posts := 0, 0
			app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					gets++
					_, _ = io.WriteString(w, `[]`)
				} else {
					posts++
					_, _ = io.WriteString(w, `{"name":"Different"}`)
				}
			})
			value := `{"name":"Different"}`
			if source == "file" {
				path := filepath.Join(t.TempDir(), "webhook.json")
				if err := os.WriteFile(path, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
				value = path
			}
			args := []string{"webhooks", "channels", "ensure", "channel-a", "--name", "Expected", "--" + source, value, "--output", "json"}
			for i := 0; i < 2; i++ {
				if code := app.Run(context.Background(), args); code == 0 || posts != 0 || gets != i+1 || out.Len() != 0 {
					t.Fatalf("code=%d gets=%d posts=%d stdout=%s stderr=%s", code, gets, posts, out, errOut)
				}
			}
		})
	}

	t.Run("invalid utf8 names rejected cleanly before HTTP", func(t *testing.T) {
		calls := 0
		app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
			calls++
			_, _ = io.WriteString(w, `{}`)
		})
		rawInvalid := "bad\xff"
		code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-a", "--name", rawInvalid})
		if code != 1 || calls != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "valid UTF-8") {
			t.Fatalf("ensure invalid utf8: code=%d calls=%d stdout=%q stderr=%q", code, calls, out.String(), errOut.String())
		}

		out.Reset()
		errOut.Reset()
		code = app.Run(context.Background(), []string{"webhooks", "channels", "create", "channel-a", "--data", "{\"name\":\"" + rawInvalid + "\"}"})
		if code != 1 || calls != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "valid UTF-8") {
			t.Fatalf("create invalid utf8: code=%d calls=%d stdout=%q stderr=%q", code, calls, out.String(), errOut.String())
		}
	})
}

func TestWebhookEnsureExistingDoesNotReadCreateBody(t *testing.T) {
	for _, flags := range [][]string{
		{"--data", `{"name":"Different"}`}, {"--data", `invalid JSON`}, {"--file", "/missing/synthetic/webhook.json"},
	} {
		calls := 0
		app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.Method != http.MethodGet {
				t.Errorf("unexpected mutation %s", r.Method)
			}
			_, _ = io.WriteString(w, `[{"id":"hook-a","name":"Expected","token":"synthetic-hook"}]`)
		})
		args := append([]string{"webhooks", "channels", "ensure", "channel-a", "--name", "Expected", "--output", "json"}, flags...)
		if code := app.Run(context.Background(), args); code != 0 || calls != 1 {
			t.Errorf("code=%d calls=%d stderr=%s", code, calls, errOut)
		}
	}
}

func TestWebhookEnsurePreservesMatchingLiteralBody(t *testing.T) {
	literal := `{"name":" Expected ","profile_image_url":"https://example.invalid/image.png"}`
	var sent string
	app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `[]`)
			return
		}
		data, _ := io.ReadAll(r.Body)
		sent = string(data)
		_, _ = io.WriteString(w, sent)
	})
	if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "channel-a", "--name", " Expected ", "--data", literal, "--output", "json"}); code != 0 || sent != literal {
		t.Fatalf("code=%d sent=%s stderr=%s", code, sent, errOut)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(sent), &decoded); err != nil || !reflect.DeepEqual(decoded["name"], " Expected ") {
		t.Fatalf("literal identity modified: %v", decoded)
	}
}

func TestWebhookReplacementContract(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		wantName  string
		wantImage any
		valid     bool
	}{
		{name: "create requires payload", args: []string{"create", "c"}},
		{name: "create blank name", args: []string{"create", "c", "--data", `{"name":" "}`}},
		{name: "create missing name", args: []string{"create", "c", "--data", `{}`}},
		{name: "create named", args: []string{"create", "c", "--data", `{"name":"New"}`}, wantName: "New", valid: true},
		{name: "update replacement does not prefetch or merge", args: []string{"update", "c", "w", "--data", `{"name":"Raw"}`}, wantName: "Raw", valid: true},
		{name: "update with explicit image", args: []string{"update", "c", "w", "--data", `{"name":"Old","profile_image_url":"new-image"}`}, wantName: "Old", wantImage: "new-image", valid: true},
		{name: "update requires payload", args: []string{"update", "c", "w"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gets, posts := 0, 0
			// Model the original replacement form: omitted image becomes null.
			stored := map[string]any{"name": "Old", "profile_image_url": "old-image"}
			app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					gets++
					_, _ = io.WriteString(w, `[{"id":"w","name":"Old","profile_image_url":"old-image","token":"secret"}]`)
					return
				}
				posts++
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if name, ok := body["name"].(string); !ok || strings.TrimSpace(name) == "" {
					w.WriteHeader(422)
					return
				}
				stored["name"], stored["profile_image_url"] = body["name"], body["profile_image_url"]
				_ = json.NewEncoder(w).Encode(stored)
			})
			code := app.Run(context.Background(), append([]string{"webhooks", "channels"}, tc.args...))
			if !tc.valid {
				if code == 0 || gets+posts != 0 {
					t.Fatalf("invalid code=%d gets=%d posts=%d stderr=%s", code, gets, posts, errOut)
				}
				return
			}
			if code != 0 || gets != 0 || posts != 1 || stored["name"] != tc.wantName || stored["profile_image_url"] != tc.wantImage {
				t.Fatalf("code=%d gets=%d posts=%d stored=%v stderr=%s", code, gets, posts, stored, errOut)
			}
		})
	}
}

func TestWebhooksSanitizationAndEnsurePipelines(t *testing.T) {
	t.Run("table redacts all sensitive key spellings and embedded channel webhook URLs", func(t *testing.T) {
		app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `[{"id":"wh-1","token":"secret-tok","webhook-token":"secret-tok-2","destination_url":"https://hooks.example.test/secret","note":"see https://webui.example.test/api/v1/channels/webhooks/wh-1/secret-tok","count":42}]`)
		})
		if code := app.Run(context.Background(), []string{"webhooks", "channels", "list", "ch-1"}); code != 0 {
			t.Fatalf("code=%d stderr=%s", code, errOut)
		}
		got := out.String()
		for _, leaked := range []string{"secret-tok", "secret-tok-2", "https://hooks.example.test/secret", "/api/v1/channels/webhooks/wh-1/secret-tok"} {
			if strings.Contains(got, leaked) {
				t.Fatalf("table leaked %q:\n%s", leaked, got)
			}
		}
		if !strings.Contains(got, "wh-1") || !strings.Contains(got, "<redacted>") {
			t.Fatalf("unexpected table output:\n%s", got)
		}
	})

	t.Run("table redaction preserves non-string values under sensitive keys while metadata omits them", func(t *testing.T) {
		app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "synthetic-api-key"})
		body := []byte(`{"id":"wh-1","token":12345,"webhook_url":"https://hooks.example.test/s","nested":{"callback-url":"https://cb.example.test/x","items":["https://webui.example.test/api/v1/channels/webhooks/wh-1/t","safe"]}}`)
		if code := app.writeWebhookStructured(globalOptions{}, body, "table"); code != 0 {
			t.Fatalf("code=%d stderr=%s", code, errOut)
		}
		if !strings.Contains(out.String(), "12345") || strings.Contains(out.String(), "https://hooks.example.test/s") {
			t.Fatalf("unexpected table output:\n%s", out.String())
		}
	})

	t.Run("writeWebhookStructured fails closed on non-JSON in table mode and keeps scalar/empty-object handling", func(t *testing.T) {
		badApp, badOut, badErr := newTestApp(t, nil)
		if code := badApp.writeWebhookStructured(globalOptions{}, []byte(`{"token":"raw-secret","url":"https://webui.example.test/api/v1/channels/webhooks/wh-1/raw-secret"`), "table"); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "expected JSON") || strings.Contains(badOut.String()+badErr.String(), "raw-secret") {
			t.Fatalf("malformed table response: code=%d stdout=%q stderr=%q", code, badOut.String(), badErr.String())
		}
		for _, tc := range []struct {
			name, body, format, want string
		}{
			{"invalid-json-raw-json-mode", "plain text", "json", "plain text"},
			{"bool-table", "true", "table", "true"},
			{"bool-json", "true", "json", "true"},
			{"empty-object-table", "{}", "table", "{}"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app, out, errOut := newTestApp(t, nil)
				if code := app.writeWebhookStructured(globalOptions{}, []byte(tc.body), tc.format); code != 0 || errOut.Len() != 0 {
					t.Fatalf("code=%d stderr=%s", code, errOut)
				}
				if out.String() != tc.want {
					t.Fatalf("got=%q want=%q", out.String(), tc.want)
				}
			})
		}

		// Webhook list decoder fails closed on null / non-array / null entries
		// so ensure never treats malformed list responses as empty and creates duplicates.
		for _, body := range []string{"null", `{"items":[]}`, "[null]"} {
			posts := 0
			app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts++
				}
				_, _ = io.WriteString(w, body)
			})
			if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "ch-1", "--name", "bot", "--data", `{"name":"bot"}`}); code == 0 || posts != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "decode webhook list response:") {
				t.Fatalf("malformed list %q: code=%d posts=%d stdout=%q stderr=%q", body, code, posts, out.String(), errOut.String())
			}
		}
	})

	t.Run("ensure create preserves raw server JSON bytes and metadata strips nested secrets", func(t *testing.T) {
		rawCreated := "{\n  \"name\": \"ci-bot\",\n  \"id\": \"wh-new\",\n  \"token\": \"secret-new\",\n  \"webhook_token_hash\": \"hash-new\",\n  \"nested\": {\"target_url\": \"https://target.example.test/s\", \"note\": \"ref https://webui.example.test/api/v1/channels/webhooks/wh-new/secret-new\", \"ok\": true}\n}\n"
		app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_, _ = io.WriteString(w, rawCreated)
		})
		if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "ch-1", "--name", "ci-bot", "--data", `{"name":"ci-bot"}`, "--output", "json"}); code != 0 {
			t.Fatalf("ensure create json code=%d stderr=%s", code, errOut)
		}
		if out.String() != rawCreated {
			t.Fatalf("ensure create json did not preserve raw bytes:\ngot =%q\nwant=%q", out.String(), rawCreated)
		}

		out.Reset()
		errOut.Reset()
		outFile := filepath.Join(t.TempDir(), "url.txt")
		if code := app.Run(context.Background(), []string{"webhooks", "channels", "ensure", "ch-1", "--name", "ci-bot", "--data", `{"name":"ci-bot"}`, "--out", outFile, "--output", "json"}); code != 0 {
			t.Fatalf("ensure create out+json code=%d stderr=%s", code, errOut)
		}
		var meta map[string]any
		if err := json.Unmarshal([]byte(out.String()), &meta); err != nil {
			t.Fatalf("invalid metadata json: %v output=%q", err, out.String())
		}
		if _, hasToken := meta["token"]; hasToken {
			t.Fatalf("metadata leaked token: %v", meta)
		}
		if _, hasHash := meta["webhook_token_hash"]; hasHash {
			t.Fatalf("metadata leaked webhook_token_hash: %v", meta)
		}
		nested, _ := meta["nested"].(map[string]any)
		if _, hasTarget := nested["target_url"]; hasTarget || nested["note"] != "" || nested["ok"] != true {
			t.Fatalf("nested metadata unexpected: %#v", nested)
		}
	})

	t.Run("channel webhook create validation errors and canonical url token/id contract", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
			want string
		}{
			{"invalid json", []string{"webhooks", "channels", "create", "ch-1", "--data", "{bad"}, "channel webhook payload must be a JSON object with a name"},
			{"null json", []string{"webhooks", "channels", "create", "ch-1", "--data", "null"}, "a non-empty webhook name is required"},
			{"non-string name", []string{"webhooks", "channels", "create", "ch-1", "--data", `{"name":123}`}, "a non-empty webhook name is required"},
			{"url both flags", []string{"webhooks", "channels", "url", "ch-1", "wh-1", "--show-url", "--out", "/tmp/unused"}, "use only one of --show-url or --out"},
			{"url neither flag", []string{"webhooks", "channels", "url", "ch-1", "wh-1"}, "revealing a channel webhook URL requires --show-url or --out"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) { calls++ })
				if code := app.Run(context.Background(), tc.args); code == 0 || calls != 0 || !strings.Contains(errOut.String(), tc.want) {
					t.Fatalf("code=%d calls=%d stderr=%q want=%q", code, calls, errOut.String(), tc.want)
				}
			})
		}

		// Legacy webhook_token is rejected by channelWebhookURL (not accepted as input fallback), and missing id is not fabricated.
		app, out, errOut := surfaceTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "synthetic-api-key"}, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/channels/legacy/webhooks":
				_, _ = io.WriteString(w, `[{"id":"wh-1","name":"Legacy","webhook_token":"alt-secret"}]`)
			case "/api/v1/channels/denied/webhooks/wh-1/update":
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"detail":"denied synthetic-api-key"}`)
			}
		})
		if code := app.Run(context.Background(), []string{"webhooks", "channels", "url", "legacy", "wh-1", "--show-url"}); code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "did not include an id and token") {
			t.Fatalf("legacy webhook_token should fail: code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
		}
		if _, _, err := app.channelWebhookURL(globalOptions{}, map[string]any{"token": "tok"}); err == nil || !strings.Contains(err.Error(), "did not include an id and token") {
			t.Fatalf("missing id should fail: err=%v", err)
		}
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"webhooks", "channels", "update", "denied", "wh-1", "--data", `{"name":"Renamed"}`}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") || strings.Contains(errOut.String(), "synthetic-api-key") {
			t.Fatalf("denied update code=%d stderr=%q", code, errOut.String())
		}
	})

	t.Run("event webhook get, enable, disable preserve fields and redact table output", func(t *testing.T) {
		var sent []byte
		app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `[{"id":"ev-1","name":"Audit","enabled":false,"url":"https://hooks.example.test/ev","events":["*"]}]`)
				return
			}
			sent, _ = io.ReadAll(r.Body)
			_, _ = w.Write(sent)
		})
		if code := app.Run(context.Background(), []string{"webhooks", "events", "enable", "ev-1"}); code != 0 {
			t.Fatalf("enable code=%d stderr=%q", code, errOut.String())
		}
		var updated map[string]any
		if err := json.Unmarshal(sent, &updated); err != nil || updated["enabled"] != true || updated["name"] != "Audit" || updated["url"] != "https://hooks.example.test/ev" {
			t.Fatalf("unexpected PUT body: %s err=%v", sent, err)
		}
		if strings.Contains(out.String(), "https://hooks.example.test/ev") || !strings.Contains(out.String(), "ev-1") {
			t.Fatalf("unexpected enable table output:\n%s", out.String())
		}
	})
}
