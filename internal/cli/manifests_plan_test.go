package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobalValveManifestPlanning(t *testing.T) {
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/tools/id/weather_tool/valves":
			_, _ = io.WriteString(w, `null`)
		case "/api/v1/tools/id/same_tool/valves":
			_, _ = io.WriteString(w, `{"enabled":true}`)
		case "/api/v1/functions/id/fn_a/valves":
			_, _ = io.WriteString(w, `{"level":1,"enabled":false}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	docs := []manifestDocument{
		manifestDoc("ToolValve", "weather_tool", map[string]any{"enabled": true}, nil),
		manifestDoc("FunctionValve", "fn_a", map[string]any{"level": float64(2), "enabled": false}, nil),
		manifestDoc("ToolValve", "same_tool", map[string]any{"enabled": true}, nil),
	}
	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
	if err != nil {
		t.Fatalf("build valve plan: %v; stderr=%s", err, errOut.String())
	}
	actions := map[string]planAction{}
	for _, action := range plan.Actions {
		actions[action.Action+":"+action.Kind+":"+action.Name] = action
	}
	if _, ok := actions["create:ToolValve:weather_tool"]; !ok {
		t.Fatalf("missing create action in %+v", plan.Actions)
	}
	update, ok := actions["update:FunctionValve:fn_a"]
	if !ok || len(update.Changes) != 1 || update.Changes[0].Field != "level" {
		t.Fatalf("function update action = %+v", update)
	}
	if _, ok := actions["unchanged:ToolValve:same_tool"]; !ok {
		t.Fatalf("missing unchanged action in %+v", plan.Actions)
	}
	for _, request := range requests {
		if strings.Contains(request, "/valves/user") {
			t.Fatalf("user-scoped valve endpoint was called: %v", requests)
		}
	}
}

func TestManifestAccessGrantSelectorsValidateAndResolve(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "selectors.json")
	writeManifest(t, valid, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{"command":"x"},"access_grants":[{"principal_type":"user","principal_email":"user@example.com","permission":"read"},{"principal_type":"user","principal_name":"User One","permission":"read"},{"principal_type":"group","principal_name":"SRE","permission":"write"},{"principal_type":"group","principal_ref":"group:ops","permission":"read"}]}`)
	docs, err := loadManifestDocuments(manifestOptions{files: []string{valid}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load selectors: %v", err)
	}

	userRequests := 0
	groupRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/users/":
			userRequests++
			if r.URL.Query().Get("query") != "" {
				t.Fatalf("unexpected filtered user inventory %s", r.URL)
			}
			_, _ = io.WriteString(w, `{"users":[{"id":"u-email","email":"user@example.com","name":"User Email"},{"id":"u-name","email":"one@example.com","name":"User One"}],"total":2}`)
		case "/api/v1/groups/":
			groupRequests++
			_, _ = io.WriteString(w, `[{"id":"g-sre","name":"SRE","description":"Example group"},{"id":"ops","name":"Ops"}]`)
		default:
			t.Fatalf("unexpected request %s", r.URL.String())
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	resolver := principalResolver{app: app, opts: globalOptions{}}
	if err := resolver.resolveDocuments(context.Background(), docs); err != nil {
		t.Fatalf("resolve selectors: %v; stderr=%s", err, errOut.String())
	}
	ids := map[string]bool{}
	for _, grant := range docs[0].AccessGrants {
		ids[grant.PrincipalID] = true
		if grant.PrincipalEmail != "" || grant.PrincipalName != "" || grant.PrincipalRef != "" {
			t.Fatalf("authoring fields were not cleared: %+v", grant)
		}
	}
	for _, want := range []string{"u-email", "u-name", "g-sre", "ops"} {
		if !ids[want] {
			t.Fatalf("missing resolved id %s in %+v", want, docs[0].AccessGrants)
		}
	}
	if userRequests != 1 || groupRequests != 1 {
		t.Fatalf("resolver requests users=%d groups=%d", userRequests, groupRequests)
	}

	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "multiple selectors", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{},"access_grants":[{"principal_type":"user","principal_id":"u1","principal_email":"u@example.com","permission":"read"}]}`, want: "only one principal selector"},
		{name: "group email", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{},"access_grants":[{"principal_type":"group","principal_email":"team@example.com","permission":"read"}]}`, want: "principal_email"},
		{name: "ref mismatch", body: `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"x"},"spec":{},"access_grants":[{"principal_type":"user","principal_ref":"group:SRE","permission":"read"}]}`, want: "does not match"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name+".json")
			writeManifest(t, path, tt.body)
			_, err := loadManifestDocuments(manifestOptions{files: []string{path}}, manifestHandlers())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestManifestPrincipalResolutionFailuresAndRawIDSkipLookups(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	writeManifest(t, missing, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"missing"},"spec":{},"access_grants":[{"principal_type":"user","principal_email":"missing@example.com","permission":"read"}]}`)
	ambiguous := filepath.Join(dir, "ambiguous.json")
	writeManifest(t, ambiguous, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"ambiguous"},"spec":{},"access_grants":[{"principal_type":"group","principal_name":"SRE","permission":"read"}]}`)
	raw := filepath.Join(dir, "raw.json")
	writeManifest(t, raw, `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"raw"},"spec":{},"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"},{"principal_type":"group","principal_id":"ops","permission":"write"}]}`)

	lookupRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/users/":
			lookupRequests++
			_, _ = io.WriteString(w, `{"users":[],"total":0}`)
		case "/api/v1/groups/":
			lookupRequests++
			_, _ = io.WriteString(w, `[{"id":"g1","name":"SRE","description":"Example group"},{"id":"g2","name":"SRE","description":"Example group"}]`)
		default:
			t.Fatalf("unexpected request %s", r.URL.String())
		}
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	missingDocs, err := loadManifestDocuments(manifestOptions{files: []string{missing}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load missing: %v", err)
	}
	resolver := principalResolver{app: app, opts: globalOptions{}}
	if err := resolver.resolveDocuments(context.Background(), missingDocs); err == nil || !strings.Contains(err.Error(), "could not be resolved") {
		t.Fatalf("missing error = %v; stderr=%s", err, errOut.String())
	}

	ambiguousDocs, err := loadManifestDocuments(manifestOptions{files: []string{ambiguous}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load ambiguous: %v", err)
	}
	resolver = principalResolver{app: app, opts: globalOptions{}}
	if err := resolver.resolveDocuments(context.Background(), ambiguousDocs); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous error = %v", err)
	}

	rawDocs, err := loadManifestDocuments(manifestOptions{files: []string{raw}}, manifestHandlers())
	if err != nil {
		t.Fatalf("load raw: %v", err)
	}
	before := lookupRequests
	resolver = principalResolver{app: app, opts: globalOptions{}}
	if err := resolver.resolveDocuments(context.Background(), rawDocs); err != nil {
		t.Fatalf("raw resolve: %v", err)
	}
	if lookupRequests != before {
		t.Fatalf("raw IDs triggered resolver lookups: before=%d after=%d", before, lookupRequests)
	}
}

