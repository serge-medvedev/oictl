package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSCIMUsesDedicatedTokenAndPreservesResponses(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if got := r.Header.Get("Authorization"); got != "Bearer scim-secret" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.URL.Path {
		case "/api/v1/scim/v2/Users":
			if r.URL.Query().Get("startIndex") != "1" || r.URL.Query().Get("count") != "50" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"Resources":[{"id":"u1","userName":"user@example.test"}]}`)
		case "/api/v1/scim/v2/Users/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"detail":"missing scim-secret"}`)
		case "/api/v1/scim/v2/Groups/g1":
			if r.Method != http.MethodDelete {
				t.Fatalf("method = %s", r.Method)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "normal-token"})
	if code := app.Run(context.Background(), []string{"scim", "users", "list"}); code == 0 || !strings.Contains(errOut.String(), "SCIM token is required") {
		t.Fatalf("missing scim token code=%d stderr=%q", code, errOut.String())
	}
	if requests != 0 {
		t.Fatalf("normal API token was used for SCIM")
	}
	errOut.Reset()
	app.getenv = func(key string) string {
		if key == "OPEN_WEBUI_URL" {
			return server.URL
		}
		if key == "OPEN_WEBUI_SCIM_TOKEN" {
			return "scim-secret"
		}
		return ""
	}
	if code := app.Run(context.Background(), []string{"scim", "users", "list", "--start-index", "1", "--count", "50"}); code != 0 {
		t.Fatalf("scim list code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Resources") {
		t.Fatalf("scim stdout=%q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"scim", "users", "get", "missing"}); code == 0 || !strings.Contains(errOut.String(), "404 Not Found") {
		t.Fatalf("scim error code=%d stderr=%q", code, errOut.String())
	}
	if strings.Contains(errOut.String(), "scim-secret") || !strings.Contains(errOut.String(), "<redacted>") {
		t.Fatalf("SCIM token leaked: %q", errOut.String())
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"scim", "groups", "delete", "g1", "--yes"}); code != 0 {
		t.Fatalf("scim delete code=%d stderr=%q", code, errOut.String())
	}
}

func TestSCIMExplicitTableEnvelopes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/scim/v2/Users":
			_, _ = io.WriteString(w, `{"Resources":[{"id":"u1","userName":"user@example.test"}]}`)
		case "/api/v1/scim/v2/Groups":
			_, _ = io.WriteString(w, `{"items":[{"id":"g1"}]}`)
		case "/api/v1/scim/v2/ResourceTypes":
			_, _ = io.WriteString(w, `[{"id":"User","name":"User"}]`)
		case "/api/v1/scim/v2/Schemas":
			_, _ = io.WriteString(w, `[{"id":"urn:ietf:params:scim:schemas:core:2.0:User","name":"User"}]`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_SCIM_TOKEN": "scim-secret"})
	if code := app.Run(context.Background(), []string{"scim", "users", "list", "--output", "table"}); code != 0 || !strings.Contains(out.String(), "u1") {
		t.Fatalf("scim users table code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"scim", "resource-types", "--output", "table"}); code != 0 || !strings.Contains(out.String(), "User") {
		t.Fatalf("scim resource-types table code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"scim", "schemas", "--output", "table"}); code != 0 || !strings.Contains(out.String(), "User") {
		t.Fatalf("scim schemas table code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"scim", "groups", "list", "--output", "table"}); code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "response must contain Resources") {
		t.Fatalf("scim groups wrong envelope code=%d out=%q stderr=%q", code, out.String(), errOut.String())
	}
}
