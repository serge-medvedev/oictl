package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAPIValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{
			name: "missing endpoint",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api"},
			want: "usage: oictl api <endpoint> [--method METHOD]",
		},
		{
			name: "too many endpoints",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/one", "/two"},
			want: "usage: oictl api <endpoint> [--method METHOD]",
		},
		{
			name: "positional method rejected",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "POST", "/api/models"},
			want: "usage: oictl api <endpoint> [--method METHOD]",
		},
		{
			name: "missing url",
			env:  map[string]string{"OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/api/models"},
			want: "Open WebUI URL is required",
		},
		{
			name: "legacy url env ignored",
			env:  map[string]string{"OPEN_WEBUI_BASE_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/api/models"},
			want: "Open WebUI URL is required",
		},
		{
			name: "missing credential",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test"},
			args: []string{"api", "/api/models"},
			want: "OPEN_WEBUI_API_KEY is required",
		},
		{
			name: "empty custom api key header",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "--api-key-header", "", "/api/models"},
			want: "custom API key header name cannot be empty",
		},
		{
			name: "whitespace custom api key header",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/api/models", "--api-key-header", "   "},
			want: "custom API key header name cannot be empty",
		},
		{
			name: "empty method",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/api/models", "--method", ""},
			want: "--method requires a nonempty HTTP method",
		},
		{
			name: "whitespace-only method",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/api/models", "--method", "   "},
			want: "invalid method",
		},
		{
			name: "padded method",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/api/models", "--method", " POST "},
			want: "invalid method",
		},
		{
			name: "empty file path",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "/api/models", "--method", "POST", "--file", ""},
			want: "--file requires a nonempty path",
		},
		{
			name: "malformed header",
			env:  map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "secret"},
			args: []string{"api", "--header", "bad", "/api/models"},
			want: "malformed header",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, out, errOut := newTestApp(t, tt.env)
			calls := 0
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`))}, nil
			})}

			code := app.Run(context.Background(), tt.args)

			if code == 0 {
				t.Fatalf("exit code = 0, want non-zero")
			}
			if calls != 0 {
				t.Fatalf("requests = %d, want 0", calls)
			}
			if out.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", out.String())
			}
			if !strings.Contains(errOut.String(), tt.want) {
				t.Fatalf("stderr missing %q:\n%s", tt.want, errOut.String())
			}
			if strings.Contains(errOut.String(), "secret") {
				t.Fatalf("stderr leaked credential: %q", errOut.String())
			}
		})
	}
}

func TestAPISuccessUsesDefaultBearerAuthAndGET(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/models" {
			t.Fatalf("path = %q, want /api/models", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Fatalf("method = %q, want GET", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test" {
			t.Fatalf("Authorization = %q, want bearer token", got)
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})

	code := app.Run(context.Background(), []string{"api", "/api/models"})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, errOut.String())
	}
	if out.String() != `{"ok":true}` {
		t.Fatalf("stdout = %q", out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errOut.String())
	}
}

func TestAPICustomAPIKeyHeaderSuppressesBearerAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("x-api-key"); got != "sk-test" {
			t.Fatalf("x-api-key = %q, want credential", got)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Fatalf("Authorization = %q, want empty", got)
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})

	code := app.Run(context.Background(), []string{"api", "--api-key-header", "x-api-key", "/api/models"})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, errOut.String())
	}
}

func TestAPIRequestConstructionSupportsHeadersMethodAndInlineBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{
			name: "options before endpoint",
			args: []string{
				"api",
				"--method", "POST",
				"--header", "Accept:application/json",
				"--header", "Content-Type:application/json",
				"--data", `{"name":"example"}`,
				"/api/example",
			},
		},
		{
			name: "options after endpoint",
			args: []string{
				"api",
				"/api/example",
				"--method", "POST",
				"--header", "Accept:application/json",
				"--header", "Content-Type:application/json",
				"--data", `{"name":"example"}`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %q, want POST", r.Method)
				}
				if got := r.Header.Get("Accept"); got != "application/json" {
					t.Errorf("Accept = %q", got)
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q", got)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read body: %v", err)
				}
				if string(body) != `{"name":"example"}` {
					t.Errorf("body = %q", string(body))
				}
				_, _ = io.WriteString(w, "ok")
			}))
			defer server.Close()

			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})

			if code := app.Run(context.Background(), tc.args); code != 0 {
				t.Fatalf("exit code = %d, want 0; stderr=%q", code, errOut.String())
			}
		})
	}
}

func TestAPIForwardsMethodVerbatim(t *testing.T) {
	for _, method := range []string{"PATCH", "DELETE", "post", "PURGE", "PROPFIND", "MKCOL"} {
		t.Run(method, func(t *testing.T) {
			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "sk-test"})
			calls := 0
			var gotMethod string
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				gotMethod = r.Method
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok"))}, nil
			})}

			if code := app.Run(context.Background(), []string{"api", "/api/example", "--method", method}); code != 0 || calls != 1 {
				t.Fatalf("exit code = %d calls = %d, want 0/1; stderr=%q", code, calls, errOut.String())
			}
			if gotMethod != method {
				t.Fatalf("method = %q, want verbatim %q", gotMethod, method)
			}
		})
	}
}

func TestAPIRequestConstructionSupportsFile(t *testing.T) {
	payload := t.TempDir() + "/payload.json"
	if err := os.WriteFile(payload, []byte(`{"from":"file"}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if string(body) != `{"from":"file"}` {
			t.Errorf("body = %q", string(body))
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})

	code := app.Run(context.Background(), []string{"api", "/api/example", "--method", "POST", "--file", payload})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, errOut.String())
	}
}

