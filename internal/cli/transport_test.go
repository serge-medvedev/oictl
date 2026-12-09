package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestStatusAndDecodedJSONRedaction(t *testing.T) {
	for _, body := range []string{
		`{"detail":"\u0073ynthetic","nested":["prefix synthetic suffix"],"n":9007199254740993}`,
		`{"\u0073ynthetic":"key also contains credential"}`,
		`"\u0073ynthetic"`, `synthetic plain failure`,
	} {
		app, _ := coreTestApp(t, `true`)
		var diagnostics strings.Builder
		app.err = &diagnostics
		app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 401, Status: "401 synthetic", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})
		_, err := app.doRequest(context.Background(), globalOptions{}, requestSpec{path: "/error", authRequired: true})
		if err == nil || strings.Contains(err.Error(), "synthetic") || strings.Contains(diagnostics.String(), "synthetic") || strings.Contains(diagnostics.String(), `\u0073ynthetic`) {
			t.Errorf("body=%q err=%v stderr=%q", body, err, diagnostics.String())
		}
		if diagnostics.Len() != 0 {
			t.Fatalf("transport emitted diagnostics: %s", &diagnostics)
		}
		var status httpStatusError
		if !errors.As(err, &status) || status.status != "401 Unauthorized" || !strings.Contains(status.body, "redacted") {
			t.Errorf("status=%+v err=%v", status, err)
		}
		if strings.HasPrefix(body, "{") || strings.HasPrefix(body, `"`) {
			if !json.Valid([]byte(status.body)) {
				t.Errorf("body=%q redacted JSON became invalid: %q", body, status.body)
			}
		} else if status.body != "<redacted non-JSON response body>" {
			t.Errorf("non-JSON body=%q got %q, want fail-closed placeholder", body, status.body)
		}
		if strings.Contains(body, "9007199254740993") && !strings.Contains(status.body, "9007199254740993") {
			t.Errorf("numeric diagnostic changed: %s", status.body)
		}
	}

	t.Run("cli token flag and env credential redacted across HTTP error statuses", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			args       []string
			statusCode int
			statusText string
			secret     string
		}{
			{"400 env", []string{"api", "/error"}, http.StatusBadRequest, "400 Bad Request", "env-api-secret"},
			{"401 flag", []string{"--token", "cli-flag-secret", "api", "/error"}, http.StatusUnauthorized, "401 Unauthorized", "cli-flag-secret"},
			{"403 flag", []string{"--token", "cli-flag-secret", "api", "/error"}, http.StatusForbidden, "403 Forbidden", "cli-flag-secret"},
			{"404 env", []string{"api", "/error"}, http.StatusNotFound, "404 Not Found", "env-api-secret"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "env-api-secret"})
				app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: tc.statusCode, Status: tc.statusText, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"detail":"denied ` + tc.secret + `"}`))}, nil
				})}
				if code := app.Run(context.Background(), tc.args); code == 0 || out.Len() != 0 || strings.Count(errOut.String(), tc.statusText) != 1 || strings.Count(errOut.String(), "denied <redacted>") != 1 || strings.Contains(errOut.String(), tc.secret) {
					t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
				}
			})
		}
	})

	t.Run("failRequest emits status and optional body once", func(t *testing.T) {
		app, _, errOut := newTestApp(t, nil)
		if code := app.failRequest(httpStatusError{status: "404 Not Found"}); code != 1 || errOut.String() != "request failed with 404 Not Found\n" {
			t.Fatalf("empty status body code=%d stderr=%q", code, errOut.String())
		}
		errOut.Reset()
		if code := app.failRequest(httpFailure(http.StatusBadGateway, []byte(`{"detail":"upstream down"}`))); code != 1 || errOut.String() != "request failed with 502 Bad Gateway\n{\"detail\":\"upstream down\"}\n" {
			t.Fatalf("json body code=%d stderr=%q", code, errOut.String())
		}
		errOut.Reset()
		if code := app.failRequest(httpFailure(http.StatusNotFound, nil)); code != 1 || errOut.String() != "request failed with 404 Not Found\n<redacted non-JSON response body>\n" {
			t.Fatalf("nil non-json body code=%d stderr=%q", code, errOut.String())
		}
		errOut.Reset()
		if code := app.failRequest(httpFailure(http.StatusBadGateway, []byte("upstream down"))); code != 1 || errOut.String() != "request failed with 502 Bad Gateway\n<redacted non-JSON response body>\n" {
			t.Fatalf("non-json body code=%d stderr=%q", code, errOut.String())
		}
	})
}

func TestDecodedStringsPreserveJSONShape(t *testing.T) {
	for _, secret := range []string{"synthetic", `synthetic"quote`, `synthetic\slash`, "synthetic\nline"} {
		encoded, _ := json.Marshal(secret)
		body := ` {` + string(encoded) + `:"key value","duplicate":` + string(encoded) + `,"duplicate":[` + string(encoded) + `],"number":9007199254740993,"bool":true} `
		got := redactText(body, secret)
		if !json.Valid([]byte(got)) || strings.Contains(got, string(encoded)) || strings.Contains(got, secret) || !strings.Contains(got, "9007199254740993") || strings.Count(got, `"duplicate"`) != 2 {
			t.Errorf("secret=%q invalid or lossy diagnostic=%q", secret, got)
		}
	}
	escapedKey := `{"\u0073ynthetic":"key also contains credential","n":9007199254740993}`
	if got := redactText(escapedKey, "synthetic"); !json.Valid([]byte(got)) || strings.Contains(got, "synthetic") || strings.Contains(got, `\u0073ynthetic`) || !strings.Contains(got, "<redacted>") || !strings.Contains(got, "9007199254740993") {
		t.Errorf("escaped key redaction invalid or leaked: %q", got)
	}
}

