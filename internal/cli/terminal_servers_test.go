package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTerminalServerAccessGrantsGetDiffSetAndPreserveConfig(t *testing.T) {
	dir := t.TempDir()
	desired := dir + "/grants.json"
	if err := os.WriteFile(desired, []byte(`[{"principal_type":"group","principal_id":"ops","permission":"read"}]`), 0o600); err != nil {
		t.Fatalf("write desired grants: %v", err)
	}
	requests := []string{}
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.URL.Path != "/api/v1/configs/terminal_servers" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"OTHER":{"keep":true},"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","url":"https://a","config":{"mode":"pty","access_grants":[{"principal_type":"user","principal_id":"u1","permission":"read"}]}},{"id":"shell-b","name":"Shell B","config":{"untouched":true}}]}`)
			return
		}
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s", r.Method)
		}
		posts++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode post body: %v", err)
		}
		if _, ok := body["OTHER"].(map[string]any); !ok {
			t.Fatalf("unknown top-level config was not preserved: %#v", body)
		}
		connections := body[terminalServerConnectionsKey].([]any)
		first := connections[0].(map[string]any)
		config := first["config"].(map[string]any)
		if first["url"] != "https://a" || config["mode"] != "pty" {
			t.Fatalf("target non-grant fields were not preserved: %#v", first)
		}
		grants := config["access_grants"].([]any)
		grant := grants[0].(map[string]any)
		if grant["principal_type"] != "group" || grant["principal_id"] != "ops" || grant["permission"] != "read" {
			t.Fatalf("access grants not replaced: %#v", grants)
		}
		second := connections[1].(map[string]any)
		if second["id"] != "shell-b" || second["config"].(map[string]any)["untouched"] != true {
			t.Fatalf("other connection was not preserved: %#v", second)
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-terminal"})
	if code := app.Run(context.Background(), []string{"config", "terminal-servers", "access-grants", "get", "shell-a"}); code != 0 || !strings.Contains(out.String(), `"principal_id":"u1"`) {
		t.Fatalf("get code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	before := len(requests)
	if code := app.Run(context.Background(), []string{"config", "terminal-servers", "access-grants", "diff", "shell-a", "--file", desired}); code != 0 {
		t.Fatalf("diff code=%d stderr=%q", code, errOut.String())
	}
	if posts != 0 || containsRequest(requests[before:], "POST ") || !strings.Contains(out.String(), `"grants_added"`) || !strings.Contains(out.String(), `"grants_removed"`) {
		t.Fatalf("diff output=%q posts=%d requests=%v", out.String(), posts, requests[before:])
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"config", "terminal-servers", "access-grants", "diff", "Shell A", "--file", desired}); code == 0 || !strings.Contains(errOut.String(), "not found") {
		t.Fatalf("display-name alias accepted: code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"config", "terminal-servers", "access-grants", "set", "shell-a", "--file", desired}); code != 0 || !strings.Contains(out.String(), `"access_grants"`) {
		t.Fatalf("set code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	if posts != 1 {
		t.Fatalf("posts = %d, want 1", posts)
	}
}

func TestTerminalServerConnectionLookupAndGrantParsing(t *testing.T) {
	connections := []map[string]any{
		{"id": "id-a", "name": "same", "config": map[string]any{"access_grants": []any{map[string]any{"principal_type": "user", "principal_id": "*", "permission": "read"}}}},
		{"id": "id-b", "name": "same"},
		{"id": "id-c", "name": "unique", "config": map[string]any{}},
	}
	if _, conn, err := lookupTerminalServerConnection(connections, "id-a"); err != nil || conn["id"] != "id-a" {
		t.Fatalf("lookup by id conn=%#v err=%v", conn, err)
	}
	if _, _, err := lookupTerminalServerConnection(connections, "unique"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("display-name lookup accepted: err = %v", err)
	}
	if _, _, err := lookupTerminalServerConnection(connections, "same"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("display-name alias accepted: err = %v", err)
	}
	if _, _, err := lookupTerminalServerConnection(connections, "missing"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("not found error = %v", err)
	}
	dupIDs := []map[string]any{{"id": "dup"}, {"id": "dup"}}
	if _, _, err := lookupTerminalServerConnection(dupIDs, "dup"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("duplicate id error = %v", err)
	}
	if grants, err := terminalServerAccessGrants(connections[1]); err != nil || len(grants) != 0 {
		t.Fatalf("missing config grants = %#v err=%v", grants, err)
	}
	if grants, err := terminalServerAccessGrants(connections[2]); err != nil || len(grants) != 0 {
		t.Fatalf("empty access_grants = %#v err=%v", grants, err)
	}

	arrayGrants, err := decodeDesiredAccessGrants([]byte(`[{"principal_type":"user","principal_id":"*","permission":"read"},{"principal_type":"user","principal_id":"*","permission":"read"}]`))
	if err != nil || len(arrayGrants) != 1 || arrayGrants[0].PrincipalID != "*" {
		t.Fatalf("array grants = %#v err=%v", arrayGrants, err)
	}
	emptyGrants, err := decodeDesiredAccessGrants([]byte(`[]`))
	if err != nil || emptyGrants == nil || len(emptyGrants) != 0 {
		t.Fatalf("empty array grants = %#v err=%v", emptyGrants, err)
	}
	for _, tc := range []struct {
		name    string
		input   string
		wantErr string
	}{
		{"object wrapper rejected", `{"access_grants":[]}`, "JSON array"},
		{"object wrapper with grants rejected", `{"access_grants":[{"principal_type":"user","principal_id":"u1","permission":"read"}]}`, "JSON array"},
		{"null rejected", `null`, "JSON array"},
		{"null element rejected", `[null]`, "must be an object"},
		{"trailing json rejected", `[] []`, "trailing"},
		{"wrong case key rejected", `[{"PRINCIPAL_TYPE":"user","principal_id":"u1","permission":"read"}]`, "unknown access grant field"},
		{"misspelled key rejected", `[{"principal_type":"user","principal_id":"u1","permission":"read","typo":"x"}]`, "unknown access grant field"},
		{"non-string value rejected", `[{"principal_type":"user","principal_id":123,"permission":"read"}]`, "must be a string"},
		{"manifest selector rejected", `[{"principal_type":"group","principal_name":"Ops","permission":"read"}]`, "only supported in manifests"},
		{"invalid principal type", `[{"principal_type":"role","principal_id":"admin","permission":"read"}]`, "user and group"},
		{"invalid permission", `[{"principal_type":"user","principal_id":"u1","permission":"admin"}]`, "read and write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeDesiredAccessGrants([]byte(tc.input)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("decodeDesiredAccessGrants(%s) err = %v, want %q", tc.input, err, tc.wantErr)
			}
		})
	}
}

func TestTerminalServerAccessGrantSetFailsClosedOnMalformedPostResponse(t *testing.T) {
	for _, tc := range []struct {
		name     string
		postBody string
		wantErr  string
	}{
		{"malformed json", `{bad`, "decode terminal server config response"},
		{"null body", `null`, "decode terminal server config response"},
		{"missing connections key", `{}`, "missing TERMINAL_SERVER_CONNECTIONS"},
		{"null connections key", `{"TERMINAL_SERVER_CONNECTIONS":null}`, "must be a JSON array"},
		{"missing target connection", `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"other","name":"Other"}]}`, "not found"},
		{"malformed returned config", `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","config":"bad"}]}`, "config is not an object"},
		{"malformed returned grants", `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","config":{"access_grants":"bad"}}]}`, "decode terminal server access_grants"},
		{"empty returned grant object", `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","config":{"access_grants":[{}]}}]}`, `access grant field "principal_type" is required`},
		{"local selector in returned grant", `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","config":{"access_grants":[{"principal_type":"user","principal_email":"u@example.test","permission":"read"}]}}]}`, "local selector field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodGet:
					_, _ = io.WriteString(w, `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","config":{"access_grants":[]}}]}`)
				case http.MethodPost:
					_, _ = io.WriteString(w, tc.postBody)
				default:
					t.Fatalf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()

			app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-terminal"})
			code := app.Run(context.Background(), []string{"config", "terminal-servers", "access-grants", "set", "shell-a", "--data", `[{"principal_type":"user","principal_id":"u1","permission":"read"}]`})
			if code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.wantErr) {
				t.Fatalf("code=%d stdout=%q stderr=%q wantErr=%q", code, out.String(), errOut.String(), tc.wantErr)
			}
		})
	}

	for _, action := range []string{"get", "diff"} {
		t.Run(action+" fails closed on malformed remote ACL", func(t *testing.T) {
			for _, tc := range []struct {
				name    string
				grants  string
				wantErr string
			}{
				{"empty object", `[{}]`, `access grant field "principal_type" is required`},
				{"null principal_id", `[{"principal_type":"user","principal_id":null,"permission":"read"}]`, `access grant field "principal_id" is required`},
				{"invalid enum", `[{"principal_type":"role","principal_id":"r1","permission":"read"}]`, `invalid access grant principal_type`},
				{"local selector", `[{"principal_type":"group","principal_name":"Ops","permission":"read"}]`, `local selector field`},
			} {
				t.Run(tc.name, func(t *testing.T) {
					posts := 0
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Method != http.MethodGet {
							posts++
						}
						_, _ = io.WriteString(w, `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","url":"https://a","config":{"access_grants":`+tc.grants+`}}]}`)
					}))
					defer server.Close()

					args := []string{"config", "terminal-servers", "access-grants", action, "shell-a"}
					if action == "diff" {
						args = append(args, "--data", `[]`)
					}
					app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-terminal"})
					code := app.Run(context.Background(), args)
					if code == 0 || posts != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.wantErr) {
						t.Fatalf("code=%d posts=%d stdout=%q stderr=%q wantErr=%q", code, posts, out.String(), errOut.String(), tc.wantErr)
					}
				})
			}
		})
	}
}

