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

func TestValveRequestsMapToToolAndFunctionEndpoints(t *testing.T) {
	dir := t.TempDir()
	outPath := dir + "/valves.json"
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		if got := r.Header.Get("Authorization"); got != "Bearer sk-valves" {
			t.Fatalf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/tools/id/weather_tool/valves", "/api/v1/tools/id/weather_tool/valves/spec", "/api/v1/tools/id/weather_tool/valves/user", "/api/v1/tools/id/weather_tool/valves/user/spec",
			"/api/v1/functions/id/fn_a/valves", "/api/v1/functions/id/fn_a/valves/spec", "/api/v1/functions/id/fn_a/valves/user", "/api/v1/functions/id/fn_a/valves/user/spec":
			if r.Method != http.MethodGet {
				t.Fatalf("%s method = %s, want GET", r.URL.Path, r.Method)
			}
			_, _ = io.WriteString(w, `{"path":"`+r.URL.Path+`"}`)
		case "/api/v1/tools/id/weather_tool/valves/update", "/api/v1/tools/id/weather_tool/valves/user/update":
			if r.Method != http.MethodPost || string(body) != `{"enabled":true}` {
				t.Fatalf("tool update request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"accepted":true}`)
		case "/api/v1/functions/id/fn_a/valves/update", "/api/v1/functions/id/fn_a/valves/user/update":
			if r.Method != http.MethodPost || string(body) != `{"level":2}` {
				t.Fatalf("function update request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, `{"accepted":true}`)
		case "/api/v1/tools/id/denied/valves":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"detail":"bad sk-valves"}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-valves"})
	commands := [][]string{
		{"tools", "valves", "get", "weather_tool"},
		{"tools", "valves", "spec", "weather_tool"},
		{"tools", "valves", "update", "weather_tool", "--data", `{"enabled":true}`},
		{"tools", "valves", "user", "get", "weather_tool"},
		{"tools", "valves", "user", "spec", "weather_tool"},
		{"tools", "valves", "user", "update", "weather_tool", "--data", `{"enabled":true}`},
		{"functions", "valves", "get", "fn_a"},
		{"functions", "valves", "spec", "fn_a"},
		{"functions", "valves", "update", "fn_a", "--data", `{"level":2}`},
		{"functions", "valves", "user", "get", "fn_a"},
		{"functions", "valves", "user", "spec", "fn_a", "--out", outPath},
		{"functions", "valves", "user", "update", "fn_a", "--data", `{"level":2}`},
	}
	for _, args := range commands {
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
	}
	if body, err := os.ReadFile(outPath); err != nil || !strings.Contains(string(body), "/api/v1/functions/id/fn_a/valves/user/spec") {
		t.Fatalf("out file = %q, err=%v", string(body), err)
	}
	for _, want := range []string{
		"GET /api/v1/tools/id/weather_tool/valves", "GET /api/v1/tools/id/weather_tool/valves/spec", "POST /api/v1/tools/id/weather_tool/valves/update", "GET /api/v1/tools/id/weather_tool/valves/user", "GET /api/v1/tools/id/weather_tool/valves/user/spec", "POST /api/v1/tools/id/weather_tool/valves/user/update",
		"GET /api/v1/functions/id/fn_a/valves", "GET /api/v1/functions/id/fn_a/valves/spec", "POST /api/v1/functions/id/fn_a/valves/update", "GET /api/v1/functions/id/fn_a/valves/user", "GET /api/v1/functions/id/fn_a/valves/user/spec", "POST /api/v1/functions/id/fn_a/valves/user/update",
	} {
		if !containsRequest(requests, want) {
			t.Fatalf("missing request %s in %v", want, requests)
		}
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"tools", "valves", "get", "denied"}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") || !strings.Contains(errOut.String(), "<redacted>") || strings.Contains(errOut.String(), "sk-valves") {
		t.Fatalf("denied code=%d stderr=%q", code, errOut.String())
	}
}

func TestValveValidationErrorsDoNotContactServer(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()

	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"tools", "valves", "bogus", "weather_tool"}, want: `unknown command "bogus"`},
		{args: []string{"tools", "valves", "get"}, want: "usage: oictl tools valves get <tool-id>"},
		{args: []string{"tools", "valves", "user"}, want: "usage: oictl tools valves user <get|spec|update> <tool-id>"},
		{args: []string{"functions", "valves", "user", "bogus", "fn_a"}, want: `unknown command "bogus"`},
		{args: []string{"functions", "valves", "update", "fn_a"}, want: "a valve payload is required"},
		{args: []string{"functions", "valves", "user", "update", "fn_a"}, want: "a valve payload is required"},
	}
	for _, tt := range tests {
		app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-secret"})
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
		if strings.Contains(errOut.String(), "sk-secret") {
			t.Fatalf("%v stderr leaked credential: %q", tt.args, errOut.String())
		}
		if requests != before {
			t.Fatalf("%v contacted server", tt.args)
		}
	}
}

func TestValveUpdateSupportsStdinPayload(t *testing.T) {
	stdin, err := os.CreateTemp(t.TempDir(), "stdin-*.json")
	if err != nil {
		t.Fatalf("create stdin file: %v", err)
	}
	defer stdin.Close()
	if _, err := stdin.WriteString(`{"from":"stdin"}`); err != nil {
		t.Fatalf("write stdin: %v", err)
	}
	if _, err := stdin.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("seek stdin: %v", err)
	}
	// Sequential real-process stdio check (no t.Parallel in this package);
	// exercises --file - without adding a production stdin mock solely for tests.
	oldStdin := os.Stdin
	os.Stdin = stdin
	defer func() { os.Stdin = oldStdin }()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/functions/id/fn_a/valves/user/update" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"from":"stdin"}` {
			t.Fatalf("body = %q", string(body))
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-valves"})
	if code := app.Run(context.Background(), []string{"functions", "valves", "user", "update", "fn_a", "--file", "-"}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if out.String() != `{"ok":true}` {
		t.Fatalf("stdout = %q", out.String())
	}
}