func TestNumericCredentialDoesNotRewriteJSONNumbers(t *testing.T) {
	got := redactText(`{"detail":"123","number":123,"decimal":1.23}`, "123")
	if !json.Valid([]byte(got)) || !strings.Contains(got, `"number":123`) || !strings.Contains(got, `"decimal":1.23`) || strings.Contains(got, `"detail":"123"`) {
		t.Errorf("numeric values corrupted: %q", got)
	}
}

func TestCanonicalStatusPreservesTypedError(t *testing.T) {
	app, _ := coreTestApp(t, `true`)
	app.getenv = func(key string) string {
		if key == "OPEN_WEBUI_URL" {
			return "http://example.invalid"
		}
		if key == "OPEN_WEBUI_API_KEY" {
			return "Unauthorized"
		}
		return ""
	}
	app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 401, Status: "401 untrusted", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"detail":"Unauthorized"}`))}, nil
	})
	_, err := app.doRequest(context.Background(), globalOptions{}, requestSpec{path: "/error"})
	var status httpStatusError
	if !errors.As(err, &status) || status.status != "401 Unauthorized" || strings.Contains(status.body, "Unauthorized") {
		t.Errorf("trusted canonical status lost type or body leaked: %v", err)
	}
}

func TestUnknownStatusIsNumeric(t *testing.T) {
	app, _ := coreTestApp(t, `true`)
	app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 599, Status: "599 synthetic", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"detail":"synthetic"}`))}, nil
	})
	_, err := app.doRequest(context.Background(), globalOptions{}, requestSpec{path: "/error"})
	var status httpStatusError
	if !errors.As(err, &status) || status.status != "599" || strings.Contains(status.Error(), "synthetic") {
		t.Errorf("err=%v", err)
	}
}

func TestTransportDiagnosticAndRawSuccess(t *testing.T) {
	app, _ := coreTestApp(t, `true`)
	var diagnostics strings.Builder
	app.err = &diagnostics
	app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, errors.New("synthetic transport failure") })
	if code := app.Run(context.Background(), []string{"api", "/error"}); code == 0 || strings.Contains(diagnostics.String(), "synthetic") {
		t.Errorf("code=%d stderr=%q", code, diagnostics.String())
	}
	body := " {\"detail\":\"\\u0073ynthetic\",\"n\":9007199254740993}\n"
	app, _ = coreTestApp(t, body)
	var output strings.Builder
	app.out = &output
	if code := app.Run(context.Background(), []string{"api", "/ok"}); code != 0 || output.String() != body {
		t.Errorf("code=%d raw=%q want=%q", code, output.String(), body)
	}
}