func TestPlannerCreateUpdateGrantReplacementUnchangedDeleteAndJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/prompts/list":
			_, _ = io.WriteString(w, `{"items":[{"id":"p1","command":"same","name":"Same","content":"ok","access_grants":[{"id":"server","principal_type":"user","principal_id":"*","permission":"read"}]},{"id":"p2","command":"change","name":"Change","content":"old","access_grants":[]},{"id":"p3","command":"grant","name":"Grant","content":"ok","access_grants":[{"principal_type":"group","principal_id":"g1","permission":"read"}]},{"id":"p4","command":"remote-only","name":"Remote","content":"old"}],"total":4}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	docs := []manifestDocument{
		manifestDoc("Prompt", "new", map[string]any{"command": "new", "name": "New", "content": "ok"}, nil),
		manifestDoc("Prompt", "same", map[string]any{"command": "same", "content": "ok"}, []accessGrant{{PrincipalType: "user", PrincipalID: "*", Permission: "read"}}),
		manifestDoc("Prompt", "change", map[string]any{"command": "change", "content": "new"}, nil),
		manifestDoc("Prompt", "grant", map[string]any{"command": "grant", "content": "ok"}, []accessGrant{{PrincipalType: "group", PrincipalID: "g2", Permission: "write"}}),
	}
	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), []string{"Prompt"})
	if err != nil {
		t.Fatalf("build plan: %v; stderr=%s", err, errOut.String())
	}
	actions := map[string]bool{}
	for _, action := range plan.Actions {
		actions[action.Action+":"+action.Name] = true
	}
	for _, want := range []string{"create:new", "unchanged:same", "update:change", "replace-grants:grant", "delete:remote-only"} {
		if !actions[want] {
			t.Fatalf("missing action %s in %+v", want, plan.Actions)
		}
	}
	var out strings.Builder
	if err := writePlan(&out, plan, "json"); err != nil {
		t.Fatalf("write json: %v", err)
	}
	var decoded manifestPlan
	if err := json.Unmarshal([]byte(out.String()), &decoded); err != nil || len(decoded.Actions) == 0 {
		t.Fatalf("invalid json plan %q err=%v", out.String(), err)
	}
}

func TestModelManifestPlanningDiffsManagedFieldsAndPrunes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/all" || r.URL.RawQuery != "" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		_, _ = io.WriteString(w, `[{"id":"llama-ops","base_model_id":"llama3","name":"Llama Ops","meta":{"description":"old"},"params":{"temperature":0.2},"is_active":true,"user_id":"u1","created_at":1,"updated_at":2,"write_access":true,"access_grants":[]},{"id":"same","name":"Same","meta":{},"params":{},"is_active":true,"user_id":"u2","created_at":3,"updated_at":4,"write_access":false},{"id":"grant-model","name":"Grant Model","meta":{},"params":{},"is_active":true,"access_grants":[{"principal_type":"group","principal_id":"ops","permission":"read"}]},{"id":"remote-only","name":"Remote Only","meta":{},"params":{},"is_active":true}]`)
	}))
	defer server.Close()

	docs := []manifestDocument{
		manifestDoc("Model", "llama-ops", map[string]any{"id": "llama-ops", "base_model_id": "llama3", "name": "Llama Ops", "meta": map[string]any{"description": "new"}, "params": map[string]any{"temperature": 0.7}, "is_active": false}, nil),
		manifestDoc("Model", "same", map[string]any{"id": "same", "name": "Same", "meta": map[string]any{}, "params": map[string]any{}, "is_active": true}, nil),
		manifestDoc("Model", "grant-model", map[string]any{"id": "grant-model", "name": "Grant Model", "meta": map[string]any{}, "params": map[string]any{}, "is_active": true}, []accessGrant{{PrincipalType: "user", PrincipalID: "*", Permission: "read"}}),
	}
	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), []string{"Model"})
	if err != nil {
		t.Fatalf("build model plan: %v; stderr=%s", err, errOut.String())
	}

	actions := map[string]planAction{}
	for _, action := range plan.Actions {
		actions[action.Action+":"+action.Name] = action
	}
	update, ok := actions["update:llama-ops"]
	if !ok {
		t.Fatalf("missing update action in %+v", plan.Actions)
	}
	fields := map[string]bool{}
	for _, change := range update.Changes {
		fields[change.Field] = true
	}
	for _, want := range []string{"is_active", "meta", "params"} {
		if !fields[want] {
			t.Fatalf("missing field %s in %+v", want, update.Changes)
		}
	}
	for _, want := range []string{"unchanged:same", "replace-grants:grant-model", "delete:remote-only"} {
		if _, ok := actions[want]; !ok {
			t.Fatalf("missing action %s in %+v", want, plan.Actions)
		}
	}
}

func TestModelManifestDiffPreservesNonNullOptionalMetaDiff(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "model.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Model","metadata":{"name":"llama-ops"},"spec":{"id":"llama-ops","name":"Llama Ops","meta":{"description":"Company graph"},"params":{},"is_active":true}}`)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/all" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		_, _ = io.WriteString(w, `[{"id":"llama-ops","name":"Llama Ops","meta":{"description":"Company graph","capabilities":{"vision":true},"knowledge":[],"profile_image_url":null},"params":{},"is_active":true}]`)
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", manifest, "--output", "json"}); code != 0 {
		t.Fatalf("diff code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"action": "update"`) || !strings.Contains(out.String(), `"field": "meta"`) || !strings.Contains(out.String(), "vision") || !strings.Contains(out.String(), "knowledge") {
		t.Fatalf("diff output=%q", out.String())
	}
}