func TestAPIHTTPErrorWritesStatusAndBodyToStderr(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		want   []string
		reject []string
	}{
		{
			name:   "json error body redacted",
			body:   `{"detail":"unauthorized sk-test"}`,
			want:   []string{"401 Unauthorized", `{"detail":"unauthorized <redacted>"}`},
			reject: []string{"sk-test"},
		},
		{
			name:   "non-json error body omitted fail-closed",
			body:   "unauthorized sk-test",
			want:   []string{"401 Unauthorized", "<redacted non-JSON response body>"},
			reject: []string{"sk-test", "unauthorized"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})

			code := app.Run(context.Background(), []string{"api", "/api/models"})

			if code == 0 {
				t.Fatalf("exit code = 0, want non-zero")
			}
			if out.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", out.String())
			}
			for _, want := range tc.want {
				if strings.Count(errOut.String(), want) != 1 {
					t.Fatalf("stderr count(%q) = %d, want 1:\n%s", want, strings.Count(errOut.String(), want), errOut.String())
				}
			}
			for _, reject := range tc.reject {
				if strings.Contains(errOut.String(), reject) {
					t.Fatalf("stderr unexpectedly contained %q: %q", reject, errOut.String())
				}
			}
		})
	}
}

func TestAPITransportFailureWritesErrorToStderr(t *testing.T) {
	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "http://example.test", "OPEN_WEBUI_API_KEY": "sk-test"})
	app.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed")
	})}

	code := app.Run(context.Background(), []string{"api", "/api/models"})

	if code == 0 {
		t.Fatalf("exit code = 0, want non-zero")
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
	if !strings.Contains(errOut.String(), "dial failed") {
		t.Fatalf("stderr missing transport error:\n%s", errOut.String())
	}
	if strings.Contains(errOut.String(), "sk-test") {
		t.Fatalf("stderr leaked credential: %q", errOut.String())
	}
}

func TestTypedCommandUsesGlobalTargetAndToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/tags" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-global" {
			t.Fatalf("Authorization = %q", got)
		}
		_, _ = io.WriteString(w, `["ops"]`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, nil)
	code := app.Run(context.Background(), []string{"--base-url", server.URL, "--token", "sk-global", "models", "tags"})

	if code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if out.String() != `["ops"]` {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestAPIURLJoining(t *testing.T) {
	for _, tc := range []struct {
		name, envURL, flagURL, endpoint, want string
	}{
		{"plain", "https://webui.example.test", "", "api/models", "https://webui.example.test/api/models"},
		{"base slash", "https://webui.example.test/", "", "api/models", "https://webui.example.test/api/models"},
		{"endpoint slash", "https://webui.example.test", "", "/api/models", "https://webui.example.test/api/models"},
		{"both slashes", "https://webui.example.test/", "", "/api/models", "https://webui.example.test/api/models"},
		{"explicit URL wins", "https://env.example.test", "https://flag.example.test", "/api/models", "https://flag.example.test/api/models"},
		{"absolute endpoint", "https://webui.example.test", "", "https://other.example.test/api/models", "https://other.example.test/api/models"},
		{"base path and query", "https://webui.example.test/prefix/", "", "/api/models?tag=sample", "https://webui.example.test/prefix/api/models?tag=sample"},
		{"encoded endpoint path", "https://webui.example.test/prefix/", "", "/api/models/foo%2Fbar", "https://webui.example.test/prefix/api/models/foo%2Fbar"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": tc.envURL, "OPEN_WEBUI_API_KEY": "synthetic-token"})
			requests := 0
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if got := r.URL.String(); got != tc.want {
					t.Errorf("request URL = %q, want %q", got, tc.want)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`)), Header: http.Header{}}, nil
			})}
			args := []string{"api", tc.endpoint}
			if tc.flagURL != "" {
				args = append(args, "--base-url", tc.flagURL)
			}
			if code := app.Run(context.Background(), args); code != 0 || requests != 1 {
				t.Fatalf("code=%d requests=%d stderr=%s", code, requests, errOut)
			}
		})
	}
}