func TestCustomCredentialRedirectFence(t *testing.T) {
	for _, tc := range []struct {
		name              string
		crossHost, bearer bool
	}{
		{"custom-cross-host", true, false}, {"bearer-cross-host", true, true}, {"custom-cross-port", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credential := ""
			dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				header := "X-Api-Key"
				if tc.bearer {
					header = "Authorization"
				}
				credential = r.Header.Get(header)
				_, _ = io.WriteString(w, `true`)
			}))
			defer dest.Close()
			redirect := dest.URL
			if tc.crossHost {
				_, port, err := net.SplitHostPort(dest.Listener.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				redirect = "http://other.example.test:" + port
			}
			src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, redirect, http.StatusFound) }))
			defer src.Close()
			app, _ := coreTestApp(t, `true`)
			client := src.Client()
			transport := client.Transport.(*http.Transport).Clone()
			var dialer net.Dialer
			destAddr := dest.Listener.Addr().String()
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if host, _, err := net.SplitHostPort(addr); err == nil && host == "other.example.test" {
					return dialer.DialContext(ctx, network, destAddr)
				}
				return dialer.DialContext(ctx, network, addr)
			}
			client.Transport = transport
			app.httpClient = client
			args := []string{"--base-url", src.URL, "api", "/redirect"}
			if !tc.bearer {
				args = append(args, "--api-key-header", "X-Api-Key")
			}
			if code := app.Run(context.Background(), args); code != 0 {
				t.Fatalf("code=%d", code)
			}
			if credential != "" {
				t.Fatalf("redirect disclosed credential %q", credential)
			}
		})
	}
}

func TestSameOriginAndExplicitURLKeepCredential(t *testing.T) {
	var got string
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		got = r.Header.Get("X-Api-Key")
		_, _ = io.WriteString(w, `true`)
	}))
	defer src.Close()
	for _, path := range []string{"/redirect", src.URL + "/final"} {
		app, _ := coreTestApp(t, `true`)
		app.httpClient = src.Client()
		if code := app.Run(context.Background(), []string{"--base-url", src.URL, "api", path, "--api-key-header", "X-Api-Key"}); code != 0 || got != "synthetic" {
			t.Errorf("path=%s code=%d credential=%q", path, code, got)
		}
	}
}

func TestDowngradeAndReturnChainStayRedacted(t *testing.T) {
	var seen []string
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-Api-Key"))
		_, _ = io.WriteString(w, `true`)
	}))
	defer final.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, final.URL, http.StatusFound)
	}))
	defer source.Close()
	app, _ := coreTestApp(t, `true`)
	app.httpClient = source.Client()
	if code := app.Run(context.Background(), []string{"--base-url", source.URL, "api", "/redirect", "--api-key-header", "X-Api-Key"}); code != 0 || len(seen) != 1 || seen[0] != "" {
		t.Fatalf("downgrade code=%d headers=%q", code, seen)
	}
	seen = nil
	var origin string
	middle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-Api-Key"))
		http.Redirect(w, r, origin+"/final", http.StatusFound)
	}))
	defer middle.Close()
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/final" {
			seen = append(seen, r.Header.Get("X-Api-Key"))
			_, _ = io.WriteString(w, `true`)
			return
		}
		http.Redirect(w, r, middle.URL, http.StatusFound)
	}))
	defer start.Close()
	origin = start.URL
	app, _ = coreTestApp(t, `true`)
	app.httpClient = start.Client()
	if code := app.Run(context.Background(), []string{"--base-url", start.URL, "api", "/redirect", "--api-key-header", "X-Api-Key"}); code != 0 || len(seen) != 2 || seen[0] != "" || seen[1] != "" {
		t.Fatalf("chain code=%d headers=%q", code, seen)
	}
}

func TestPreservesClientRedirectPolicy(t *testing.T) {
	calls := 0
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/again", http.StatusFound) }))
	defer src.Close()
	app, _ := coreTestApp(t, `true`)
	client := src.Client()
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error { calls++; return http.ErrUseLastResponse }
	app.httpClient = client
	if code := app.Run(context.Background(), []string{"--base-url", src.URL, "api", "/redirect", "--api-key-header", "X-Api-Key"}); code == 0 || calls != 1 {
		t.Fatalf("code=%d callbacks=%d", code, calls)
	}
	if client.CheckRedirect == nil {
		t.Fatal("client policy changed")
	}
}