func TestFunctionManifestPlanFetchesExistingFunctionBeforeCompare(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "function.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Function","metadata":{"name":"fn_a"},"spec":{"id":"fn_a","name":"Fn","content":"print(1)"}}`)

	detailReads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/functions/list":
			_, _ = io.WriteString(w, `[{"id":"fn_a","name":"Fn"}]`)
		case "/api/v1/functions/id/fn_a":
			detailReads++
			_, _ = io.WriteString(w, `{"id":"fn_a","name":"Fn","content":"print(1)"}`)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", manifest}); code != 0 {
		t.Fatalf("diff code=%d stderr=%q", code, errOut.String())
	}
	if detailReads != 1 {
		t.Fatalf("Function detail reads = %d, want 1", detailReads)
	}
	if !strings.Contains(out.String(), "UNCHANGED Function/fn_a") {
		t.Fatalf("diff output=%q", out.String())
	}
}

func TestFunctionManifestSpecsForCompareIgnoresServerManifestMetadataWhenDesiredMetaIsOmitted(t *testing.T) {
	desired := map[string]any{"id": "fn_a", "name": "Fn", "content": "print(1)"}
	current := map[string]any{
		"id":      "fn_a",
		"name":    "Fn",
		"content": "print(1)",
		"meta": map[string]any{
			"description": "Server metadata",
			"manifest":    map[string]any{"title": "Parsed frontmatter"},
		},
	}

	normalizedCurrent := functionSpecForCompare(desired, current, "Function")
	currentMeta, ok := normalizedCurrent["meta"].(map[string]any)
	if !ok {
		t.Fatalf("current meta = %#v, want map", normalizedCurrent["meta"])
	}
	if _, exists := currentMeta["manifest"]; exists {
		t.Fatalf("current meta = %#v, want unmanaged manifest removed", currentMeta)
	}
	if got := currentMeta["description"]; got != "Server metadata" {
		t.Fatalf("current meta description = %#v, want preserved", got)
	}
}

func TestFunctionManifestPlanComparesManagedManifestMetadata(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "function.json")
	writeManifest(t, manifest, `{"apiVersion":"oictl.openwebui/v1","kind":"Function","metadata":{"name":"fn_a"},"spec":{"id":"fn_a","name":"Fn","content":"print(1)","meta":{"description":"Managed","manifest":{"title":"Desired frontmatter"}}}}`)

	function := `{"id":"fn_a","name":"Fn","content":"print(1)","meta":{"description":"Managed","manifest":{"title":"Current frontmatter"}}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/functions/list":
			_, _ = io.WriteString(w, "["+function+"]")
		case "/api/v1/functions/id/fn_a":
			_, _ = io.WriteString(w, function)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk"})
	if code := app.Run(context.Background(), []string{"manifests", "diff", "--file", manifest}); code != 0 {
		t.Fatalf("diff code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "UPDATE Function/fn_a") || !strings.Contains(out.String(), "fields=meta") {
		t.Fatalf("diff output=%q", out.String())
	}
}

func TestManifestChannelCanonicalCreateCollision(t *testing.T) {
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]any{}) })
	docs := []manifestDocument{{Kind: "Channel", Metadata: manifestMetadata{Name: "ops-room"}, Spec: map[string]any{"name": "Ops Room"}}, {Kind: "Channel", Metadata: manifestMetadata{Name: "other-key"}, Spec: map[string]any{"name": "ops room"}}}
	if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil {
		t.Fatal("two creates for the same canonical channel accepted")
	}
}

func TestManifestExactTargetPrunesOnlyUnresolvedIDs(t *testing.T) {
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []any{map[string]any{"id": "a", "name": "b"}, map[string]any{"id": "b", "name": "other"}},
			"total": 2,
		})
	})
	docs := []manifestDocument{{Kind: "Knowledge", Metadata: manifestMetadata{Name: "b"}, Spec: map[string]any{}}}
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), []string{"Knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	deleted := []string{}
	for _, action := range plan.Actions {
		if action.Action == "delete" {
			deleted = append(deleted, action.ID)
		}
	}
	if !jsonEqual(deleted, []string{"a"}) {
		t.Fatalf("prune confused IDs and aliases: %+v", plan.Actions)
	}
}

func TestManifestDuplicateTargetsAcrossDependencyPhases(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir+"/a.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"uuid"},"spec":{"content":"changed"}}`)
	writeManifest(t, dir+"/b.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Prompt","metadata":{"name":"Display"},"spec":{"content":"changed"},"access_grants":[{"principal_type":"group","principal_name":"new-group","permission":"read"}]}`)
	writeManifest(t, dir+"/g.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"new-group"},"spec":{"name":"new-group","description":"Example group"}}`)
	remote := map[string]any{"id": "uuid", "command": "slash", "name": "Display", "content": "old"}
	groups := []any{}
	mutations := 0
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			mutations++
			var form map[string]any
			_ = json.NewDecoder(r.Body).Decode(&form)
			if r.URL.Path == "/api/v1/groups/create" {
				form["id"] = "group-uuid"
				groups = append(groups, form)
				_ = json.NewEncoder(w).Encode(form)
				return
			}
			for k, v := range form {
				remote[k] = v
			}
		}
		switch r.URL.Path {
		case "/api/v1/prompts/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{remote}, "total": 1})
		case "/api/v1/groups/":
			_ = json.NewEncoder(w).Encode(groups)
		default:
			if strings.HasPrefix(r.URL.Path, "/api/v1/groups/") && len(groups) > 0 {
				_ = json.NewEncoder(w).Encode(groups[0])
			} else {
				_ = json.NewEncoder(w).Encode(remote)
			}
		}
	})
	code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir})
	if code == 0 || mutations != 0 {
		t.Fatalf("duplicate target crossed phase boundary: code=%d mutations=%d", code, mutations)
	}
}

