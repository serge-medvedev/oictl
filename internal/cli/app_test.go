package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newTestApp(t testing.TB, env map[string]string) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	out := &bytes.Buffer{}
	err := &bytes.Buffer{}
	app := New(out, err, "test")
	configDir := t.TempDir()
	app.userConfigDir = func() (string, error) { return configDir, nil }
	app.getenv = func(key string) string { return env[key] }
	return app, out, err
}

func querySuffix(raw string) string {
	if raw == "" {
		return ""
	}
	return "?" + raw
}

// All requests are intercepted locally; no production credentials or endpoints.
func coreTestApp(t *testing.T, response string) (*App, *int) {
	t.Helper()
	app, _, _ := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "http://example.invalid", "OPEN_WEBUI_API_KEY": "synthetic"})
	calls := new(int)
	app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		*calls++
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	return app, calls
}

type failWriter struct{ short bool }

func (w failWriter) Write(p []byte) (int, error) {
	if w.short {
		return len(p) / 2, nil
	}
	return 0, io.ErrClosedPipe
}

func TestZeroOperandActionsRejectSelectors(t *testing.T) {
	for _, group := range []string{"models", "files"} {
		actions := []string{"list", "search", "count", "delete-all"}
		if group == "models" {
			actions = []string{"list", "base", "base-tags", "tags", "create", "import", "sync", "delete-all", "export"}
		}
		for _, action := range actions {
			t.Run(group+"/"+action, func(t *testing.T) {
				app, calls := coreTestApp(t, `true`)
				var diagnostics strings.Builder
				app.err = &diagnostics
				args := []string{group, action, "unexpected-selector"}
				if group == "models" && (action == "create" || action == "import" || action == "sync") {
					args = append(args, "--file", "/nonexistent-input")
				}
				if code := app.Run(context.Background(), args); code == 0 || *calls != 0 || !strings.Contains(diagnostics.String(), "usage:") {
					t.Fatalf("code=%d requests=%d stderr=%q", code, *calls, diagnostics.String())
				}
			})
		}
	}
}

func TestZeroOperandActionsRemainSupported(t *testing.T) {
	for _, args := range [][]string{
		{"models", "delete-all"}, {"files", "delete-all"}, {"models", "list"}, {"files", "list"},
		{"models", "create", "--data", `{"id":"example"}`},
		{"models", "import", "--data", `{"models":[]}`}, {"models", "sync", "--yes", "--data", `{"models":[]}`},
	} {
		app, calls := coreTestApp(t, `true`)
		if code := app.Run(context.Background(), args); code != 0 || *calls != 1 {
			t.Errorf("args=%q code=%d requests=%d", args, code, *calls)
		}
	}
}

func TestNestedHelpDoesNotDuplicateDiagnostic(t *testing.T) {
	app, _ := coreTestApp(t, `true`)
	app.out = failWriter{}
	var diagnostics strings.Builder
	app.err = &diagnostics
	if code := app.Run(context.Background(), []string{"models", "--help"}); code == 0 || strings.Count(diagnostics.String(), "write output:") != 1 {
		t.Errorf("code=%d stderr=%q", code, diagnostics.String())
	}
}

func surfaceTestApp(t *testing.T, env map[string]string, handler http.HandlerFunc) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	if env == nil {
		env = map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test", "OPEN_WEBUI_API_KEY": "synthetic"}
	}
	app, out, errOut := newTestApp(t, env)
	app.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body == nil {
			r.Body = http.NoBody
		}
		rec := httptest.NewRecorder()
		handler(rec, r)
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	})}
	return app, out, errOut
}

