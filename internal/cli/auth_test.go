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

func TestAuthLoginWritesSessionToGlobalOutFile(t *testing.T) {
	credentials := t.TempDir() + "/credentials.json"
	if err := os.WriteFile(credentials, []byte(`{"email":"user@example.test","password":"fixture-password"}`), 0o600); err != nil {
		t.Fatalf("write credentials: %v", err)
	}
	const session = `{"token":"fixture-login-token","token_type":"Bearer"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auths/signin" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, session)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, nil)
	outPath := t.TempDir() + "/session.json"
	if err := os.WriteFile(outPath, []byte("stale session"), 0o644); err != nil {
		t.Fatalf("pre-create output: %v", err)
	}
	if err := os.Chmod(outPath, 0o644); err != nil {
		t.Fatalf("set initial output mode: %v", err)
	}

	code := app.Run(context.Background(), []string{"--base-url", server.URL, "--out", outPath, "auth", "login", "--file", credentials})

	if code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
	written, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(written) != session {
		t.Fatalf("output file = %q, want %q", string(written), session)
	}
	assertPOSIXPrivateFileMode(t, outPath)
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errOut.String())
	}
}

func TestAuthLoginCanPersistTokenToProfile(t *testing.T) {
	credentials := t.TempDir() + "/credentials.json"
	if err := os.WriteFile(credentials, []byte(`{"email":"user@example.test","password":"pw"}`), 0o600); err != nil {
		t.Fatalf("write credentials: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auths/signin" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"token":"jwt-test","token_type":"Bearer"}`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, nil)

	code := app.Run(context.Background(), []string{"--profile", "prod", "--base-url", server.URL, "auth", "login", "--file", credentials, "--save"})
	if code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "jwt-test") {
		t.Fatalf("stdout missing session: %q", out.String())
	}
	profile, err := app.loadProfile("prod")
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}
	if profile.Token != "jwt-test" || profile.BaseURL != server.URL {
		t.Fatalf("profile = %+v", profile)
	}
}

func TestLogoutCleansTokenDespiteOutputFailure(t *testing.T) {
	app, _ := coreTestApp(t, `true`)
	if err := app.saveProfile("work", profileConfig{BaseURL: "http://example.invalid", Token: "old"}); err != nil {
		t.Fatal(err)
	}
	app.out = failWriter{}
	if code := app.Run(context.Background(), []string{"--profile", "work", "auth", "logout"}); code == 0 {
		t.Fatal("output failure reported success")
	}
	profile, err := app.loadProfile("work")
	if err != nil || profile.Token != "" {
		t.Fatalf("token was not removed: token=%q err=%v", profile.Token, err)
	}
}

func TestAuthPersistenceFailures(t *testing.T) {
	for _, action := range []string{"login", "logout"} {
		t.Run(action, func(t *testing.T) {
			app, calls := coreTestApp(t, `{"token":"new"}`)
			if err := app.saveProfile("work", profileConfig{BaseURL: "http://example.invalid", Token: "old"}); err != nil {
				t.Fatal(err)
			}
			path, _ := app.profilePath("work")
			transport := app.httpClient.Transport
			app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				return transport.RoundTrip(r)
			})
			var diagnostics strings.Builder
			app.err = &diagnostics
			args := []string{"--profile", "work", "auth", action}
			if action == "login" {
				args = append(args, "--save")
			}
			if code := app.Run(context.Background(), args); code == 0 || *calls != 1 || diagnostics.Len() == 0 {
				t.Fatalf("code=%d calls=%d stderr=%q", code, *calls, diagnostics.String())
			}
		})
	}
	for _, body := range []string{`{`, `null`, `{}`, `{"token":3}`} {
		t.Run("session/"+body, func(t *testing.T) {
			app, _ := coreTestApp(t, body)
			if code := app.Run(context.Background(), []string{"auth", "login", "--save"}); code == 0 {
				t.Fatal("invalid session saved successfully")
			}
		})
	}
}

func TestAuthCanonicalLoginURLAndLogoutErrorSafety(t *testing.T) {
	t.Run("login ignores legacy OPEN_WEBUI_BASE_URL", func(t *testing.T) {
		app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_BASE_URL": "https://legacy.example.test"})
		calls := 0
		app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"token":"jwt"}`))}, nil
		})}
		if code := app.Run(context.Background(), []string{"auth", "login", "--data", `{}`}); code == 0 || calls != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "Open WebUI URL is required") {
			t.Fatalf("code=%d calls=%d stdout=%q stderr=%q", code, calls, out.String(), errOut.String())
		}
	})

	t.Run("login saves OPEN_WEBUI_URL with local option before action", func(t *testing.T) {
		app, _, errOut := newTestApp(t, map[string]string{
			"OPEN_WEBUI_URL":      "https://canonical.example.test",
			"OPEN_WEBUI_BASE_URL": "https://legacy.example.test",
		})
		app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://canonical.example.test/api/v1/auths/signin" {
				t.Errorf("request URL = %q", r.URL.String())
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"token":"jwt-canonical"}`))}, nil
		})}
		if code := app.Run(context.Background(), []string{"auth", "--save", "--data", `{}`, "login"}); code != 0 {
			t.Fatalf("code=%d stderr=%q", code, errOut.String())
		}
		profile, err := app.loadProfile("")
		if err != nil || profile.BaseURL != "https://canonical.example.test" || profile.Token != "jwt-canonical" {
			t.Fatalf("profile=%+v err=%v", profile, err)
		}
	})

	t.Run("remote logout HTTP failure preserves local token and emits redacted error once", func(t *testing.T) {
		app, out, errOut := newTestApp(t, nil)
		if err := app.saveProfile("work", profileConfig{BaseURL: "https://webui.example.test", Token: "secret-work-token"}); err != nil {
			t.Fatal(err)
		}
		app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Status:     "401 Unauthorized",
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"detail":"invalid secret-work-token"}`)),
			}, nil
		})}
		code := app.Run(context.Background(), []string{"--profile", "work", "auth", "logout"})
		if code == 0 || out.Len() != 0 || strings.Count(errOut.String(), "401 Unauthorized") != 1 || strings.Contains(errOut.String(), "secret-work-token") || !strings.Contains(errOut.String(), "<redacted>") {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
		}
		profile, err := app.loadProfile("work")
		if err != nil || profile.Token != "secret-work-token" {
			t.Fatalf("local token unexpectedly modified: profile=%+v err=%v", profile, err)
		}
	})
}