func TestStreamTransportAndCloseErrors(t *testing.T) {
	for _, stage := range []string{"transport", "close"} {
		t.Run(stage, func(t *testing.T) {
			app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://example.invalid", "OPEN_WEBUI_API_KEY": "core-synthetic-secret"})
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if stage == "transport" {
					return nil, errors.New("transport core-synthetic-secret")
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: secretErrorReadCloser{strings.NewReader("successful raw bytes")}}, nil
			})}
			if code := app.executeStream(context.Background(), globalOptions{}, requestSpec{path: "/stream", authRequired: true}); code == 0 || strings.Contains(errOut.String(), "core-synthetic-secret") || !strings.Contains(errOut.String(), "<redacted>") {
				t.Fatalf("code=%d stderr=%s", code, errOut)
			}
		})
	}
}

type secretErrorReadCloser struct{ io.Reader }

func (secretErrorReadCloser) Close() error { return errors.New("close core-synthetic-secret") }

type faultyReadCloser struct {
	reader   io.Reader
	readErr  error
	closeErr error
}

func (f *faultyReadCloser) Read(p []byte) (int, error) {
	if f.reader != nil {
		n, err := f.reader.Read(p)
		if err != io.EOF {
			return n, err
		}
		f.reader = nil
		if f.readErr != nil {
			return n, f.readErr
		}
		return n, io.EOF
	}
	if f.readErr != nil {
		return 0, f.readErr
	}
	return 0, io.EOF
}

func (f *faultyReadCloser) Close() error { return f.closeErr }