// chats.py:295,784,927,989,1123 and automations.py:163 use pages,
// whereas automation run history explicitly accepts skip/limit.
func TestPaginationRejectsIgnoredFlags(t *testing.T) {
	for _, command := range [][]string{
		{"chats", "list"}, {"chats", "list", "--user-id", "user-a"},
		{"chats", "list", "--archived", "true"}, {"chats", "list", "--folder-id", "folder-a"},
		{"chats", "search", "--query", "needle"}, {"automations", "list"},
	} {
		for _, flag := range []string{"limit", "skip"} {
			t.Run(strings.Join(command, " ")+"/"+flag, func(t *testing.T) {
				calls := 0
				app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = io.WriteString(w, `[]`) })
				args := append(append([]string{}, command...), "--"+flag, "1")
				if code := app.Run(context.Background(), args); code == 0 || calls != 0 {
					t.Fatalf("code=%d calls=%d stderr=%s", code, calls, errOut)
				}
			})
		}
	}
}

func TestPageAndRunOffsetControls(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		path  string
		query url.Values
		body  string
	}{
		{[]string{"chats", "list", "--page", "2"}, "/api/v1/chats/list", url.Values{"page": {"2"}}, `[]`},
		{[]string{"chats", "search", "--query", "needle", "--page", "2"}, "/api/v1/chats/search", url.Values{"text": {"needle"}, "page": {"2"}}, `[]`},
		{[]string{"automations", "list", "--page", "2", "--status", "active"}, "/api/v1/automations/list", url.Values{"page": {"2"}, "status": {"active"}}, `{"items":[]}`},
		{[]string{"automations", "runs", "list", "automation-a", "--skip", "30", "--limit", "1"}, "/api/v1/automations/automation-a/runs", url.Values{"skip": {"30"}, "limit": {"1"}}, `[]`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			calls := 0
			app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != tc.path || !reflect.DeepEqual(r.URL.Query(), tc.query) {
					t.Errorf("request=%s expected=%s %v", r.URL, tc.path, tc.query)
				}
				_, _ = io.WriteString(w, tc.body)
			})
			if code := app.Run(context.Background(), tc.args); code != 0 || calls != 1 {
				t.Fatalf("code=%d calls=%d stderr=%s", code, calls, errOut)
			}
		})
	}
}

func containsRequest(requests []string, prefix string) bool {
	for _, request := range requests {
		if strings.HasPrefix(request, prefix) {
			return true
		}
	}
	return false
}

func TestChannelActiveAndUserSettingsPayloads(t *testing.T) {
	t.Run("channels members active forwards canonical payloads verbatim without active alias rewrite", func(t *testing.T) {
		for _, tc := range []struct {
			name, input string
		}{
			{"canonical compact", `{"is_active":false}`},
			{"canonical padded with extra fields", `{ "z" : 1 , "is_active" : true }`},
			{"legacy active not rewritten", `{"active":true}`},
			{"invalid json passthrough", `{not-json`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var gotBody []byte
				calls := 0
				app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
					calls++
					if r.Method != http.MethodPost || r.URL.Path != "/api/v1/channels/ch-1/members/active" {
						t.Errorf("request = %s %s", r.Method, r.URL.Path)
					}
					gotBody, _ = io.ReadAll(r.Body)
					_, _ = io.WriteString(w, `{"ok":true}`)
				})
				if code := app.Run(context.Background(), []string{"channels", "members", "active", "ch-1", "--data", tc.input, "--output", "json"}); code != 0 || calls != 1 || string(gotBody) != tc.input {
					t.Fatalf("code=%d calls=%d gotBody=%q stderr=%q want=%q", code, calls, gotBody, errOut.String(), tc.input)
				}
			})
		}
	})

	t.Run("user settings payload guards toolServers and allows non-object ui passthrough", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			data    string
			allow   bool
			wantErr string
		}{
			{"whitespace empty", "   ", false, "a settings payload is required"},
			{"non-object", `[]`, false, "settings payload must be a JSON object"},
			{"null body", `null`, false, ""},
			{"ui null", `{"ui":null}`, false, ""},
			{"ui non-object", `{"ui":[]}`, false, ""},
			{"nested toolServers blocked", `{"ui":{"toolServers":[]}}`, false, "sensitive UI setting key toolServers requires --allow-sensitive-ui-keys"},
			{"nested toolServers allowed", `{"ui":{"toolServers":[]}}`, true, ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var gotBody []byte
				calls := 0
				app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
					calls++
					gotBody, _ = io.ReadAll(r.Body)
					_, _ = io.WriteString(w, `{}`)
				})
				args := []string{"users", "settings", "update", "--data", tc.data}
				if tc.allow {
					args = append(args, "--allow-sensitive-ui-keys")
				}
				code := app.Run(context.Background(), args)
				if tc.wantErr != "" {
					if code == 0 || calls != 0 || strings.TrimSpace(errOut.String()) != tc.wantErr {
						t.Fatalf("code=%d calls=%d stderr=%q want=%q", code, calls, errOut.String(), tc.wantErr)
					}
					return
				}
				if code != 0 || calls != 1 || !bytes.Equal(gotBody, []byte(tc.data)) {
					t.Fatalf("code=%d calls=%d gotBody=%q stderr=%q want=%q", code, calls, gotBody, errOut.String(), tc.data)
				}
			})
		}
	})
}