func TestTerminalServerAccessGrantSetReportsServerFilteredResponse(t *testing.T) {
	desired := t.TempDir() + "/grants.json"
	if err := os.WriteFile(desired, []byte(`[{"principal_type":"user","principal_id":"*","permission":"read"}]`), 0o600); err != nil {
		t.Fatalf("write desired grants: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","config":{"access_grants":[]}}]}`)
		case http.MethodPost:
			_, _ = io.WriteString(w, `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell A","config":{"access_grants":[]}}]}`)
		default:
			t.Fatalf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-terminal"})
	if code := app.Run(context.Background(), []string{"config", "terminal-servers", "access-grants", "set", "shell-a", "--file", desired}); code != 0 {
		t.Fatalf("set code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "server_grants_missing") || !strings.Contains(out.String(), `"principal_id":"*"`) {
		t.Fatalf("filtered output = %q", out.String())
	}
}

func TestTerminalGrantOutput(t *testing.T) {
	for _, action := range []string{"get", "diff", "set"} {
		for _, sink := range []string{"stdout", "new", "existing", "directory", "error-writer", "short-writer"} {
			t.Run(action+"/"+sink, func(t *testing.T) {
				grant := map[string]any{"principal_type": "group", "principal_id": "group-a", "permission": "read"}
				config := map[string]any{"TERMINAL_SERVER_CONNECTIONS": []any{map[string]any{"id": "terminal-a", "name": "Terminal", "config": map[string]any{"access_grants": []any{grant}, "keep": true}}}}
				gets, posts := 0, 0
				app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != terminalServersConfigPath {
						t.Errorf("path=%s", r.URL.Path)
					}
					if r.Method == http.MethodPost {
						posts++
						if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
							t.Error(err)
						}
					} else {
						gets++
					}
					_ = json.NewEncoder(w).Encode(config)
				})
				args := []string{"config", "terminal-servers", "access-grants", action, "terminal-a"}
				if action != "get" {
					args = append(args, "--data", `[{"principal_type":"group","principal_id":"group-a","permission":"read"}]`)
				}
				path := filepath.Join(t.TempDir(), "grants.json")
				switch sink {
				case "new", "existing", "directory":
					args = append(args, "--out", path)
					if sink == "existing" {
						if err := os.WriteFile(path, []byte("old bytes"), 0644); err != nil {
							t.Fatal(err)
						}
						if err := os.Chmod(path, 0644); err != nil {
							t.Fatal(err)
						}
					}
					if sink == "directory" {
						if err := os.Mkdir(path, 0700); err != nil {
							t.Fatal(err)
						}
					}
				case "error-writer":
					app.out = failWriter{}
				case "short-writer":
					app.out = failWriter{short: true}
				}
				code := app.Run(context.Background(), args)
				wantPosts := 0
				if action == "set" {
					wantPosts = 1
				}
				if gets != 1 || posts != wantPosts {
					t.Fatalf("gets=%d posts=%d; no mutation replay permitted", gets, posts)
				}
				if sink == "directory" || strings.HasSuffix(sink, "writer") {
					if code == 0 || errOut.Len() == 0 {
						t.Fatalf("failed sink code=%d stderr=%s", code, errOut)
					}
					return
				}
				if code != 0 {
					t.Fatalf("code=%d stderr=%s", code, errOut)
				}
				data := []byte(out.String())
				if sink != "stdout" {
					if out.Len() != 0 {
						t.Fatalf("file output leaked stdout=%s", out)
					}
					var err error
					data, err = os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					assertPOSIXPrivateFileMode(t, path)
				}
				var got any
				if err := json.Unmarshal(data, &got); err != nil {
					t.Fatalf("invalid output=%q: %v", data, err)
				}
				var want any
				switch action {
				case "get":
					want = []any{grant}
				case "diff":
					want = map[string]any{"grants_added": nil, "grants_removed": nil}
				case "set":
					want = map[string]any{"connection": "terminal-a", "access_grants": []any{grant}}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got=%v want=%v", got, want)
				}
			})
		}
	}
}

