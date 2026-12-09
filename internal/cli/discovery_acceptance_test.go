package cli

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestCommandHelpUsesOnlyMetadata(t *testing.T) {
	paths := map[string]bool{"": true}
	for _, references := range [][]string{referencePaths(actionHelpReferences), referencePaths(jsonInputReferences)} {
		for _, path := range references {
			words := strings.Fields(path)
			for n := 1; n <= len(words); n++ {
				paths[strings.Join(words[:n], " ")] = true
			}
		}
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	for _, path := range ordered {
		t.Run(path, func(t *testing.T) {
			app, out, errOut := newTestApp(t, nil)
			app.getenv = func(string) string { t.Fatal("help read environment"); return "" }
			app.userConfigDir = func() (string, error) { t.Fatal("help read configuration"); return "", nil }
			app.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("help made an HTTP request")
				return nil, nil
			})}
			if code := app.Run(context.Background(), append(strings.Fields(path), "--help")); code != 0 || errOut.Len() != 0 {
				t.Fatalf("code=%d stderr=%s", code, errOut)
			}
			if !strings.Contains(out.String(), "Usage:") || !strings.Contains(out.String(), "oictl "+path) || strings.Contains(out.String(), "\t") {
				t.Fatalf("incomplete help: %s", out)
			}
		})
	}
}

func referencePaths[T any](references map[string]T) []string {
	paths := make([]string, 0, len(references))
	for path := range references {
		paths = append(paths, path)
	}
	return paths
}

func TestHelpSkipsInputAndOutput(t *testing.T) {
	for _, command := range []string{"api /capture", "models create", "functions sync", "manifests apply", "files upload missing", "webhooks channels create channel-a", "config terminal-servers access-grants set connection-a"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			output := filepath.Join(dir, "output")
			if err := os.WriteFile(output, []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			app, out, errOut := newTestApp(t, nil)
			app.getenv = func(string) string { t.Fatal("help resolved credentials"); return "" }
			app.userConfigDir = func() (string, error) { t.Fatal("help loaded profile"); return "", nil }
			app.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("help made a request"); return nil, nil })}
			args := append(strings.Fields(command), "--file", filepath.Join(dir, "missing"), "--data", "conflict", "--timeout", "invalid", "--output", "invalid", "--out", output, "--help")
			if code := app.Run(context.Background(), args); code != 0 || errOut.Len() != 0 || !strings.Contains(out.String(), "Usage:") {
				t.Fatalf("code=%d stdout=%s stderr=%s", code, out, errOut)
			}
			if got, err := os.ReadFile(output); err != nil || string(got) != "preserve" {
				t.Fatalf("help changed output: %q err=%v", got, err)
			}
		})
	}
}

func TestVersionDoesNotResolveConnection(t *testing.T) {
	app, out, errOut := newTestApp(t, nil)
	app.getenv = func(string) string { t.Fatal("version read environment"); return "" }
	app.userConfigDir = func() (string, error) { t.Fatal("version loaded profile"); return "", nil }
	if code := app.Run(context.Background(), []string{"--version"}); code != 0 || out.String() != "oictl test\n" || errOut.Len() != 0 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out, errOut)
	}
}

func TestUnknownHelpPathDoesNotExecute(t *testing.T) {
	for _, command := range []string{"unknown", "users unknown", "providers openai config set", "knowledge sync custom-operation knowledge-a", "users ui-settings patch user-a"} {
		app, out, errOut := newTestApp(t, nil)
		app.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("unknown help path executed"); return nil, nil })}
		if code := app.Run(context.Background(), append(strings.Fields(command), "--help")); code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "unknown command") {
			t.Fatalf("%s: code=%d stdout=%s stderr=%s", command, code, out, errOut)
		}
	}
}

func TestBodyAndQueryHelpLookingValuesExecute(t *testing.T) {
	for _, value := range []string{"--help", "--version", "help", "version"} {
		app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "synthetic"})
		requests := 0
		app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			body, _ := io.ReadAll(r.Body)
			if string(body) != value {
				t.Errorf("body=%q want=%q", body, value)
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		})}
		if code := app.Run(context.Background(), []string{"api", "/capture", "--method", "POST", "--data", value}); code != 0 || requests != 1 {
			t.Fatalf("value=%q code=%d requests=%d stderr=%s", value, code, requests, errOut)
		}
	}
}