func TestDispatchWrappersAndGuards(t *testing.T) {
	t.Run("providers family, ollama-only errors, and request path/header guards", func(t *testing.T) {
		var seen []string
		app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.Method+" "+r.URL.RequestURI())
			_, _ = io.WriteString(w, `{"ok":true}`)
		})

		for _, tc := range []struct {
			args []string
			want []string
		}{
			{[]string{"providers", "other", "models"}, []string{`unknown command "other"`, "Run 'oictl providers --help' for usage."}},
			{[]string{"providers", "openai", "tags"}, []string{`unknown command "tags"`, "Run 'oictl providers openai --help' for usage."}},
			{[]string{"providers", "openai", "version"}, []string{`unknown command "version"`, "Run 'oictl providers openai --help' for usage."}},
			{[]string{"providers", "openai", "ps"}, []string{`unknown command "ps"`, "Run 'oictl providers openai --help' for usage."}},
			{[]string{"providers", "openai", "request", "https://external.example.test/v1"}, []string{"provider passthrough paths must be relative"}},
			{[]string{"providers", "openai", "request", "//external.example.test/v1"}, []string{"provider passthrough paths must be relative"}},
			{[]string{"providers", "openai", "request", "models", "--header", "authorization: Bearer bad"}, []string{"Authorization header overrides are not allowed"}},
		} {
			errOut.Reset()
			before := len(seen)
			code := app.Run(context.Background(), tc.args)
			if code == 0 || len(seen) != before {
				t.Fatalf("args=%v code=%d seen=%v stderr=%q", tc.args, code, seen[before:], errOut.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(errOut.String(), want) {
					t.Fatalf("args=%v stderr=%q missing %q", tc.args, errOut.String(), want)
				}
			}
		}

		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"providers", "ollama", "tags"}, "GET /ollama/api/tags"},
			{[]string{"providers", "ollama", "version"}, "GET /ollama/api/version"},
			{[]string{"providers", "ollama", "ps"}, "GET /ollama/api/ps"},
			{[]string{"providers", "openai", "request", "v1/models"}, "GET /openai/v1/models"},
			{[]string{"providers", "openai", "request", "/v1/models"}, "GET /openai/v1/models"},
		} {
			errOut.Reset()
			if code := app.Run(context.Background(), tc.args); code != 0 {
				t.Fatalf("args=%v code=%d stderr=%q", tc.args, code, errOut.String())
			}
			if seen[len(seen)-1] != tc.want {
				t.Fatalf("args=%v got=%q want=%q", tc.args, seen[len(seen)-1], tc.want)
			}
		}
	})

	t.Run("users list/search, chats share/archive/pin, scim token/resource, skills required body, valves usage", func(t *testing.T) {
		var seen []string
		app, _, errOut := surfaceTestApp(t, map[string]string{
			"OPEN_WEBUI_URL":        "https://webui.example.test",
			"OPEN_WEBUI_API_KEY":    "synthetic-api-key",
			"OPEN_WEBUI_SCIM_TOKEN": "synthetic-scim-token",
		}, func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.Method+" "+r.URL.RequestURI()+" auth="+r.Header.Get("Authorization"))
			_, _ = io.WriteString(w, `{"ok":true}`)
		})

		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"users", "list", "--query", "alice", "--page", "2"}, "GET /api/v1/users/?page=2&query=alice auth=Bearer synthetic-api-key"},
			{[]string{"users", "--query", "alice", "--page", "2", "list"}, "GET /api/v1/users/?page=2&query=alice auth=Bearer synthetic-api-key"},
			{[]string{"users", "search", "--query", "alice", "--page", "2"}, "GET /api/v1/users/search?page=2&query=alice auth=Bearer synthetic-api-key"},
			{[]string{"chats", "share", "c1"}, "POST /api/v1/chats/c1/share auth=Bearer synthetic-api-key"},
			{[]string{"chats", "archive", "c1"}, "POST /api/v1/chats/c1/archive auth=Bearer synthetic-api-key"},
			{[]string{"chats", "pin", "c1"}, "POST /api/v1/chats/c1/pin auth=Bearer synthetic-api-key"},
			{[]string{"scim", "users", "replace", "u1", "--data", `{}`}, "PUT /api/v1/scim/v2/Users/u1 auth=Bearer synthetic-scim-token"},
			{[]string{"scim", "groups", "patch", "g1", "--data", `{}`}, "PATCH /api/v1/scim/v2/Groups/g1 auth=Bearer synthetic-scim-token"},
			{[]string{"scim", "users", "list", "--start-index", "5", "--scim-token", "flag-scim"}, "GET /api/v1/scim/v2/Users?startIndex=5 auth=Bearer flag-scim"},
			{[]string{"scim", "--scim-token", "flag-scim", "users", "--start-index", "5", "list"}, "GET /api/v1/scim/v2/Users?startIndex=5 auth=Bearer flag-scim"},
		} {
			errOut.Reset()
			if code := app.Run(context.Background(), tc.args); code != 0 {
				t.Fatalf("args=%v code=%d stderr=%q", tc.args, code, errOut.String())
			}
			if seen[len(seen)-1] != tc.want {
				t.Fatalf("args=%v got=%q want=%q", tc.args, seen[len(seen)-1], tc.want)
			}
		}

		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"users", "list", "extra"}, "usage: oictl users list"},
			{[]string{"users", "search", "extra"}, "usage: oictl users search"},
			{[]string{"chats", "share"}, "usage: oictl chats share <chat-id>"},
			{[]string{"skills", "create"}, "a skill payload is required"},
			{[]string{"skills", "update", "s1"}, "a skill payload is required"},
			{[]string{"tools", "valves", "get"}, "usage: oictl tools valves get <tool-id>"},
			{[]string{"functions", "valves", "user", "update"}, "usage: oictl functions valves user update <function-id> (--data JSON | --file path | --file -)"},
		} {
			errOut.Reset()
			if code := app.Run(context.Background(), tc.args); code == 0 || !strings.Contains(errOut.String(), tc.want) {
				t.Fatalf("args=%v code=%d stderr=%q want=%q", tc.args, code, errOut.String(), tc.want)
			}
		}

		// Missing SCIM token fails before missing subcommand/positional.
		noScimApp, _, noScimErr := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": "https://webui.example.test"})
		if code := noScimApp.Run(context.Background(), []string{"scim", "users", "--scim-token", ""}); code == 0 || !strings.Contains(noScimErr.String(), "SCIM token is required") {
			t.Fatalf("missing scim token code=%d stderr=%q", code, noScimErr.String())
		}
	})
}

