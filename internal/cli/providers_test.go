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

func TestProviderPassthroughGuardsRawAndStreaming(t *testing.T) {
	payload := t.TempDir() + "/request.json"
	if err := os.WriteFile(payload, []byte(`{"model":"m1","stream":true}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if got := r.Header.Get("Authorization"); got != "Bearer sk-provider" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.URL.Path {
		case "/openai/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"m1"}]}`)
		case "/openai/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || string(body) != `{"model":"m1","stream":true}` {
				t.Fatalf("request = %s body=%q", r.Method, string(body))
			}
			_, _ = io.WriteString(w, "chunk1\n")
			_, _ = io.WriteString(w, "chunk2\n")
		case "/ollama/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"llama"}]}`)
		case "/openai/config/update":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"detail":"bad sk-provider"}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-provider"})
	if code := app.Run(context.Background(), []string{"providers", "openai", "models"}); code != 0 || !strings.Contains(out.String(), "m1") {
		t.Fatalf("models code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"providers", "ollama", "tags"}); code != 0 || !strings.Contains(out.String(), "llama") {
		t.Fatalf("tags code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"providers", "openai", "request", "--method", "POST", "--file", payload, "--stream", "/chat/completions"}); code != 0 || !strings.Contains(out.String(), "chunk1\nchunk2") {
		t.Fatalf("stream code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"providers", "openai", "request", "https://api.openai.com/v1/models"}); code == 0 || !strings.Contains(errOut.String(), "routed through Open WebUI") {
		t.Fatalf("external url code=%d stderr=%q", code, errOut.String())
	}
	for _, tc := range []struct {
		name   string
		args   []string
		secret string
	}{
		{"explicit token", []string{"--token", "synthetic-audit-secret", "providers", "openai", "request", "/synthetic-audit-secret%ZZ"}, "synthetic-audit-secret"},
		{"env token", []string{"providers", "openai", "request", "/sk-provider%ZZ"}, "sk-provider"},
	} {
		out.Reset()
		errOut.Reset()
		before := requests
		if code := app.Run(context.Background(), tc.args); code == 0 || requests != before || out.Len() != 0 || !strings.Contains(errOut.String(), "invalid provider passthrough path") || strings.Contains(errOut.String(), tc.secret) {
			t.Fatalf("malformed path (%s) code=%d requests=%d/%d out=%q stderr=%q", tc.name, code, requests, before, out.String(), errOut.String())
		}
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"providers", "openai", "request", "--header", "Authorization: Bearer upstream", "/models"}); code == 0 || !strings.Contains(errOut.String(), "Authorization header") || strings.Contains(errOut.String(), "upstream") {
		t.Fatalf("authorization override code=%d stderr=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"providers", "openai", "config", "update", "--data", `{}`}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") {
		t.Fatalf("config update code=%d stderr=%q", code, errOut.String())
	}
	if strings.Contains(errOut.String(), "sk-provider") || !strings.Contains(errOut.String(), "<redacted>") {
		t.Fatalf("provider token leaked: %q", errOut.String())
	}

	for _, family := range []string{"openai", "ollama"} {
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"providers", family, "config", "set", "--data", `{}`}); code == 0 || !strings.Contains(errOut.String(), `unknown command "set"`) {
			t.Fatalf("providers %s config set code=%d stderr=%q", family, code, errOut.String())
		}
	}

	for _, badMethod := range []string{"post", " POST ", ""} {
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"providers", "openai", "request", "--method", badMethod, "/chat/completions"}); code == 0 || !strings.Contains(errOut.String(), "unsupported HTTP method") {
			t.Fatalf("bad method %q code=%d stderr=%q", badMethod, code, errOut.String())
		}
	}

	// Explicit table envelopes for openai models ("data"), ollama models ("data"), and ollama tags/ps ("models").
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"providers", "openai", "models", "--output", "table"}); code != 0 || !strings.Contains(out.String(), "ID") || !strings.Contains(out.String(), "m1") {
		t.Fatalf("openai models table code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"providers", "ollama", "tags", "--output", "table"}); code != 0 || !strings.Contains(out.String(), "NAME") || !strings.Contains(out.String(), "llama") {
		t.Fatalf("ollama tags table code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	badApp, badOut, badErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"items":[{"id":"m1"}]}`)
	})
	if code := badApp.Run(context.Background(), []string{"providers", "openai", "models", "--output", "table"}); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "response must contain data") {
		t.Fatalf("wrong openai models envelope code=%d out=%q stderr=%q", code, badOut.String(), badErr.String())
	}
}
