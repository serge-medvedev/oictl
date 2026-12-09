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

func TestAutomationsLifecycleRequestsAndConfirmation(t *testing.T) {
	payload := t.TempDir() + "/automation.json"
	if err := os.WriteFile(payload, []byte(`{"title":"nightly","schedule":{"rrule":"bad"}}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		switch r.URL.Path {
		case "/api/v1/automations/list":
			if r.URL.Query().Get("status") != "active" || r.URL.Query().Get("page") != "1" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"items":[{"id":"a1","status":"active"}],"total":1}`)
		case "/api/v1/automations/create":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"rrule":"bad"`) {
				t.Fatalf("body = %q", string(body))
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"detail":"invalid RRULE"}`)
		case "/api/v1/automations/a1/toggle", "/api/v1/automations/a1/run":
			_, _ = io.WriteString(w, `{"id":"a1","status":"inactive"}`)
		case "/api/v1/automations/a1/runs":
			_, _ = io.WriteString(w, `[{"id":"r1","status":"ok"}]`)
		case "/api/v1/automations/a1/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-auto"})
	if code := app.Run(context.Background(), []string{"automations", "list", "--page", "1", "--status", "active"}); code != 0 {
		t.Fatalf("list code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "ID") || !strings.Contains(out.String(), "a1") || !strings.Contains(out.String(), "active") {
		t.Fatalf("list table = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"automations", "create", "--file", payload}); code == 0 || !strings.Contains(errOut.String(), "invalid RRULE") {
		t.Fatalf("create code=%d stderr=%q", code, errOut.String())
	}
	errOut.Reset()
	for _, args := range [][]string{{"automations", "toggle", "a1"}, {"automations", "run", "a1"}, {"automations", "runs", "list", "a1"}} {
		out.Reset()
		if code := app.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v code=%d stderr=%q", args, code, errOut.String())
		}
		errOut.Reset()
	}
	before := len(requests)
	if code := app.Run(context.Background(), []string{"automations", "delete", "a1"}); code == 0 || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("delete no yes code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("delete without --yes contacted server")
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"automations", "delete", "a1", "--yes"}); code != 0 || out.String() != "true" {
		t.Fatalf("delete code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}

	// Non-native bare array on automations list fails closed in table mode.
	badApp, badOut, badErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"id":"a1","status":"active"}]`)
	})
	if code := badApp.Run(context.Background(), []string{"automations", "list"}); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "response must contain items") {
		t.Fatalf("bare array automations list code=%d stdout=%q stderr=%q", code, badOut.String(), badErr.String())
	}
}
