package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// assertPOSIXPrivateFileMode verifies 0600 mode bits on POSIX systems.
// Windows enforces file security via ACLs rather than POSIX mode bits, so
// Mode().Perm() cannot validate Windows ACLs (actual Windows runtime remains unverified).
func assertPOSIXPrivateFileMode(t testing.TB, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions for %s = %04o, want 0600", path, got)
	}
}

func TestOutputDestinationWhitespace(t *testing.T) {
	for _, command := range []string{"api /sample", "tasks config get", "users list", "functions list", "config terminal-servers access-grants get shell-a", "providers openai request models --stream"} {
		for _, padded := range []bool{false, true} {
			t.Run(command+map[bool]string{false: "/blank", true: "/padded"}[padded], func(t *testing.T) {
				root := t.TempDir()
				t.Chdir(root)
				path := filepath.Join(root, "response.json")
				value := "   "
				if padded {
					value = "  " + path + "  "
				}
				app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "synthetic-token"})
				app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					body := `[{"id":"sample","name":"Example"}]`
					if r.URL.Path == terminalServersConfigPath {
						body = `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","config":{}}]}`
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
				})}
				code := app.Run(context.Background(), append(strings.Fields(command), "--out", value))
				if code != 0 || errOut.Len() != 0 {
					t.Fatalf("code=%d stderr=%s", code, errOut)
				}
				if padded {
					assertPOSIXPrivateFileMode(t, path)
					if body, err := os.ReadFile(path); err != nil || len(body) == 0 || out.Len() != 0 {
						t.Fatalf("padded destination: body=%q err=%v stdout=%s", body, err, out)
					}
				} else if out.Len() == 0 {
					t.Fatal("blank output destination suppressed stdout")
				}
				if _, err := os.Stat(value); !os.IsNotExist(err) {
					t.Fatalf("untrimmed destination exists: %q err=%v", value, err)
				}
			})
		}
	}
}

func TestInformationalAndProfileOutputFailures(t *testing.T) {
	for _, args := range [][]string{nil, {"--version"}, {"--help"}, {"models"}, {"models", "--help"}, {"models", "create", "--help"}, {"config", "terminal-servers", "--help"}, {"profiles", "set", "example", "--base-url", "http://example.invalid"}, {"profiles", "delete", "example"}} {
		for _, short := range []bool{false, true} {
			t.Run(strings.Join(args, "/")+"/short="+stringValue(short), func(t *testing.T) {
				app, calls := coreTestApp(t, `true`)
				original := failWriter{short: short}
				app.out = original
				var diagnostics strings.Builder
				app.err = &diagnostics
				if len(args) > 1 && args[0] == "profiles" && args[1] == "delete" {
					if err := app.saveProfile("example", profileConfig{BaseURL: "http://example.invalid"}); err != nil {
						t.Fatal(err)
					}
				}
				if code := app.Run(context.Background(), args); code == 0 || *calls != 0 || !strings.Contains(diagnostics.String(), "write output:") {
					t.Errorf("code=%d calls=%d stderr=%q", code, *calls, diagnostics.String())
				}
				if app.out != original {
					t.Fatal("Run did not restore output writer")
				}
				if len(args) > 1 && args[0] == "profiles" && args[1] == "set" {
					p, err := app.loadProfile("example")
					if err != nil || p.BaseURL != "http://example.invalid" {
						t.Errorf("persisted profile=%+v err=%v", p, err)
					}
				}
				if len(args) > 1 && args[0] == "profiles" && args[1] == "delete" {
					path, err := app.profilePath("example")
					if err != nil {
						t.Fatal(err)
					}
					if _, err := os.Stat(path); !os.IsNotExist(err) {
						t.Errorf("profile deletion not persisted: %v", err)
					}
				}
				app.out = io.Discard
				if code := app.Run(context.Background(), []string{"--version"}); code != 0 {
					t.Errorf("previous failure poisoned later Run: %d", code)
				}
			})
		}
	}
}

