package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFunctionsListFilterGetFormattingAndErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer sk-functions" {
			t.Fatalf("Authorization = %q", got)
		}
		switch r.URL.Path {
		case "/api/v1/functions/list":
			_, _ = io.WriteString(w, `[{"id":"fn_a","name":"Action","type":"action","is_active":true,"is_global":false,"created_at":1,"updated_at":2,"content":"print('a')"},{"id":"filter_a","name":"Filter","type":"filter","is_active":false,"is_global":true,"created_at":3,"updated_at":4,"content":"print('f')","meta":{"toggle":true}}]`)
		case "/api/v1/functions/id/filter_a":
			_, _ = io.WriteString(w, `{"id":"filter_a","name":"Filter","type":"filter","content":"class Filter: pass","meta":{"toggle":true}}`)
		case "/api/v1/functions/id/missing":
			http.Error(w, `{"detail":"not found"}`, http.StatusNotFound)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-functions"})
	if code := app.Run(context.Background(), []string{"functions", "list"}); code != 0 {
		t.Fatalf("list code=%d stderr=%q", code, errOut.String())
	}
	for _, want := range []string{"ID", "NAME", "TYPE", "ACTIVE", "GLOBAL", "UPDATED_AT", "CREATED_AT", "fn_a", "filter_a"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("list table missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "list", "--type", "filter", "--output", "json"}); code != 0 {
		t.Fatalf("filter list code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"id":"filter_a"`) || strings.Contains(out.String(), `"id":"fn_a"`) {
		t.Fatalf("filtered json = %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "get", "filter_a"}); code != 0 {
		t.Fatalf("get code=%d stderr=%q", code, errOut.String())
	}
	for _, want := range []string{`"content":"class Filter: pass"`, `"meta":{"toggle":true}`, `"type":"filter"`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("get json missing %q: %q", want, out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "get", "missing"}); code == 0 || !strings.Contains(errOut.String(), "404 Not Found") || !strings.Contains(errOut.String(), "not found") {
		t.Fatalf("missing get code=%d stderr=%q", code, errOut.String())
	}
}

func TestFunctionsLifecycleRequestsPayloadsOutputAndConfirmation(t *testing.T) {
	payload := t.TempDir() + "/function.json"
	if err := os.WriteFile(payload, []byte(`{"id":"filter_a","name":"Filter","content":"class Filter: pass","meta":{}}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/functions/create":
			if string(body) == `{"id":"bad"}` {
				http.Error(w, `{"detail":"Error loading function"}`, http.StatusBadRequest)
				return
			}
			if string(body) != `{"id":"filter_a","name":"Filter","content":"class Filter: pass","meta":{}}` {
				t.Fatalf("create body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"id":"filter_a","type":"filter","is_active":true}`)
		case "/api/v1/functions/id/filter_a/update":
			if string(body) != `{"name":"Updated","content":"class Filter: pass"}` {
				t.Fatalf("update body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"id":"filter_a","type":"filter","name":"Updated"}`)
		case "/api/v1/functions/id/filter_a/delete":
			if r.Method != http.MethodDelete {
				t.Fatalf("delete method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `true`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-functions"})
	if code := app.Run(context.Background(), []string{"functions", "create", "--file", payload}); code != 0 {
		t.Fatalf("create code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"type":"filter"`) {
		t.Fatalf("create output = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "update", "filter_a", "--data", `{"name":"Updated","content":"class Filter: pass"}`}); code != 0 {
		t.Fatalf("update code=%d stderr=%q", code, errOut.String())
	}
	errOut.Reset()
	before := len(requests)
	if code := app.Run(context.Background(), []string{"functions", "delete", "filter_a"}); code == 0 || !strings.Contains(errOut.String(), "requires --yes") {
		t.Fatalf("delete without confirmation code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("delete without --yes contacted server: %v", requests[before:])
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "delete", "filter_a", "--yes"}); code != 0 {
		t.Fatalf("delete code=%d stderr=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "create", "--data", `{"id":"bad"}`}); code == 0 || !strings.Contains(errOut.String(), "400 Bad Request") || !strings.Contains(errOut.String(), "Error loading function") {
		t.Fatalf("validation code=%d stderr=%q", code, errOut.String())
	}
}

func TestFunctionsExportLoadURLSyncAndConfirmation(t *testing.T) {
	dir := t.TempDir()
	outPath := dir + "/functions.json"
	syncPath := dir + "/sync.json"
	if err := os.WriteFile(syncPath, []byte(`{"functions":[{"id":"fn_a","content":"print(1)"}]}`), 0o600); err != nil {
		t.Fatalf("write sync payload: %v", err)
	}
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/functions/export":
			if r.URL.Query().Get("include_valves") != "true" {
				t.Fatalf("export query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[{"id":"fn_a","valves":{"x":1}}]`)
		case "/api/v1/functions/load/url":
			if string(body) == `{"url":"https://example.invalid/bad.py"}` {
				http.Error(w, `{"detail":"Failed to fetch the function"}`, http.StatusBadRequest)
				return
			}
			if string(body) != `{"url":"https://example.invalid/function.py"}` {
				t.Fatalf("load-url body = %q", string(body))
			}
			_, _ = io.WriteString(w, `{"name":"function","content":"print(1)"}`)
		case "/api/v1/functions/sync":
			if string(body) != `{"functions":[{"id":"fn_a","content":"print(1)"}]}` {
				t.Fatalf("sync body = %q", string(body))
			}
			_, _ = io.WriteString(w, `[{"id":"fn_a","type":"action"}]`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-functions"})
	if code := app.Run(context.Background(), []string{"functions", "export", "--include-valves", "--out", outPath}); code != 0 {
		t.Fatalf("export code=%d stderr=%q", code, errOut.String())
	}
	if body, err := os.ReadFile(outPath); err != nil || string(body) != `[{"id":"fn_a","valves":{"x":1}}]` {
		t.Fatalf("export file = %q, err=%v", string(body), err)
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "load-url", "https://example.invalid/function.py"}); code != 0 {
		t.Fatalf("load-url code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"content":"print(1)"`) {
		t.Fatalf("load-url output = %q", out.String())
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "load-url", "https://example.invalid/bad.py"}); code == 0 || !strings.Contains(errOut.String(), "400 Bad Request") || !strings.Contains(errOut.String(), "Failed to fetch the function") {
		t.Fatalf("load-url error code=%d stderr=%q", code, errOut.String())
	}
	errOut.Reset()
	before := len(requests)
	if code := app.Run(context.Background(), []string{"functions", "sync", "--file", syncPath}); code == 0 || !strings.Contains(errOut.String(), "can remove remote functions") {
		t.Fatalf("sync without confirmation code=%d stderr=%q", code, errOut.String())
	}
	if len(requests) != before {
		t.Fatalf("sync without --yes contacted server: %v", requests[before:])
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "sync", "--file", syncPath, "--yes"}); code != 0 {
		t.Fatalf("sync code=%d stderr=%q", code, errOut.String())
	}
}

func TestFunctionsTogglePathsAndForbiddenErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/functions/id/fn_a/toggle":
			_, _ = io.WriteString(w, `{"id":"fn_a","is_active":false}`)
		case "/api/v1/functions/id/fn_a/toggle/global":
			_, _ = io.WriteString(w, `{"id":"fn_a","is_global":true}`)
		case "/api/v1/functions/id/denied/toggle":
			http.Error(w, `{"detail":"forbidden"}`, http.StatusForbidden)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-functions"})
	if code := app.Run(context.Background(), []string{"functions", "toggle", "fn_a"}); code != 0 || !strings.Contains(out.String(), `"is_active":false`) {
		t.Fatalf("toggle code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "toggle-global", "fn_a"}); code != 0 || !strings.Contains(out.String(), `"is_global":true`) {
		t.Fatalf("toggle-global code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"functions", "toggle", "denied"}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") || !strings.Contains(errOut.String(), "forbidden") {
		t.Fatalf("forbidden code=%d stderr=%q", code, errOut.String())
	}
}

func TestFunctionSyncEnvelope(t *testing.T) {
	for _, input := range []string{`[]`, `[{"id":"f"}]`, `{}`, `{"id":"f"}`, `{"models":[]}`, `{"functions":null}`, `{"functions":{}}`, `{"functions":"bad"}`, `{"functions":[null]}`, `{"functions":["bad"]}`, `null`, `true`, `[`, `[] trailing`} {
		t.Run(input, func(t *testing.T) {
			calls := 0
			app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = io.WriteString(w, `{}`) })
			code := app.Run(context.Background(), []string{"functions", "sync", "--yes", "--data", input})
			if code == 0 || calls != 0 {
				t.Fatalf("unsafe envelope code=%d calls=%d stderr=%s", code, calls, errOut)
			}
		})
	}
	for _, input := range []string{`{"functions":[]}`, `{"functions":[{"id":"f"}],"extension":true}`} {
		t.Run("valid/"+input, func(t *testing.T) {
			var gotBody string
			app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/functions/sync" {
					t.Errorf("request = %s %s", r.Method, r.URL.Path)
				}
				body, _ := io.ReadAll(r.Body)
				gotBody = string(body)
				_, _ = io.WriteString(w, `[]`)
			})
			if code := app.Run(context.Background(), []string{"functions", "sync", "--yes", "--data", input}); code != 0 || gotBody != input {
				t.Fatalf("code=%d gotBody=%q want=%q stderr=%s", code, gotBody, input, errOut)
			}
		})
	}
}

func TestFunctionsListAndTableRendering(t *testing.T) {
	rawPretty := "[\n  {\"id\":\"fn_a\",\"name\":\"Alpha\",\"type\":\"pipe\",\"is_active\":true,\"is_global\":false,\"updated_at\":20,\"created_at\":10},\n  {\"id\":\"fn_b\",\"name\":\"Beta\",\"type\":\"filter\",\"is_active\":false,\"is_global\":true,\"updated_at\":40,\"created_at\":30}\n]\n"
	app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/functions/list" {
			_, _ = io.WriteString(w, rawPretty)
		}
	})

	// Unfiltered JSON preserves raw bytes verbatim.
	if code := app.Run(context.Background(), []string{"functions", "list", "--output", "json"}); code != 0 || errOut.Len() != 0 {
		t.Fatalf("unfiltered json code=%d stderr=%s", code, errOut)
	}
	if out.String() != rawPretty {
		t.Fatalf("unfiltered json changed:\ngot =%q\nwant=%q", out.String(), rawPretty)
	}

	// Unfiltered table uses canonical is_active/is_global fields and exact column layout.
	out.Reset()
	if code := app.Run(context.Background(), []string{"functions", "list"}); code != 0 {
		t.Fatalf("table code=%d stderr=%s", code, errOut)
	}
	wantTable := "" +
		"ID   NAME  TYPE   ACTIVE GLOBAL UPDATED_AT CREATED_AT\n" +
		"fn_a Alpha pipe   true   false  20         10        \n" +
		"fn_b Beta  filter false  true   40         30        \n"
	if out.String() != wantTable {
		t.Fatalf("table mismatch:\ngot:\n%q\nwant:\n%q", out.String(), wantTable)
	}

	// Legacy active/global response aliases are not consulted.
	aliasApp, aliasOut, aliasErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"id":"fn_legacy","name":"Legacy","type":"pipe","active":true,"global":true,"updated_at":20,"created_at":10}]`)
	})
	if code := aliasApp.Run(context.Background(), []string{"functions", "list"}); code != 0 || aliasErr.Len() != 0 {
		t.Fatalf("alias table code=%d stderr=%s", code, aliasErr)
	}
	wantAliasTable := "" +
		"ID        NAME   TYPE ACTIVE GLOBAL UPDATED_AT CREATED_AT\n" +
		"fn_legacy Legacy pipe               20         10        \n"
	if aliasOut.String() != wantAliasTable {
		t.Fatalf("alias table mismatch:\ngot:\n%q\nwant:\n%q", aliasOut.String(), wantAliasTable)
	}

	// Filtered table (single match).
	out.Reset()
	if code := app.Run(context.Background(), []string{"functions", "list", "--type", "filter"}); code != 0 {
		t.Fatalf("filtered table code=%d stderr=%s", code, errOut)
	}
	wantFilteredTable := "" +
		"ID   NAME TYPE   ACTIVE GLOBAL UPDATED_AT CREATED_AT\n" +
		"fn_b Beta filter false  true   40         30        \n"
	if out.String() != wantFilteredTable {
		t.Fatalf("filtered table mismatch:\ngot:\n%q\nwant:\n%q", out.String(), wantFilteredTable)
	}

	// Filtered empty match -> "No results\n" in table mode, "[]" in JSON mode and --out file.
	out.Reset()
	if code := app.Run(context.Background(), []string{"functions", "list", "--type", "missing"}); code != 0 || out.String() != "No results\n" {
		t.Fatalf("empty filtered table code=%d out=%q stderr=%s", code, out.String(), errOut)
	}
	out.Reset()
	if code := app.Run(context.Background(), []string{"functions", "list", "--type", "missing", "--output", "json"}); code != 0 || out.String() != "[]" {
		t.Fatalf("empty filtered json code=%d out=%q stderr=%s", code, out.String(), errOut)
	}
	outFile := filepath.Join(t.TempDir(), "filtered.json")
	out.Reset()
	if code := app.Run(context.Background(), []string{"functions", "list", "--type", "filter", "--out", outFile}); code != 0 || out.Len() != 0 {
		t.Fatalf("filtered out code=%d stdout=%q stderr=%s", code, out.String(), errOut)
	}
	written, err := os.ReadFile(outFile)
	if err != nil || !strings.Contains(string(written), `"id":"fn_b"`) || strings.Contains(string(written), `"id":"fn_a"`) {
		t.Fatalf("filtered out file=%q err=%v", written, err)
	}

	// Malformed or non-array responses fail closed in both table and filtered modes;
	// unfiltered JSON mode preserves raw bytes verbatim.
	for _, body := range []string{"not-json", "null", "[null]"} {
		badApp, badOut, badErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		})
		if code := badApp.Run(context.Background(), []string{"functions", "list"}); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "decode function list:") {
			t.Fatalf("body=%q table code=%d out=%q stderr=%q", body, code, badOut.String(), badErr.String())
		}
		badOut.Reset()
		badErr.Reset()
		if code := badApp.Run(context.Background(), []string{"functions", "list", "--type", "filter"}); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), "decode function list:") {
			t.Fatalf("body=%q filtered code=%d out=%q stderr=%q", body, code, badOut.String(), badErr.String())
		}
		badOut.Reset()
		badErr.Reset()
		if code := badApp.Run(context.Background(), []string{"functions", "list", "--output", "json"}); code != 0 || badOut.String() != body {
			t.Fatalf("body=%q json code=%d out=%q stderr=%q", body, code, badOut.String(), badErr.String())
		}
	}

	// Generic table rendering via executeStructured: preferred 4-column cap, alphabetical fallback, truncation, floats.
	longText := strings.Repeat("a", 50)
	wantTrunc := strings.Repeat("a", 45) + "..."
	genericApp, genericOut, genericErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"id":"r1","z_extra":"`+longText+`","a_extra":3.5,"count":7.0,"meta":{"k":"`+longText+`"}}]`)
	})
	if code := genericApp.Run(context.Background(), []string{"channels", "list"}); code != 0 || genericErr.Len() != 0 {
		t.Fatalf("generic table code=%d stderr=%s", code, genericErr)
	}
	wantGeneric := "" +
		"ID COUNT A_EXTRA META                                            \n" +
		"r1 7     3.5     {\"k\":\"" + strings.Repeat("a", 39) + "...\n"
	if genericOut.String() != wantGeneric {
		t.Fatalf("generic table mismatch:\ngot:\n%q\nwant:\n%q", genericOut.String(), wantGeneric)
	}
	if got := tableValue(longText); got != wantTrunc {
		t.Fatalf("tableValue truncation = %q, want %q", got, wantTrunc)
	}
	if got := tableValue(nil); got != "" {
		t.Fatalf("tableValue(nil) = %q", got)
	}
	if got := tableValue(true); got != "true" {
		t.Fatalf("tableValue(true) = %q", got)
	}
}