func TestRootInvocationVersionUnknownAndOptionPlacement(t *testing.T) {
	t.Run("version canonical only", func(t *testing.T) {
		app, out, errOut := newTestApp(t, nil)
		if code := app.Run(context.Background(), []string{"--version"}); code != 0 || out.String() != "oictl test\n" || errOut.Len() != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
		}
		out.Reset()
		errOut.Reset()
		if code := app.Run(context.Background(), []string{"--version", "extra"}); code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "--version does not accept arguments") {
			t.Fatalf("extra arg code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
		}
	})

	t.Run("unknown command emits generic error and contextual hint", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			want []string
		}{
			{[]string{"bogus"}, []string{`unknown command "bogus"`, "Run 'oictl --help' for usage."}},
			{[]string{"models", "bogus"}, []string{`unknown command "bogus"`, "Run 'oictl models --help' for usage."}},
			{[]string{"profiles", "bogus"}, []string{`unknown command "bogus"`, "Run 'oictl profiles --help' for usage."}},
		} {
			app, calls := coreTestApp(t, `true`)
			var errOut strings.Builder
			app.err = &errOut
			if code := app.Run(context.Background(), tc.args); code == 0 || *calls != 0 {
				t.Fatalf("args=%v code=%d calls=%d stderr=%q", tc.args, code, *calls, errOut.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(errOut.String(), want) {
					t.Fatalf("args=%v stderr=%q missing %q", tc.args, errOut.String(), want)
				}
			}
		}
	})

	t.Run("local options accepted before and after action when allowed", func(t *testing.T) {
		for _, args := range [][]string{
			{"models", "--query", "alpha", "--page", "2", "list"},
			{"models", "list", "--query", "alpha", "--page", "2"},
		} {
			calls := 0
			app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != "/api/v1/models/list" || r.URL.Query().Get("query") != "alpha" || r.URL.Query().Get("page") != "2" {
					t.Errorf("unexpected request %s", r.URL.String())
				}
				_, _ = io.WriteString(w, `[]`)
			})
			if code := app.Run(context.Background(), args); code != 0 || calls != 1 {
				t.Fatalf("args=%v code=%d calls=%d stderr=%q", args, code, calls, errOut.String())
			}
		}
		app, calls := coreTestApp(t, `[]`)
		var errOut strings.Builder
		app.err = &errOut
		if code := app.Run(context.Background(), []string{"models", "--yes", "list"}); code == 0 || *calls != 0 || !strings.Contains(errOut.String(), "--yes is not supported by models list") {
			t.Fatalf("unsupported option before action: code=%d calls=%d stderr=%q", code, *calls, errOut.String())
		}
	})

	t.Run("test constructor isolates config and environment", func(t *testing.T) {
		t.Setenv("OPEN_WEBUI_URL", "https://host-env.example.invalid")
		t.Setenv("OPEN_WEBUI_API_KEY", "host-env-secret")
		t.Setenv("OICTL_PROFILE", "host-profile")

		appA, _, _ := newTestApp(t, nil)
		appB, _, _ := newTestApp(t, nil)
		dirA, errA := appA.userConfigDir()
		dirB, errB := appB.userConfigDir()
		if errA != nil || errB != nil || dirA == "" || dirB == "" || dirA == dirB {
			t.Fatalf("config dirs not isolated: dirA=%q errA=%v dirB=%q errB=%v", dirA, errA, dirB, errB)
		}
		if appA.getenv("OPEN_WEBUI_URL") != "" || appA.getenv("OPEN_WEBUI_API_KEY") != "" || appA.getenv("OICTL_PROFILE") != "" {
			t.Fatal("newTestApp leaked host environment")
		}
		if _, err := appA.resolveTarget(globalOptions{}, true); err == nil {
			t.Fatal("isolated app resolved target from host environment or config")
		}
	})
}