func TestManifestMissingCreateContentPreflight(t *testing.T) {
	for _, kind := range []string{"Tool", "Function", "Prompt"} {
		for _, dependency := range []string{"none", "group", "valve"} {
			if dependency == "valve" && kind == "Prompt" {
				continue
			}
			for _, dryRun := range []bool{true, false} {
				t.Run(kind+"/"+dependency+"/dry-run="+stringValue(dryRun), func(t *testing.T) {
					dir := t.TempDir()
					writeManifest(t, dir+"/a.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"earlier"},"spec":{"name":"earlier"}}`)
					spec := map[string]any{"name": "sample"}
					if kind == "Prompt" {
						spec["command"] = "sample"
					} else {
						spec["id"] = "sample"
						spec["meta"] = map[string]any{}
					}
					doc := manifestDocument{APIVersion: manifestAPIVersion, Kind: kind, Metadata: manifestMetadata{Name: "sample"}, Spec: spec}
					if dependency == "group" {
						writeManifest(t, dir+"/g.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Group","metadata":{"name":"new-group"},"spec":{"name":"new-group","description":"Example group"}}`)
						grant := []accessGrant{{PrincipalType: "group", PrincipalName: "new-group", Permission: "read"}}
						if kind == "Function" {
							// Functions do not support grants; defer a companion Channel.
							writeManifest(t, dir+"/b.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"later"},"spec":{"name":"later"},"access_grants":[{"principal_type":"group","principal_name":"new-group","permission":"read"}]}`)
						} else {
							doc.AccessGrants = grant
						}
					}
					if dependency == "valve" {
						writeManifest(t, dir+"/v.json", `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`Valve","metadata":{"name":"sample"},"spec":{}}`)
					}
					body, err := json.Marshal(doc)
					if err != nil {
						t.Fatal(err)
					}
					writeManifest(t, dir+"/z.json", string(body))
					mutations := 0
					stored := map[string]map[string]any{}
					app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
						if r.Method != http.MethodGet {
							mutations++
							var form map[string]any
							_ = json.NewDecoder(r.Body).Decode(&form)
							switch r.URL.Path {
							case "/api/v1/channels/create":
								form["id"] = "channel-uuid"
								stored["channels"] = form
							case "/api/v1/groups/create":
								form["id"] = "group-uuid"
								stored["groups"] = form
							default:
								t.Errorf("unexpected mutation: %s %s", r.Method, r.URL.Path)
							}
							_ = json.NewEncoder(w).Encode(form)
							return
						}
						switch r.URL.Path {
						case "/api/v1/channels/list", "/api/v1/groups/", "/api/v1/tools/list", "/api/v1/functions/list":
							items := []any{}
							if item := stored[strings.Split(r.URL.Path, "/")[3]]; item != nil {
								items = append(items, item)
							}
							_ = json.NewEncoder(w).Encode(items)
						case "/api/v1/prompts/list":
							items := []any{}
							if item := stored["prompts"]; item != nil {
								items = append(items, item)
							}
							_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "total": len(items)})
						case "/api/v1/channels/channel-uuid":
							_ = json.NewEncoder(w).Encode(stored["channels"])
						case "/api/v1/groups/id/group-uuid":
							_ = json.NewEncoder(w).Encode(stored["groups"])
						case "/api/v1/tools/id/sample/valves", "/api/v1/functions/id/sample/valves":
							_, _ = w.Write([]byte("null"))
						default:
							t.Errorf("unexpected read: %s", r.URL.Path)
							http.NotFound(w, r)
						}
					})
					args := []string{"manifests", "apply", "--directory", dir}
					if dryRun {
						args = append(args, "--dry-run")
					}
					code := app.Run(context.Background(), args)
					if code == 0 || mutations != 0 {
						t.Fatalf("missing create content escaped whole-plan preflight: code=%d mutations=%d", code, mutations)
					}
					// Dry-run does not resolve same-set groups that do not yet exist.
					if !(dryRun && dependency == "group") && !strings.Contains(stringValue(app.err), "spec.content") {
						t.Fatalf("expected content validation error, got %v", app.err)
					}
				})
			}
		}
	}
}

func TestManifestIdentityResolution(t *testing.T) {
	for _, tc := range []struct {
		name, ref string
		objects   []map[string]any
		want      string
		bad       bool
	}{
		{"exact ID wins", "b", []map[string]any{{"id": "a", "name": "b"}, {"id": "b", "name": "other"}}, "b", false},
		{"ambiguous aliases", "same", []map[string]any{{"id": "a", "name": "same"}, {"id": "b", "name": "same"}}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"items": tc.objects, "total": len(tc.objects)})
			})
			got, err := manifestHandlers()["Knowledge"].Lookup(context.Background(), app, globalOptions{}, manifestDocument{Kind: "Knowledge", Metadata: manifestMetadata{Name: tc.ref}})
			if tc.bad {
				if err == nil {
					t.Fatalf("ambiguous target accepted: %+v", got)
				}
				return
			}
			if err != nil || got == nil || got.ID != tc.want {
				t.Fatalf("got=%+v err=%v", got, err)
			}
		})
	}
	t.Run("duplicate resolved manifests", func(t *testing.T) {
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"id": "uuid", "name": "Alias"}}, "total": 1})
		})
		docs := []manifestDocument{{Kind: "Knowledge", Metadata: manifestMetadata{Name: "uuid"}}, {Kind: "Knowledge", Metadata: manifestMetadata{Name: "Alias"}}}
		if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil {
			t.Fatal("duplicate resolved target accepted")
		}
	})
}