func TestFullDeviceAndStderrFailure(t *testing.T) {
	t.Run("dev_full", func(t *testing.T) {
		full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
		if err != nil {
			t.Skip(err)
		}
		defer full.Close()
		app, _ := coreTestApp(t, `true`)
		app.out = full
		var diagnostics strings.Builder
		app.err = &diagnostics
		if code := app.Run(context.Background(), []string{"--version"}); code == 0 || !strings.Contains(diagnostics.String(), "write output:") {
			t.Fatalf("/dev/full code=%d stderr=%q", code, diagnostics.String())
		}
	})
	t.Run("stderr_short_write", func(t *testing.T) {
		app, _ := coreTestApp(t, `true`)
		app.err = failWriter{short: true}
		app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, io.ErrClosedPipe })
		if code := app.Run(context.Background(), []string{"api", "/error"}); code == 0 {
			t.Fatal("failed error output reported success")
		}
	})
}

func TestCoreOutputFailures(t *testing.T) {
	for _, tc := range []struct {
		args      []string
		wantCalls int
	}{
		{[]string{"api", "/api/models"}, 1},
		{[]string{"profiles", "get", "work"}, 0},
		{[]string{"models", "delete", "a"}, 1},
	} {
		for _, short := range []bool{false, true} {
			t.Run(strings.Join(tc.args, "_")+"/"+strconv.FormatBool(short), func(t *testing.T) {
				app, calls := coreTestApp(t, `true`)
				app.out = failWriter{short: short}
				if code := app.Run(context.Background(), tc.args); code == 0 || *calls != tc.wantCalls {
					t.Fatalf("code=%d calls=%d wantCalls=%d", code, *calls, tc.wantCalls)
				}
			})
		}
	}
	app, calls := coreTestApp(t, `true`)
	if code := app.Run(context.Background(), []string{"api", "/api/models", "--out", t.TempDir()}); code == 0 || *calls != 1 {
		t.Fatalf("directory output code=%d calls=%d", code, *calls)
	}
}

type surfaceOutputCase struct {
	name     string
	args     func(outPath string) []string
	fileOnly bool
}

func surfaceOutputCases() []surfaceOutputCase {
	withOut := func(base []string, p string) []string {
		args := append([]string{}, base...)
		if p != "" {
			args = append(args, "--out", p)
		}
		return args
	}
	cases := []surfaceOutputCase{
		{"local", func(p string) []string { return withOut([]string{"api", "/raw"}, p) }, false},
		{"raw", func(p string) []string { return withOut([]string{"tasks", "config", "get"}, p) }, false},
		{"stream", func(p string) []string {
			return withOut([]string{"providers", "openai", "request", "models", "--stream"}, p)
		}, false},
		{"skill-markdown", func(p string) []string { return withOut([]string{"skills", "export", "s", "--format", "manifest"}, p) }, true},
		{"tool-directory", func(p string) []string {
			return []string{"tools", "export", "--manifest", "--directory", filepath.Dir(p)}
		}, true},
		{"tool-single", func(p string) []string { return withOut([]string{"tools", "export", "output", "--manifest"}, p) }, false},
		{"webhook-url", func(p string) []string {
			if p == "" {
				return []string{"webhooks", "channels", "url", "c", "w", "--show-url"}
			}
			return []string{"webhooks", "channels", "url", "c", "w", "--out", p}
		}, false},
		{"webhook-ensure-url", func(p string) []string {
			if p == "" {
				return []string{"webhooks", "channels", "ensure", "c", "--name", "Hook", "--show-url", "--output", "json"}
			}
			return []string{"webhooks", "channels", "ensure", "c", "--name", "Hook", "--out", p, "--output", "json"}
		}, false},
	}
	for _, format := range []string{"json", "table"} {
		f := format
		cases = append(cases,
			surfaceOutputCase{"structured-" + f, func(p string) []string { return withOut([]string{"channels", "list", "--output", f}, p) }, false},
			surfaceOutputCase{"webhook-" + f, func(p string) []string {
				return withOut([]string{"webhooks", "channels", "list", "c", "--output", f}, p)
			}, false},
			surfaceOutputCase{"functions-" + f, func(p string) []string { return withOut([]string{"functions", "list", "--output", f}, p) }, false},
		)
	}
	return cases
}