func TestBufferedBodyReadAndCloseErrors(t *testing.T) {
	const secret = "core-synthetic-secret"
	const escapedSecret = `\u0063ore-synthetic-secret`

	t.Run("200 close failure propagates sanitized error with no output and no replay", func(t *testing.T) {
		newApp := func() (*App, *int) {
			app, _, _ := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://example.invalid", "OPEN_WEBUI_API_KEY": secret})
			calls := new(int)
			app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				*calls++
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     make(http.Header),
					Body:       &faultyReadCloser{reader: strings.NewReader(`{"ok":true}`), closeErr: errors.New("close " + secret)},
				}, nil
			})}
			return app, calls
		}

		app, calls := newApp()
		var diag strings.Builder
		app.err = &diag
		_, err := app.doRequest(context.Background(), globalOptions{}, requestSpec{path: "/ok", authRequired: true})
		if err == nil || *calls != 1 || diag.Len() != 0 || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "close <redacted>") {
			t.Fatalf("doRequest err=%v calls=%d diag=%q", err, *calls, diag.String())
		}

		app, calls = newApp()
		var out, errOut strings.Builder
		app.out, app.err = &out, &errOut
		if code := app.Run(context.Background(), []string{"api", "/ok"}); code == 0 || *calls != 1 || out.Len() != 0 || strings.Contains(errOut.String(), secret) || !strings.Contains(errOut.String(), "close <redacted>") {
			t.Fatalf("stdout Run code=%d calls=%d stdout=%q stderr=%q", code, *calls, out.String(), errOut.String())
		}

		app, calls = newApp()
		out.Reset()
		errOut.Reset()
		app.out, app.err = &out, &errOut
		outPath := filepath.Join(t.TempDir(), "should-not-exist.json")
		code := app.Run(context.Background(), []string{"api", "/ok", "--out", outPath})
		if code == 0 || *calls != 1 || out.Len() != 0 || strings.Contains(errOut.String(), secret) || !strings.Contains(errOut.String(), "close <redacted>") {
			t.Fatalf("file Run code=%d calls=%d stdout=%q stderr=%q", code, *calls, out.String(), errOut.String())
		}
		if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
			t.Fatalf("output file created despite close failure: err=%v", statErr)
		}
	})

	for _, tc := range []struct {
		name       string
		statusCode int
		rawStatus  string
		wantStatus string
		body       string
		readErr    error
		closeErr   error
		wantErrs   []string
		wantBody   string
	}{
		{
			name:       "non2xx read failure preserves typed status and partial body",
			statusCode: http.StatusUnauthorized,
			rawStatus:  "401 " + secret,
			wantStatus: "401 Unauthorized",
			body:       `{"detail":"partial ` + escapedSecret + `"}`,
			readErr:    errors.New("read " + secret),
			wantErrs:   []string{"read <redacted>"},
			wantBody:   "partial <redacted>",
		},
		{
			name:       "non2xx close failure preserves typed status and body",
			statusCode: http.StatusUnauthorized,
			rawStatus:  "401 " + secret,
			wantStatus: "401 Unauthorized",
			body:       `{"detail":"` + escapedSecret + `"}`,
			closeErr:   errors.New("close " + secret),
			wantErrs:   []string{"close <redacted>"},
			wantBody:   "<redacted>",
		},
		{
			name:       "non2xx read and close failures both join onto typed status",
			statusCode: http.StatusBadGateway,
			rawStatus:  "502 " + secret,
			wantStatus: "502 Bad Gateway",
			body:       "partial " + secret,
			readErr:    errors.New("read " + secret),
			closeErr:   errors.New("close " + secret),
			wantErrs:   []string{"read <redacted>", "close <redacted>"},
			wantBody:   "<redacted non-JSON response body>",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newApp := func() (*App, *int) {
				app, _, _ := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://example.invalid", "OPEN_WEBUI_API_KEY": secret})
				calls := new(int)
				app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					*calls++
					return &http.Response{
						StatusCode: tc.statusCode,
						Status:     tc.rawStatus,
						Header:     make(http.Header),
						Body:       &faultyReadCloser{reader: strings.NewReader(tc.body), readErr: tc.readErr, closeErr: tc.closeErr},
					}, nil
				})}
				return app, calls
			}

			app, calls := newApp()
			var diag strings.Builder
			app.err = &diag
			_, err := app.doRequest(context.Background(), globalOptions{}, requestSpec{path: "/error", authRequired: true})
			var status httpStatusError
			if !errors.As(err, &status) || status.status != tc.wantStatus || *calls != 1 || diag.Len() != 0 {
				t.Fatalf("doRequest err=%v status=%+v calls=%d diag=%q", err, status, *calls, diag.String())
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(status.body, secret) || strings.Contains(status.body, escapedSecret) || !strings.Contains(status.body, tc.wantBody) {
				t.Fatalf("unsafe or missing status body: err=%q body=%q", err.Error(), status.body)
			}
			for _, want := range tc.wantErrs {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("doRequest err=%q missing %q", err.Error(), want)
				}
			}

			app, calls = newApp()
			var out, errOut strings.Builder
			app.out, app.err = &out, &errOut
			code := app.Run(context.Background(), []string{"api", "/error"})
			if code == 0 || *calls != 1 || out.Len() != 0 {
				t.Fatalf("Run code=%d calls=%d stdout=%q stderr=%q", code, *calls, out.String(), errOut.String())
			}
			if strings.Count(errOut.String(), tc.wantStatus) != 1 {
				t.Fatalf("expected exactly one canonical status %q in stderr=%q", tc.wantStatus, errOut.String())
			}
			if strings.Contains(errOut.String(), secret) || strings.Contains(errOut.String(), escapedSecret) || !strings.Contains(errOut.String(), tc.wantBody) {
				t.Fatalf("stderr leaked secret or missed body: %q", errOut.String())
			}
			for _, want := range tc.wantErrs {
				if !strings.Contains(errOut.String(), want) {
					t.Fatalf("stderr=%q missing %q", errOut.String(), want)
				}
			}
		})
	}
}