func TestManifestAliasPruningAndConflictGuard(t *testing.T) {
	remote := map[string]any{"id": "uuid", "command": "slash", "name": "Display", "content": "old"}
	mutations := 0
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			mutations++
			if r.Method == http.MethodDelete {
				t.Error("declared prompt deleted")
			}
			_ = json.NewDecoder(r.Body).Decode(&remote)
			remote["id"] = "uuid"
		}
		if r.URL.Path == "/api/v1/prompts/list" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{remote}, "total": 1})
		} else {
			_ = json.NewEncoder(w).Encode(remote)
		}
	})
	docs := []manifestDocument{{Kind: "Prompt", Metadata: manifestMetadata{Name: "Display"}, Spec: map[string]any{"command": "slash", "content": "new"}}}
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), []string{"Prompt"})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range plan.Actions {
		if action.Action == "delete" {
			t.Fatalf("declared target pruned: %+v", plan.Actions)
		}
	}
	if err := executeManifestPlan(context.Background(), app, globalOptions{}, plan, "sync"); err != nil {
		t.Fatal(err)
	}
	if mutations != 1 {
		t.Fatalf("mutations=%d", mutations)
	}
	current := resourceState{ID: "uuid"}
	conflict := manifestPlan{Actions: []planAction{{Action: "unchanged", Kind: "Prompt", ID: "uuid", Current: &current}, {Action: "delete", Kind: "Prompt", ID: "uuid", Current: &current, Handler: manifestHandlers()["Prompt"]}}}
	if err := executeManifestPlan(context.Background(), app, globalOptions{}, conflict, "sync"); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("conflicting plan accepted: %v", err)
	}
}

func TestManifestCanonicalValveDependencies(t *testing.T) {
	for _, kind := range []string{"Tool", "Function"} {
		t.Run(kind+"/canonical lowercase converges", func(t *testing.T) {
			dir := t.TempDir()
			writeManifest(t, dir+"/o.json", `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`","metadata":{"name":"ops_filter"},"spec":{"id":"ops_filter","name":"Owner","content":"source","meta":{}}}`)
			writeManifest(t, dir+"/v.json", `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`Valve","metadata":{"name":"ops_filter"},"spec":{"enabled":true}}`)
			resource := strings.ToLower(kind) + "s"
			var remote map[string]any
			var valves map[string]any
			mutations, wrongIDs := 0, 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				prefix := "/api/v1/" + resource
				if strings.HasSuffix(r.URL.Path, "/list") {
					items := []any{}
					if remote != nil {
						items = append(items, remote)
					}
					_ = json.NewEncoder(w).Encode(items)
					return
				}
				if r.URL.Path == prefix+"/create" {
					mutations++
					_ = json.NewDecoder(r.Body).Decode(&remote)
					remote["is_active"] = false
					remote["is_global"] = false
				} else if strings.Contains(r.URL.Path, "/id/") {
					if !strings.HasPrefix(r.URL.Path, prefix+"/id/ops_filter") {
						wrongIDs++
						http.NotFound(w, r)
						return
					}
					if strings.Contains(r.URL.Path, "/valves") {
						if remote == nil {
							http.NotFound(w, r)
							return
						}
						if r.Method == http.MethodPost {
							mutations++
							_ = json.NewDecoder(r.Body).Decode(&valves)
						}
						_ = json.NewEncoder(w).Encode(valves)
						return
					}
				}
				_ = json.NewEncoder(w).Encode(remote)
			})
			args := []string{"manifests", "apply", "--directory", dir}
			for i := 0; i < 2; i++ {
				if code := app.Run(context.Background(), args); code != 0 {
					t.Fatalf("code=%d mutations=%d wrongIDs=%d error=%v", code, mutations, wrongIDs, app.err)
				}
			}
			if mutations != 2 || wrongIDs != 0 || valves["enabled"] != true {
				t.Fatalf("dependencies do not converge: mutations=%d wrongIDs=%d valves=%v", mutations, wrongIDs, valves)
			}
		})

		t.Run(kind+"/uppercase ID rejected before HTTP", func(t *testing.T) {
			for _, tc := range []struct {
				name string
				body string
			}{
				{"owner spec.id", `{"apiVersion":"oictl.openwebui/v1","kind":"` + kind + `","metadata":{"name":"owner"},"spec":{"id":"OpsFilter","name":"Owner","content":"source"}}`},
				{"owner metadata.name", `{"apiVersion":"oictl.openwebui/v1","kind":"` + kind + `","metadata":{"name":"OpsFilter"},"spec":{"name":"Owner","content":"source"}}`},
				{"valve metadata.name", `{"apiVersion":"oictl.openwebui/v1","kind":"` + kind + `Valve","metadata":{"name":"OpsFilter"},"spec":{"enabled":true}}`},
			} {
				t.Run(tc.name, func(t *testing.T) {
					dir := t.TempDir()
					writeManifest(t, dir+"/doc.json", tc.body)
					requests := 0
					app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
						requests++
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					})
					if code := app.Run(context.Background(), []string{"manifests", "diff", "--directory", dir}); code == 0 || requests != 0 || !strings.Contains(stringValue(app.err), "must be lowercase") {
						t.Fatalf("uppercase ID accepted: code=%d requests=%d err=%v", code, requests, app.err)
					}
				})
			}
		})
	}
}

func TestManifestOwnerExactIDPrecedence(t *testing.T) {
	for _, kind := range []string{"Tool", "Function"} {
		t.Run(kind, func(t *testing.T) {
			exact := map[string]any{"id": "exact", "name": "Exact", "content": "source", "meta": map[string]any{}}
			other := map[string]any{"id": "other", "name": "Other", "content": "source", "meta": map[string]any{}}
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/list") {
					_ = json.NewEncoder(w).Encode([]any{other, exact})
					return
				}
				if strings.Contains(r.URL.Path, "/id/exact") {
					_ = json.NewEncoder(w).Encode(exact)
				} else {
					_ = json.NewEncoder(w).Encode(other)
				}
			})
			state, err := manifestHandlers()[kind].Lookup(context.Background(), app, globalOptions{}, manifestDocument{Kind: kind, Metadata: manifestMetadata{Name: "exact"}, Spec: map[string]any{"id": "other"}})
			if err != nil || state == nil || state.ID != "exact" {
				t.Fatalf("metadata exact ID lost precedence: state=%+v err=%v", state, err)
			}
		})
	}
}

