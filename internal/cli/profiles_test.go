package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestEffectiveProfilePersistence(t *testing.T) {
	for _, tc := range []struct{ name, env, flag, want string }{{"default", "", "", "default"}, {"environment", "work", "", "work"}, {"explicit", "work", "chosen", "chosen"}} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := coreTestApp(t, `{"token":"new-token"}`)
			app.getenv = func(key string) string {
				if key == "OICTL_PROFILE" {
					return tc.env
				}
				return ""
			}
			args := []string{"auth", "login", "--save", "--base-url", "http://example.invalid", "--data", `{}`}
			if tc.flag != "" {
				args = append(args, "--profile", tc.flag)
			}
			if code := app.Run(context.Background(), args); code != 0 {
				t.Fatalf("login code=%d", code)
			}
			path, err := app.profilePath(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(body), "new-token") {
				t.Errorf("saved profile=%q err=%v", body, err)
			}
			target, err := app.resolveTarget(globalOptions{profile: tc.flag}, true)
			if err != nil || target.token != "new-token" {
				t.Errorf("active target=%+v err=%v", target, err)
			}
			args = []string{"auth", "logout"}
			if tc.flag != "" {
				args = append(args, "--profile", tc.flag)
			}
			if code := app.Run(context.Background(), args); code != 0 {
				t.Errorf("logout code=%d", code)
			}
			body, err = os.ReadFile(path)
			if err != nil || strings.Contains(string(body), "new-token") {
				t.Errorf("logout readback=%q err=%v", body, err)
			}
		})
	}
}

func TestProfileFilePermissions(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(strconv.FormatBool(existing), func(t *testing.T) {
			app, _ := coreTestApp(t, `true`)
			dir := t.TempDir()
			app.userConfigDir = func() (string, error) { return dir, nil }
			path, err := app.profilePath("work")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if existing {
				if err := os.WriteFile(path, []byte(`old`), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := app.saveProfile("work", profileConfig{Token: "new-secret"}); err != nil {
				t.Fatal(err)
			}
			assertPOSIXPrivateFileMode(t, path)
			body, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(body), "new-secret") {
				t.Fatalf("readback=%q err=%v", body, err)
			}
		})
	}
}

func TestProfileTargetResolutionAndCredentialRedaction(t *testing.T) {
	app, out, errOut := newTestApp(t, nil)
	dir := t.TempDir()
	app.userConfigDir = func() (string, error) { return dir, nil }

	if code := app.Run(context.Background(), []string{"profiles", "set", "prod", "--base-url", "http://example.test", "--token", "sk-secret"}); code != 0 {
		t.Fatalf("profiles set exit code = %d; stderr=%q", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"profiles", "get", "prod"}); code != 0 {
		t.Fatalf("profiles get exit code = %d; stderr=%q", code, errOut.String())
	}
	if strings.Contains(out.String(), "sk-secret") || !strings.Contains(out.String(), "<redacted>") {
		t.Fatalf("profile output did not redact token: %q", out.String())
	}

	if err := app.saveProfile("work", profileConfig{BaseURL: "http://example.invalid", Token: "ordinary-secret", SCIMToken: "provisioning-secret"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"profiles", "get", "work"}); code != 0 {
		t.Fatalf("profiles get work code=%d stderr=%q", code, errOut.String())
	}
	if strings.Contains(out.String(), "ordinary-secret") || strings.Contains(out.String(), "provisioning-secret") || !strings.Contains(out.String(), "<redacted>") {
		t.Fatalf("credential disclosure: %s", out.String())
	}
}

func TestProfilesValidationSecureOutAndDelete(t *testing.T) {
	t.Run("set rejects missing, relative, and legacy url flags", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
			want string
		}{
			{"missing base-url", []string{"profiles", "set", "prod"}, "profile base URL is required"},
			{"relative base-url", []string{"profiles", "set", "prod", "--base-url", "/relative"}, "Open WebUI URL must be an absolute URL"},
			{"removed --url", []string{"profiles", "set", "prod", "--url", "https://webui.example.test"}, "unknown option --url"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app, out, errOut := newTestApp(t, nil)
				if code := app.Run(context.Background(), tc.args); code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.want) {
					t.Fatalf("code=%d stdout=%q stderr=%q want=%q", code, out.String(), errOut.String(), tc.want)
				}
			})
		}
	})

	t.Run("rejects path traversal profile names", func(t *testing.T) {
		for _, bad := range []string{"../escape", `a\b`, "a/b", ".", ".."} {
			for _, args := range [][]string{
				{"profiles", "get", bad},
				{"profiles", "set", bad, "--base-url", "https://webui.example.test"},
				{"profiles", "delete", bad},
			} {
				app, _, errOut := newTestApp(t, nil)
				if code := app.Run(context.Background(), args); code == 0 || !strings.Contains(errOut.String(), "path separators") {
					t.Fatalf("args=%v code=%d stderr=%q", args, code, errOut.String())
				}
			}
		}
	})

	t.Run("get --out writes redacted profile securely and delete is idempotent", func(t *testing.T) {
		app, out, errOut := newTestApp(t, nil)
		if err := app.saveProfile("work", profileConfig{BaseURL: "https://webui.example.test", Token: "secret-a", SCIMToken: "secret-b"}); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(t.TempDir(), "profile.json")
		if err := os.WriteFile(outPath, []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(outPath, 0o644); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"profiles", "get", "work", "--out", outPath}); code != 0 || out.Len() != 0 || errOut.Len() != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
		}
		assertPOSIXPrivateFileMode(t, outPath)
		written, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(written), "secret-a") || strings.Contains(string(written), "secret-b") || strings.Count(string(written), "<redacted>") != 2 {
			t.Fatalf("written profile = %q", string(written))
		}
		if code := app.Run(context.Background(), []string{"profiles", "delete", "work"}); code != 0 {
			t.Fatalf("delete code=%d stderr=%q", code, errOut.String())
		}
		path, err := app.profilePath("work")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("deleted profile still exists: %v", err)
		}
		if code := app.Run(context.Background(), []string{"profiles", "delete", "work"}); code != 0 {
			t.Fatalf("idempotent delete code=%d stderr=%q", code, errOut.String())
		}
	})
}