func TestMalformedAndTruncatedNon2xxBodyDoesNotLeakEncodedCredentials(t *testing.T) {
	const secret = "synthetic-audit-secret"
	const escapedSecret = `\u0073ynthetic-audit-secret`

	for _, transfer := range []struct {
		name      string
		truncated bool
	}{
		{"truncated-eof", true},
		{"complete-malformed", false},
	} {
		for _, payload := range []struct {
			name string
			body string
		}{
			{"truncated-object", `{"detail":"` + escapedSecret + `"`},
			{"unterminated-string", `{"detail":"` + escapedSecret},
		} {
			for _, mode := range []string{"buffered", "stream"} {
				for _, source := range []string{"cli", "env", "profile"} {
					t.Run(transfer.name+"/"+payload.name+"/"+mode+"/"+source, func(t *testing.T) {
						calls := 0
						server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							calls++
							w.Header().Set("Content-Type", "application/json")
							if transfer.truncated {
								w.Header().Set("Content-Length", "128")
							}
							w.WriteHeader(http.StatusUnauthorized)
							_, _ = io.WriteString(w, payload.body)
						}))
						defer server.Close()

						var env map[string]string
						var args []string
						switch source {
						case "cli":
							args = append(args, "--base-url", server.URL, "--token", secret)
						case "env":
							env = map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": secret}
						case "profile":
							args = append(args, "--profile", "audit")
						}
						if mode == "buffered" {
							args = append(args, "api", "/error")
						} else {
							args = append(args, "providers", "openai", "request", "/error", "--stream")
						}

						app, out, errOut := newTestApp(t, env)
						if source == "profile" {
							if err := app.saveProfile("audit", profileConfig{BaseURL: server.URL, Token: secret}); err != nil {
								t.Fatal(err)
							}
						}
						app.httpClient = server.Client()

						code := app.Run(context.Background(), args)
						if code == 0 || calls != 1 || out.Len() != 0 {
							t.Fatalf("code=%d calls=%d stdout=%q stderr=%q", code, calls, out.String(), errOut.String())
						}
						if strings.Count(errOut.String(), "401 Unauthorized") != 1 {
							t.Fatalf("expected exactly one canonical 401 status, stderr=%q", errOut.String())
						}
						if transfer.truncated != strings.Contains(errOut.String(), "unexpected EOF") {
							t.Fatalf("truncated=%v unexpected EOF mismatch, stderr=%q", transfer.truncated, errOut.String())
						}
						if strings.Count(errOut.String(), "<redacted non-JSON response body>") != 1 {
							t.Fatalf("expected fail-closed non-JSON placeholder once, stderr=%q", errOut.String())
						}
						if strings.Contains(errOut.String(), secret) || strings.Contains(errOut.String(), escapedSecret) {
							t.Fatalf("non-2xx stderr leaked credential: %q", errOut.String())
						}
					})
				}
			}
		}
	}
}