func TestManifestCanonicalValveCollisionPreflight(t *testing.T) {
	for _, kind := range []string{"Tool", "Function"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			writeManifest(t, dir+"/a.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"earlier"},"spec":{"name":"earlier"}}`)
			writeManifest(t, dir+"/o.json", `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`","metadata":{"name":"opsfilter"},"spec":{"content":"source"}}`)
			writeManifest(t, dir+"/v1.json", `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`Valve","metadata":{"name":"opsfilter"},"spec":{"enabled":true}}`)
			writeManifest(t, dir+"/v2.json", `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`Valve","metadata":{"name":"opsfilter"},"spec":{"enabled":false}}`)
			mutations := 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					mutations++
					http.Error(w, "unexpected mutation", 400)
					return
				}
				_ = json.NewEncoder(w).Encode([]any{})
			})
			if code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir}); code == 0 || mutations != 0 || !strings.Contains(stringValue(app.err), "duplicate manifest identity") {
				t.Fatalf("collision escaped preflight: code=%d mutations=%d error=%v", code, mutations, app.err)
			}
		})
	}
}

func TestManifestCanonicalOwnerCollision(t *testing.T) {
	for _, kind := range []string{"Tool", "Function"} {
		t.Run(kind, func(t *testing.T) {
			mutations := 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					mutations++
				}
				_ = json.NewEncoder(w).Encode([]any{})
			})
			docs := []manifestDocument{{Kind: kind, Metadata: manifestMetadata{Name: "first"}, Spec: map[string]any{"id": "opsfilter", "content": "source"}}, {Kind: kind, Metadata: manifestMetadata{Name: "second"}, Spec: map[string]any{"id": "opsfilter", "content": "source"}}}
			_, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
			if err == nil || mutations != 0 {
				t.Fatalf("canonical collision accepted: err=%v mutations=%d", err, mutations)
			}
		})
	}
}