func surfaceOutputTestApp(t *testing.T) (*App, *bytes.Buffer, *int) {
	t.Helper()
	calls := new(int)
	app, _, errOut := surfaceTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://fixture.invalid", "OPEN_WEBUI_API_KEY": "test"}, func(w http.ResponseWriter, r *http.Request) {
		*calls++
		body := `{"id":"s","name":"Skill","content":"source","secret":true}`
		switch r.URL.Path {
		case "/api/v1/channels/c/webhooks":
			body = `[{"id":"w","name":"Hook","token":"secret"}]`
		case "/api/v1/channels/":
			body = `[{"id":"c","name":"General"}]`
		case "/api/v1/functions/list":
			body = `[{"id":"f","name":"Function","type":"filter"}]`
		case "/api/v1/tools/export":
			body = `[{"id":"output","name":"Tool","content":"source","meta":{}}]`
		case "/api/v1/tools/id/output":
			body = `{"id":"output","name":"Tool","content":"source","meta":{}}`
		}
		_, _ = io.WriteString(w, body)
	})
	return app, errOut, calls
}

func TestSurfaceOutputFailures(t *testing.T) {
	cases := surfaceOutputCases()
	for _, compare := range []bool{false, true} {
		cmp := compare
		cases = append(cases, surfaceOutputCase{"webhook-verify" + map[bool]string{true: "-compare", false: ""}[cmp], func(string) []string {
			args := []string{"webhooks", "channels", "ensure", "c", "--name", "Hook", "--verify-url", "--output", "json"}
			if cmp {
				args = append(args, "--expected-url", "https://fixture.invalid/api/v1/channels/webhooks/w/secret")
			}
			return args
		}, false})
	}
	for _, tc := range cases {
		if tc.fileOnly {
			continue
		}
		for _, short := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{true: "-short", false: "-error"}[short], func(t *testing.T) {
				app, errOut, calls := surfaceOutputTestApp(t)
				app.out = failWriter{short: short}
				if code := app.Run(context.Background(), tc.args("")); code == 0 || *calls != 1 || errOut.Len() == 0 {
					t.Fatalf("code=%d calls=%d stderr=%s", code, *calls, errOut)
				}
			})
		}
	}
	for _, tc := range surfaceOutputCases() {
		t.Run(tc.name+"-file-error", func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "output.json")
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			app, errOut, calls := surfaceOutputTestApp(t)
			if code := app.Run(context.Background(), tc.args(path)); code == 0 || *calls != 1 || errOut.Len() == 0 {
				t.Fatalf("code=%d calls=%d stderr=%s", code, *calls, errOut)
			}
		})
	}
}

func TestSurfaceSecureOutputVariants(t *testing.T) {
	for _, tc := range surfaceOutputCases() {
		for _, existing := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{true: "-existing", false: "-new"}[existing], func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "output.json")
				if existing {
					if err := os.WriteFile(path, []byte("old secret"), 0644); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(path, 0644); err != nil {
						t.Fatal(err)
					}
				}
				app, errOut, calls := surfaceOutputTestApp(t)
				if code := app.Run(context.Background(), tc.args(path)); code != 0 || *calls != 1 {
					t.Fatalf("code=%d calls=%d stderr=%s", code, *calls, errOut)
				}
				assertPOSIXPrivateFileMode(t, path)
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if len(data) == 0 || string(data) == "old secret" {
					t.Fatalf("data=%q", data)
				}
			})
		}
	}
}