func TestTerminalServerDecodedConfigContract(t *testing.T) {
	for _, raw := range []string{`{}`, `{"config":null}`, `{"config":{}}`, `{"config":{"mode":"pty","access_grants":[]}}`, `{"config":[]}`, `{"config":"invalid"}`} {
		t.Run(raw, func(t *testing.T) {
			cfg, err := decodeTerminalServerConfig([]byte(`{"TERMINAL_SERVER_CONNECTIONS":[` + raw + `]}`))
			if err != nil {
				t.Fatal(err)
			}
			conn := cfg.connections[0]
			got, grantsErr := terminalServerAccessGrants(conn)
			if raw == `{"config":[]}` || raw == `{"config":"invalid"}` {
				if grantsErr == nil || grantsErr.Error() != "terminal server connection config is not an object" {
					t.Fatalf("invalid config grants err: %v", grantsErr)
				}
			} else if grantsErr != nil || len(got) != 0 {
				t.Fatalf("unexpected grants: %v err=%v", got, grantsErr)
			}
			before, _ := json.Marshal(conn)
			_ = terminalServerManifestSpec(conn)
			after, _ := json.Marshal(conn)
			if string(before) != string(after) {
				t.Fatalf("reading manifest spec mutated config: %s -> %s", before, after)
			}
			original := conn["config"]
			err = setTerminalServerAccessGrants(conn, []accessGrant{{PrincipalType: "user", PrincipalID: "user-a", Permission: "read"}})
			if raw == `{"config":[]}` || raw == `{"config":"invalid"}` {
				if err == nil || err.Error() != "terminal server connection config is not an object" {
					t.Fatalf("invalid config: %v", err)
				}
				return
			}
			afterGrants, afterErr := terminalServerAccessGrants(conn)
			if err != nil || afterErr != nil || len(afterGrants) != 1 {
				t.Fatalf("set grants: %v afterErr=%v config=%v", err, afterErr, conn)
			}
			if config, ok := original.(map[string]any); ok {
				var oldConn map[string]any
				_ = json.Unmarshal(before, &oldConn)
				if !reflect.DeepEqual(config, oldConn["config"]) {
					t.Fatalf("grant update mutated caller-owned config: %v", config)
				}
			}
		})
	}
}