func TestManifestMissingDescriptionWholePlan(t *testing.T) {
	for _, kind := range []string{"Group", "Knowledge"} {
		for _, deferred := range []bool{false, true} {
			t.Run(kind+"/deferred="+stringValue(deferred), func(t *testing.T) {
				dir := t.TempDir()
				writeManifest(t, dir+"/a.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Channel","metadata":{"name":"earlier"},"spec":{"name":"earlier"}}`)
				writeManifest(t, dir+"/z.json", `{"apiVersion":"oictl.openwebui/v1","kind":"`+kind+`","metadata":{"name":"invalid"},"spec":{"name":"Invalid"}}`)
				if deferred {
					writeManifest(t, dir+"/t.json", `{"apiVersion":"oictl.openwebui/v1","kind":"Tool","metadata":{"name":"owner"},"spec":{"content":"class Tools: pass"}}`)
					writeManifest(t, dir+"/v.json", `{"apiVersion":"oictl.openwebui/v1","kind":"ToolValve","metadata":{"name":"owner"},"spec":{}}`)
				}
				mutations := 0
				app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet {
						mutations++
						http.Error(w, "missing description", 422)
						return
					}
					if r.URL.Path == "/api/v1/knowledge/" {
						_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "total": 0})
						return
					}
					_ = json.NewEncoder(w).Encode([]any{})
				})
				code := app.Run(context.Background(), []string{"manifests", "apply", "--directory", dir})
				if code == 0 || mutations != 0 || !strings.Contains(stringValue(app.err), "spec.description") {
					t.Fatalf("code=%d mutations=%d error=%v", code, mutations, app.err)
				}
			})
		}
	}
}

// Only schema defaults or unmanaged source-derived keys are ignored;
// extras and explicitly declared values drift.
func TestManifestMetadataDefaultsConverge(t *testing.T) {
	for _, kind := range []string{"Model", "Tool", "Function"} {
		t.Run(kind, func(t *testing.T) {
			meta := map[string]any{"description": nil}
			switch kind {
			case "Model":
				for _, k := range []string{"profile_image_url", "background_image_url", "i18n", "capabilities", "knowledge", "voice", "voice_avatar"} {
					meta[k] = nil
				}
			case "Tool":
				meta["i18n"] = nil
				meta["has_user_valves"] = false
				meta["manifest"] = map[string]any{"title": "generated from source"}
			case "Function":
				meta["toggle"] = false
				meta["manifest"] = map[string]any{"title": "generated from source"}
			}
			remote := map[string]any{"id": "sample", "name": "Sample", "content": "source", "meta": meta, "params": map[string]any{}, "base_model_id": "upstream", "is_active": true, "is_global": false}
			mutations := 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					mutations++
				}
				if strings.HasSuffix(r.URL.Path, "/all") || strings.HasSuffix(r.URL.Path, "/list") {
					_ = json.NewEncoder(w).Encode([]any{remote})
				} else {
					_ = json.NewEncoder(w).Encode(remote)
				}
			})
			spec := map[string]any{"name": "Sample", "content": "source", "meta": map[string]any{}}
			if kind == "Model" {
				spec = map[string]any{"id": "sample", "name": "Sample", "base_model_id": "upstream", "meta": map[string]any{}, "params": map[string]any{}}
			}
			doc := manifestDocument{Kind: kind, Metadata: manifestMetadata{Name: "sample"}, Spec: spec}
			for i := 0; i < 2; i++ {
				applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
			}
			if mutations != 0 {
				t.Fatalf("defaults cause updates=%d meta=%v", mutations, meta)
			}
		})
	}
}

func TestManifestMetadataManagedValuesRemainVisible(t *testing.T) {
	for _, kind := range []string{"Model", "Tool", "Function"} {
		t.Run(kind, func(t *testing.T) {
			key := "i18n"
			value := any(map[string]any{"en": "Declared"})
			if kind == "Function" {
				key = "toggle"
				value = true
			}
			desired := map[string]any{"meta": map[string]any{key: value}}
			current := map[string]any{"meta": map[string]any{key: nil}}
			var changes []fieldChange
			if kind == "Model" {
				changes = diffSpec(normalizeModelSpecForCompare(desired), normalizeModelSpecForCompare(current))
			} else {
				changes = diffSpec(desired, functionSpecForCompare(desired, current, kind))
			}
			if len(changes) == 0 {
				t.Fatal("explicit metadata value stripped")
			}
			current = map[string]any{"meta": map[string]any{"extra": "retain"}}
			desired = map[string]any{"meta": map[string]any{}}
			if kind == "Model" {
				changes = diffSpec(normalizeModelSpecForCompare(desired), normalizeModelSpecForCompare(current))
			} else {
				changes = diffSpec(desired, functionSpecForCompare(desired, current, kind))
			}
			if len(changes) == 0 {
				t.Fatal("real extra metadata stripped")
			}
			if kind == "Tool" {
				desired = map[string]any{"meta": map[string]any{}}
				current = map[string]any{"meta": map[string]any{"toggle": true}}
				if len(diffSpec(desired, functionSpecForCompare(desired, current, kind))) == 0 {
					t.Fatal("Tool's real toggle metadata stripped as Function-derived state")
				}
			}
		})
	}
}

func TestManifestSkillSummaryHydration(t *testing.T) {
	for _, selector := range []string{"skill-id", "Display"} {
		t.Run(selector, func(t *testing.T) {
			remote := map[string]any{"id": "skill-id", "name": "Display", "description": "Keep", "content": "source", "meta": map[string]any{}, "is_active": false}
			mutations, details := 0, 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					mutations++
					var form map[string]any
					_ = json.NewDecoder(r.Body).Decode(&form)
					for k, v := range form {
						remote[k] = v
					}
				}
				if strings.HasSuffix(r.URL.Path, "/list") {
					summary := copySpec(remote)
					delete(summary, "content")
					_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{summary}, "total": 1})
				} else {
					details++
					_ = json.NewEncoder(w).Encode(remote)
				}
			})
			doc := manifestDocument{Kind: "Skill", Metadata: manifestMetadata{Name: selector}, Spec: map[string]any{"content": "source"}}
			applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
			applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
			if mutations != 0 || details != 2 {
				t.Fatalf("false source drift: mutations=%d details=%d", mutations, details)
			}
			doc.Spec = map[string]any{"name": "Renamed"}
			applyManifestTestPlan(t, app, []manifestDocument{doc}, nil)
			if remote["content"] != "source" || remote["is_active"] != false || remote["description"] != "Keep" {
				t.Fatalf("partial Skill lost fields: %v", remote)
			}
		})
	}
}

func TestManifestTerminalIDChangeRejectedBeforeMutation(t *testing.T) {
	mutations := 0
	remote := map[string]any{"id": "term", "name": "Old"}
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			mutations++
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ENABLE_TERMINAL_SERVER": true, "TERMINAL_SERVER_CONNECTIONS": []any{remote}})
	})
	docs := []manifestDocument{{Kind: "TerminalServerConnection", Metadata: manifestMetadata{Name: "term"}, Spec: map[string]any{"id": "different"}}}
	_, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil)
	if err == nil || mutations != 0 {
		t.Fatalf("mutable ID accepted: err=%v mutations=%d", err, mutations)
	}
}

func TestBuildManifestPlanPrunesAllScopesInCanonicalOrder(t *testing.T) {
	pruneKinds, err := syncScopeKinds("sync", "all")
	if err != nil {
		t.Fatalf("syncScopeKinds(all): %v", err)
	}
	app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/knowledge/":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"id": "kb-1", "name": "kb-1"}}, "total": 1})
		case "/api/v1/models/all":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "m-1", "name": "m-1", "meta": map[string]any{}, "params": map[string]any{}}})
		case "/api/v1/prompts/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"id": "p-1", "command": "p-1", "name": "p-1", "content": "x"}}, "total": 1})
		case "/api/v1/tools/list":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "t-1", "name": "t-1"}})
		case "/api/v1/skills/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"id": "s-1", "name": "s-1"}}, "total": 1})
		case "/api/v1/functions/list":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "f-1", "name": "f-1"}})
		case "/api/v1/groups/":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "g-1", "name": "g-1"}})
		case "/api/v1/channels/list":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "c-1", "name": "c-1"}})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	plan, err := buildManifestPlan(context.Background(), app, globalOptions{}, nil, manifestHandlers(), pruneKinds)
	if err != nil {
		t.Fatalf("buildManifestPlan: %v", err)
	}
	gotKinds := make([]string, 0, len(plan.Actions))
	for _, action := range plan.Actions {
		if action.Action != "delete" {
			t.Fatalf("unexpected action: %+v", action)
		}
		gotKinds = append(gotKinds, action.Kind)
	}
	wantKinds := []string{"Channel", "Function", "Group", "Knowledge", "Model", "Prompt", "Skill", "Tool"}
	if !jsonEqual(gotKinds, wantKinds) {
		t.Fatalf("prune delete order = %v, want %v", gotKinds, wantKinds)
	}
}

func TestManifestPlanningFailsClosedOnMalformedServerAccessGrants(t *testing.T) {
	t.Run("endpoint handler non-array grants", func(t *testing.T) {
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"items":[{"id":"p1","command":"p1","name":"P1","content":"ok","access_grants":"bad"}],"total":1}`)
		})
		docs := []manifestDocument{manifestDoc("Prompt", "p1", map[string]any{"command": "p1", "name": "P1", "content": "ok"}, nil)}
		if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil || !strings.Contains(err.Error(), "access_grants") {
			t.Fatalf("err = %v, want access_grants decode error", err)
		}
	})

	t.Run("endpoint handler empty grant object", func(t *testing.T) {
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"items":[{"id":"p1","command":"p1","name":"P1","content":"ok","access_grants":[{}]}],"total":1}`)
		})
		docs := []manifestDocument{manifestDoc("Prompt", "p1", map[string]any{"command": "p1", "name": "P1", "content": "ok"}, nil)}
		if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil || !strings.Contains(err.Error(), "access_grants") {
			t.Fatalf("err = %v, want access_grants decode error", err)
		}
	})

	t.Run("endpoint handler local selector in server grant", func(t *testing.T) {
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"items":[{"id":"p1","command":"p1","name":"P1","content":"ok","access_grants":[{"principal_type":"group","principal_name":"Ops","permission":"read"}]}],"total":1}`)
		})
		docs := []manifestDocument{manifestDoc("Prompt", "p1", map[string]any{"command": "p1", "name": "P1", "content": "ok"}, nil)}
		if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil || !strings.Contains(err.Error(), "local selector") {
			t.Fatalf("err = %v, want local selector error", err)
		}
	})

	t.Run("model handler null grant element", func(t *testing.T) {
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `[{"id":"m1","name":"M1","meta":{},"params":{},"access_grants":[null]}]`)
		})
		docs := []manifestDocument{manifestDoc("Model", "m1", map[string]any{"id": "m1", "name": "M1", "meta": map[string]any{}, "params": map[string]any{}}, nil)}
		if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil || !strings.Contains(err.Error(), "access_grants") {
			t.Fatalf("err = %v, want access_grants decode error", err)
		}
	})

	t.Run("terminal server handler non-object config", func(t *testing.T) {
		app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"term","name":"term","url":"https://terminal.example.com","config":"bad"}]}`)
		})
		docs := []manifestDocument{manifestDoc("TerminalServerConnection", "term", map[string]any{"url": "https://terminal.example.com"}, nil)}
		if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil || !strings.Contains(err.Error(), "config is not an object") {
			t.Fatalf("err = %v, want config error", err)
		}
	})
}

func TestManifestCreateRequiresExplicitNativeSpecFields(t *testing.T) {
	cases := []struct {
		name    string
		kind    string
		spec    map[string]any
		wantErr string
	}{
		{"Channel missing name", "Channel", map[string]any{"description": "d"}, "Channel spec.name"},
		{"Function missing id", "Function", map[string]any{"name": "Fn", "content": "x", "meta": map[string]any{}}, "Function spec.id"},
		{"Function missing name", "Function", map[string]any{"id": "fn_a", "content": "x", "meta": map[string]any{}}, "Function spec.name"},
		{"Function missing content", "Function", map[string]any{"id": "fn_a", "name": "Fn", "meta": map[string]any{}}, "Function spec.content"},
		{"Function missing meta", "Function", map[string]any{"id": "fn_a", "name": "Fn", "content": "x"}, "Function spec.meta"},
		{"Group missing name", "Group", map[string]any{"description": "d"}, "Group spec.name"},
		{"Group missing description", "Group", map[string]any{"name": "Team"}, "Group spec.description"},
		{"Knowledge missing name", "Knowledge", map[string]any{"description": "d"}, "Knowledge spec.name"},
		{"Knowledge missing description", "Knowledge", map[string]any{"name": "KB"}, "Knowledge spec.description"},
		{"Prompt missing command", "Prompt", map[string]any{"name": "P", "content": "x"}, "Prompt spec.command"},
		{"Prompt missing name", "Prompt", map[string]any{"command": "p", "content": "x"}, "Prompt spec.name"},
		{"Prompt missing content", "Prompt", map[string]any{"command": "p", "name": "P"}, "Prompt spec.content"},
		{"Skill missing id", "Skill", map[string]any{"name": "Skill"}, "Skill spec.id"},
		{"Skill missing name", "Skill", map[string]any{"id": "skill-a"}, "Skill spec.name"},
		{"Terminal missing id", "TerminalServerConnection", map[string]any{"url": "https://terminal.example.com"}, "TerminalServerConnection spec.id"},
		{"Terminal missing url", "TerminalServerConnection", map[string]any{"id": "target"}, "TerminalServerConnection spec.url"},
		{"Terminal mismatched id", "TerminalServerConnection", map[string]any{"id": "other", "url": "https://terminal.example.com"}, "identity is inconsistent"},
		{"Tool missing id", "Tool", map[string]any{"name": "Tool", "content": "x", "meta": map[string]any{}}, "Tool spec.id"},
		{"Tool missing name", "Tool", map[string]any{"id": "tool_a", "content": "x", "meta": map[string]any{}}, "Tool spec.name"},
		{"Tool missing content", "Tool", map[string]any{"id": "tool_a", "name": "Tool", "meta": map[string]any{}}, "Tool spec.content"},
		{"Tool missing meta", "Tool", map[string]any{"id": "tool_a", "name": "Tool", "content": "x"}, "Tool spec.meta"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutations := 0
			app := manifestRegressionApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					mutations++
					t.Errorf("unexpected mutation %s %s", r.Method, r.URL.Path)
				}
				switch r.URL.Path {
				case "/api/v1/knowledge/", "/api/v1/prompts/list", "/api/v1/skills/list":
					_, _ = io.WriteString(w, `{"items":[],"total":0}`)
				case "/api/v1/configs/terminal_servers":
					_, _ = io.WriteString(w, `{"TERMINAL_SERVER_CONNECTIONS":[]}`)
				default:
					_, _ = io.WriteString(w, `[]`)
				}
			})
			docs := []manifestDocument{manifestDoc(tc.kind, "target", tc.spec, nil)}
			if _, err := buildManifestPlan(context.Background(), app, globalOptions{}, docs, manifestHandlers(), nil); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if mutations != 0 {
				t.Fatalf("mutations = %d, want 0", mutations)
			}
		})
	}
}