func TestStreamStatusAndBody(t *testing.T) {
	newStreamErrApp := func() (*App, *strings.Builder, *strings.Builder) {
		app, _, _ := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://example.invalid", "OPEN_WEBUI_API_KEY": "core-synthetic-secret"})
		var out, errOut strings.Builder
		app.out = &out
		app.err = &errOut
		app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 401, Status: "401 core-synthetic-secret", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"detail":"\u0063ore-synthetic-secret"}`))}, nil
		})}
		return app, &out, &errOut
	}

	t.Run("doStream returns sanitized typed error silently", func(t *testing.T) {
		app, out, errOut := newStreamErrApp()
		err := app.doStream(context.Background(), globalOptions{}, requestSpec{path: "/stream", authRequired: true})
		var status httpStatusError
		if !errors.As(err, &status) || status.status != "401 Unauthorized" || !strings.Contains(status.body, "<redacted>") {
			t.Fatalf("status=%+v err=%v", status, err)
		}
		if out.Len() != 0 || errOut.Len() != 0 || strings.Contains(status.body, "core-synthetic-secret") || strings.Contains(status.body, `\u0063ore-synthetic-secret`) {
			t.Fatalf("silent stream failure leaked or wrote: stdout=%q stderr=%q body=%q", out.String(), errOut.String(), status.body)
		}
	})

	t.Run("executeStream emits status and redacted body once", func(t *testing.T) {
		app, out, errOut := newStreamErrApp()
		if code := app.executeStream(context.Background(), globalOptions{}, requestSpec{path: "/stream", authRequired: true}); code == 0 || out.Len() != 0 {
			t.Fatalf("code=%d stdout=%s", code, out)
		}
		if strings.Contains(errOut.String(), "core-synthetic-secret") || strings.Contains(errOut.String(), `\u0063ore-synthetic-secret`) || strings.Count(errOut.String(), "401 Unauthorized") != 1 || strings.Count(errOut.String(), "<redacted>") != 1 {
			t.Fatalf("unsafe or duplicated diagnostic=%q", errOut.String())
		}
	})

	t.Run("stream rejects invalid timeouts before HTTP", func(t *testing.T) {
		for _, timeout := range []string{"0s", "-1s", "bad"} {
			app, calls := coreTestApp(t, `ok`)
			if code := app.executeStream(context.Background(), globalOptions{timeout: timeout}, requestSpec{path: "/stream", authRequired: true}); code == 0 || *calls != 0 {
				t.Fatalf("timeout=%q code=%d calls=%d", timeout, code, *calls)
			}
		}
	})
}

func TestOrdinaryRequestDeadline(t *testing.T) {
	for _, timeout := range []string{"", "2s", "0s", "-1s", "bad"} {
		t.Run(timeout, func(t *testing.T) {
			app, calls := coreTestApp(t, `true`)
			transport := app.httpClient.Transport
			valid := timeout == "" || timeout == "2s"
			var before time.Time
			app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				after := time.Now()
				deadline, ok := r.Context().Deadline()
				want := 30 * time.Second
				if timeout == "2s" {
					want = 2 * time.Second
				}
				if !ok || deadline.Before(before.Add(want)) || deadline.After(after.Add(want)) {
					t.Errorf("deadline present=%v deadline=%v want in [%v, %v]", ok, deadline, before.Add(want), after.Add(want))
				}
				return transport.RoundTrip(r)
			})
			args := []string{"api", "/api/models"}
			if timeout != "" {
				args = append(args, "--timeout", timeout)
			}
			before = time.Now()
			code := app.Run(context.Background(), args)
			if (code == 0) != valid || (*calls == 1) != valid {
				t.Errorf("code=%d calls=%d", code, *calls)
			}
		})
	}
}

func TestStalledHeadersAndBody(t *testing.T) {
	for _, flush := range []bool{false, true} {
		t.Run(strconv.FormatBool(flush), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if flush {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			app, _ := coreTestApp(t, `true`)
			app.httpClient = server.Client()
			if code := app.Run(context.Background(), []string{"--base-url", server.URL, "--timeout", "20ms", "api", "/api/models"}); code == 0 {
				t.Fatal("stalled response succeeded")
			}
		})
	}
}

func TestTransportErrorsRedactCLITokenAcrossDirectCallers(t *testing.T) {
	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test"})
	app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("dial error synthetic-secret-token")
	})}
	for _, args := range [][]string{
		{"--token", "synthetic-secret-token", "functions", "list"},
		{"--token", "synthetic-secret-token", "webhooks", "channels", "get", "ch-1", "wh-1"},
		{"--token", "synthetic-secret-token", "webhooks", "events", "enable", "ev-1"},
		{"--token", "synthetic-secret-token", "tools", "export", "t1", "--manifest"},
		{"--token", "synthetic-secret-token", "skills", "export", "s1", "--format", "manifest", "--out", filepath.Join(t.TempDir(), "s.md")},
	} {
		errOut.Reset()
		if code := app.Run(context.Background(), args); code == 0 || strings.Contains(errOut.String(), "synthetic-secret-token") || !strings.Contains(errOut.String(), "<redacted>") {
			t.Fatalf("args=%v code=%d stderr=%q", args, code, errOut.String())
		}
	}
}

func TestResolveTargetCanonicalPrecedence(t *testing.T) {
	app, _, _ := newTestApp(t, map[string]string{
		"OPEN_WEBUI_BASE_URL": "https://legacy-ignored.example.test",
		"OPEN_WEBUI_API_KEY":  "env-token",
	})
	if _, err := app.resolveTarget(globalOptions{}, true); err == nil {
		t.Fatal("expected missing URL when only OPEN_WEBUI_BASE_URL is set")
	}
	if err := app.saveProfile("default", profileConfig{BaseURL: "https://profile.example.test", Token: "profile-token"}); err != nil {
		t.Fatal(err)
	}
	target, err := app.resolveTarget(globalOptions{}, true)
	if err != nil || target.baseURL.String() != "https://profile.example.test" || target.token != "env-token" {
		t.Fatalf("profile+env target=%+v err=%v", target, err)
	}
	app.getenv = func(key string) string {
		if key == "OPEN_WEBUI_URL" {
			return "https://env.example.test"
		}
		return ""
	}
	target, err = app.resolveTarget(globalOptions{}, true)
	if err != nil || target.baseURL.String() != "https://env.example.test" || target.token != "profile-token" {
		t.Fatalf("env URL + profile token target=%+v err=%v", target, err)
	}
	target, err = app.resolveTarget(globalOptions{baseURL: "https://flag.example.test", token: "flag-token"}, true)
	if err != nil || target.baseURL.String() != "https://flag.example.test" || target.token != "flag-token" {
		t.Fatalf("flag precedence target=%+v err=%v", target, err)
	}
}
