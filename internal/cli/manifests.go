package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const manifestAPIVersion = "oictl.openwebui/v1"

type manifestMetadata struct {
	Name string `json:"name" yaml:"name"`
}

type accessGrant struct {
	PrincipalType  string `json:"principal_type" yaml:"principal_type"`
	PrincipalID    string `json:"principal_id" yaml:"principal_id"`
	PrincipalRef   string `json:"principal_ref,omitempty" yaml:"principal_ref,omitempty"`
	PrincipalEmail string `json:"principal_email,omitempty" yaml:"principal_email,omitempty"`
	PrincipalName  string `json:"principal_name,omitempty" yaml:"principal_name,omitempty"`
	Permission     string `json:"permission" yaml:"permission"`
}

func (g accessGrant) withPrincipalID(id string) accessGrant {
	return accessGrant{PrincipalType: g.PrincipalType, PrincipalID: id, Permission: g.Permission}
}

type principalUser struct {
	ID    string
	Email string
	Name  string
}

type principalGroup struct {
	ID   string
	Name string
}

type principalResolver struct {
	app        *App
	opts       globalOptions
	userCache  []principalUser
	groupCache []principalGroup
}

type manifestDocument struct {
	Source       string           `json:"-" yaml:"-"`
	APIVersion   string           `json:"apiVersion" yaml:"apiVersion"`
	Kind         string           `json:"kind" yaml:"kind"`
	Metadata     manifestMetadata `json:"metadata" yaml:"metadata"`
	Spec         map[string]any   `json:"spec" yaml:"spec"`
	AccessGrants []accessGrant    `json:"access_grants,omitempty" yaml:"access_grants,omitempty"`
}

type manifestOptions struct {
	files       []string
	directories []string
	output      string
	dryRun      bool
	scope       string
	yes         bool
}

type resourceState struct {
	Name         string
	ID           string
	Spec         map[string]any
	AccessGrants []accessGrant
}

type resourceHandler interface {
	Lookup(context.Context, *App, globalOptions, manifestDocument) (*resourceState, error)
	Create(context.Context, *App, globalOptions, manifestDocument) (*resourceState, error)
	Update(context.Context, *App, globalOptions, resourceState, manifestDocument) (*resourceState, error)
}

type syncResourceHandler interface {
	resourceHandler
	List(context.Context, *App, globalOptions) ([]resourceState, error)
	Delete(context.Context, *App, globalOptions, resourceState) error
}

type grantResourceHandler interface {
	resourceHandler
	UpdateAccessGrants(context.Context, *App, globalOptions, resourceState, []accessGrant) (*resourceState, error)
}

type endpointHandler struct {
	kind           string
	listPath       string
	getPath        string
	createPath     string
	updatePath     string
	deletePath     string
	fetchOnLookup  bool
	identityFields []string
	managedFields  []string
}

type accessEndpointHandler struct {
	endpointHandler
	accessPath string
}

type modelHandler struct{}
type channelHandler struct{ endpointHandler }
type functionHandler struct{ endpointHandler }
type terminalServerConnectionHandler struct{}
type valveHandler struct {
	resource string
}

func (h endpointHandler) List(ctx context.Context, a *App, opts globalOptions) ([]resourceState, error) {
	objects, err := a.listAllResources(ctx, opts, h.listPath)
	if err != nil {
		return nil, fmt.Errorf("decode %s list: %w", h.kind, err)
	}
	states := make([]resourceState, 0, len(objects))
	for _, object := range objects {
		state, err := h.stateFromObject(object)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, nil
}

func (h endpointHandler) Lookup(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	states, err := h.List(ctx, a, opts)
	if err != nil {
		return nil, err
	}
	lookupIDs := []string{desired.Metadata.Name}
	if h.kind == "Tool" || h.kind == "Function" {
		lookupIDs = append(lookupIDs, stringValue(desired.Spec["id"]))
	}
	var found *resourceState
IDLoop:
	for _, lookupID := range lookupIDs {
		if lookupID == "" {
			continue
		}
		for i := range states {
			if states[i].ID == lookupID {
				found = &states[i]
				break IDLoop
			}
		}
	}
	if found == nil {
		var matches []resourceState
		for _, state := range states {
			var match bool
			switch h.kind {
			case "Group":
				match = groupStateMatches(state, desired)
			case "Channel":
				name := strings.ToLower(stringValue(state.Spec["name"]))
				match = name == strings.ToLower(desired.Metadata.Name) || name == strings.ToLower(stringValue(desired.Spec["name"]))
			default:
				match = state.Name == desired.Metadata.Name
			}
			for _, field := range h.identityFields {
				if match {
					break
				}
				if stringValue(state.Spec[field]) == desired.Metadata.Name {
					match = true
				}
			}
			if match {
				matches = append(matches, state)
			}
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("manifest %s %s/%s identity is ambiguous", desired.Source, h.kind, desired.Metadata.Name)
		}
		if len(matches) == 1 {
			found = &matches[0]
		}
	}
	if found == nil {
		return nil, nil
	}
	if h.fetchOnLookup {
		return h.Fetch(ctx, a, opts, found.ID)
	}
	return found, nil
}

func (h endpointHandler) Fetch(ctx context.Context, a *App, opts globalOptions, id string) (*resourceState, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: fmt.Sprintf(h.getPath, url.PathEscape(id)), authRequired: true})
	if err != nil {
		return nil, err
	}
	return h.decodeState(body)
}

func (h endpointHandler) Create(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	payload, err := h.manifestPayload(desired, nil)
	if err != nil {
		return nil, err
	}
	if desired.AccessGrants != nil {
		payload["access_grants"] = desired.AccessGrants
	}
	return h.postAndFetch(ctx, a, opts, h.createPath, payload)
}

func (h endpointHandler) Update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	return h.update(ctx, a, opts, current, desired, false)
}

func (h endpointHandler) update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument, stripAccessGrants bool) (*resourceState, error) {
	payload, err := h.manifestPayload(desired, &current)
	if err != nil {
		return nil, err
	}
	if stripAccessGrants {
		delete(payload, "access_grants")
	}
	return h.postAndFetch(ctx, a, opts, fmt.Sprintf(h.updatePath, url.PathEscape(current.ID)), payload)
}

func (h endpointHandler) postAndFetch(ctx context.Context, a *App, opts globalOptions, path string, payload map[string]any) (*resourceState, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: path, body: jsonBody(payload), authRequired: true})
	if err != nil {
		return nil, err
	}
	state, err := h.decodeState(body)
	if err != nil {
		return nil, err
	}
	if state.ID == "" {
		return nil, fmt.Errorf("decode %s response: missing id", h.kind)
	}
	return h.Fetch(ctx, a, opts, state.ID)
}

func (h endpointHandler) manifestPayload(desired manifestDocument, current *resourceState) (map[string]any, error) {
	payload := map[string]any{}
	if current != nil {
		payload = copySpec(current.Spec)
	}
	for key, value := range desired.Spec {
		payload[key] = value
	}
	if current != nil && h.kind == "Skill" {
		if _, managed := desired.Spec["is_active"]; !managed {
			payload["is_active"] = current.Spec["is_active"]
		}
	}
	switch h.kind {
	case "Tool", "Function":
		for _, field := range []string{"id", "name"} {
			if value, ok := payload[field].(string); !ok || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("%s spec.%s must be a non-empty string for creation/update", h.kind, field)
			}
		}
		if id := stringValue(payload["id"]); id != strings.ToLower(id) {
			return nil, fmt.Errorf("%s ID %q must be lowercase", h.kind, id)
		}
		if _, ok := payload["content"].(string); !ok {
			return nil, fmt.Errorf("%s spec.content must be a string for creation/update", h.kind)
		}
		if object, ok := payload["meta"].(map[string]any); !ok || object == nil {
			return nil, fmt.Errorf("%s spec.meta must be a non-null object for creation/update", h.kind)
		}
	case "Prompt":
		for _, field := range []string{"command", "name"} {
			if value, ok := payload[field].(string); !ok || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("Prompt spec.%s must be a non-empty string for creation/update", field)
			}
		}
		if _, ok := payload["content"].(string); !ok {
			return nil, errors.New("Prompt spec.content must be a string for creation/update")
		}
	case "Group", "Knowledge":
		if value, ok := payload["name"].(string); !ok || strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("%s spec.name must be a non-empty string for creation/update", h.kind)
		}
		if _, ok := payload["description"].(string); !ok {
			return nil, fmt.Errorf("%s spec.description must be a string for creation/update", h.kind)
		}
		if h.kind == "Group" {
			delete(payload, "id")
		}
	case "Skill":
		for _, field := range []string{"id", "name"} {
			if value, ok := payload[field].(string); !ok || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("Skill spec.%s must be a non-empty string for creation/update", field)
			}
		}
	case "Channel":
		if value, ok := payload["name"].(string); !ok || strings.TrimSpace(value) == "" {
			return nil, errors.New("Channel spec.name must be a non-empty string for creation/update")
		}
	}
	return payload, nil
}

func (h endpointHandler) Delete(ctx context.Context, a *App, opts globalOptions, current resourceState) error {
	_, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodDelete, path: fmt.Sprintf(h.deletePath, url.PathEscape(current.ID)), authRequired: true})
	return err
}

func (h accessEndpointHandler) Update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	// Dedicated ACL actions own grants; resubmitting can re-filter permissions.
	return h.endpointHandler.update(ctx, a, opts, current, desired, true)
}

func (h accessEndpointHandler) UpdateAccessGrants(ctx context.Context, a *App, opts globalOptions, current resourceState, grants []accessGrant) (*resourceState, error) {
	return h.postAndFetch(ctx, a, opts, fmt.Sprintf(h.accessPath, url.PathEscape(current.ID)), map[string]any{"access_grants": grants})
}

func (h endpointHandler) decodeState(body []byte) (*resourceState, error) {
	var object map[string]any
	if err := json.Unmarshal(body, &object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, fmt.Errorf("decode %s response: expected JSON object", h.kind)
	}
	state, err := h.stateFromObject(object)
	if err != nil {
		return nil, err
	}
	return &state, nil
}

func (h endpointHandler) stateFromObject(object map[string]any) (resourceState, error) {
	name := ""
	for _, field := range h.identityFields {
		if value := stringValue(object[field]); value != "" {
			name = value
			break
		}
	}
	grants, err := decodeAccessGrants(object["access_grants"])
	if err != nil {
		return resourceState{}, fmt.Errorf("decode %s access_grants: %w", h.kind, err)
	}
	return resourceState{
		Name:         name,
		ID:           stringValue(object["id"]),
		Spec:         managedSpec(object, h.managedFields),
		AccessGrants: normalizeAccessGrants(grants),
	}, nil
}

func manifestHandlers() map[string]resourceHandler {
	return map[string]resourceHandler{
		"Channel":                  channelHandler{endpointHandler{kind: "Channel", listPath: "/api/v1/channels/list", getPath: "/api/v1/channels/%s", createPath: "/api/v1/channels/create", updatePath: "/api/v1/channels/%s/update", deletePath: "/api/v1/channels/%s/delete", identityFields: []string{"name", "id"}, managedFields: []string{"id", "name", "description", "is_private", "meta", "data", "access_grants"}}},
		"Function":                 functionHandler{endpointHandler{kind: "Function", listPath: "/api/v1/functions/list", getPath: "/api/v1/functions/id/%s", createPath: "/api/v1/functions/create", updatePath: "/api/v1/functions/id/%s/update", deletePath: "/api/v1/functions/id/%s/delete", fetchOnLookup: true, identityFields: []string{"id", "name"}, managedFields: []string{"id", "name", "content", "meta", "type", "is_active", "is_global"}}},
		"FunctionValve":            valveHandler{resource: "functions"},
		"Group":                    endpointHandler{kind: "Group", listPath: "/api/v1/groups/", getPath: "/api/v1/groups/id/%s", createPath: "/api/v1/groups/create", updatePath: "/api/v1/groups/id/%s/update", deletePath: "/api/v1/groups/id/%s/delete", identityFields: []string{"id", "name"}, managedFields: []string{"id", "name", "description", "permissions", "user_ids"}},
		"Knowledge":                accessEndpointHandler{endpointHandler: endpointHandler{kind: "Knowledge", listPath: "/api/v1/knowledge/", getPath: "/api/v1/knowledge/%s", createPath: "/api/v1/knowledge/create", updatePath: "/api/v1/knowledge/%s/update", deletePath: "/api/v1/knowledge/%s/delete", identityFields: []string{"name", "id"}}, accessPath: "/api/v1/knowledge/%s/access/update"},
		"Model":                    modelHandler{},
		"Prompt":                   accessEndpointHandler{endpointHandler: endpointHandler{kind: "Prompt", listPath: "/api/v1/prompts/list", getPath: "/api/v1/prompts/id/%s", createPath: "/api/v1/prompts/create", updatePath: "/api/v1/prompts/id/%s/update", deletePath: "/api/v1/prompts/id/%s/delete", identityFields: []string{"command", "name", "id"}}, accessPath: "/api/v1/prompts/id/%s/access/update"},
		"Skill":                    accessEndpointHandler{endpointHandler: endpointHandler{kind: "Skill", listPath: "/api/v1/skills/list", getPath: "/api/v1/skills/id/%s", createPath: "/api/v1/skills/create", updatePath: "/api/v1/skills/id/%s/update", deletePath: "/api/v1/skills/id/%s/delete", fetchOnLookup: true, identityFields: []string{"id", "name"}, managedFields: []string{"id", "name", "description", "content", "meta", "is_active"}}, accessPath: "/api/v1/skills/id/%s/access/update"},
		"TerminalServerConnection": terminalServerConnectionHandler{},
		"Tool":                     accessEndpointHandler{endpointHandler: endpointHandler{kind: "Tool", listPath: "/api/v1/tools/list", getPath: "/api/v1/tools/id/%s", createPath: "/api/v1/tools/create", updatePath: "/api/v1/tools/id/%s/update", deletePath: "/api/v1/tools/id/%s/delete", fetchOnLookup: true, identityFields: []string{"name", "id"}}, accessPath: "/api/v1/tools/id/%s/access/update"},
		"ToolValve":                valveHandler{resource: "tools"},
	}
}

func (h functionHandler) Create(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	state, err := h.endpointHandler.Create(ctx, a, opts, desired)
	if err != nil || state == nil {
		return state, err
	}
	return h.reconcileState(ctx, a, opts, *state, desired)
}

func (h functionHandler) Update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	state, err := h.endpointHandler.Update(ctx, a, opts, current, desired)
	if err != nil || state == nil {
		return state, err
	}
	return h.reconcileState(ctx, a, opts, *state, desired)
}

func (h functionHandler) reconcileState(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	state, err := h.reconcileToggle(ctx, a, opts, &current, desired, "is_active", "/toggle")
	if err != nil {
		return nil, err
	}
	return h.reconcileToggle(ctx, a, opts, state, desired, "is_global", "/toggle/global")
}

func (h functionHandler) reconcileToggle(ctx context.Context, a *App, opts globalOptions, state *resourceState, desired manifestDocument, field string, suffix string) (*resourceState, error) {
	value, managed := desired.Spec[field]
	if !managed {
		return state, nil
	}
	want, ok := value.(bool)
	if !ok {
		return nil, fmt.Errorf("Function spec.%s must be a boolean", field)
	}
	actual, ok := state.Spec[field].(bool)
	if !ok {
		return nil, fmt.Errorf("Function response is missing boolean %s", field)
	}
	if actual == want {
		return state, nil
	}
	if _, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: fmt.Sprintf("/api/v1/functions/id/%s%s", url.PathEscape(state.ID), suffix), authRequired: true}); err != nil {
		return nil, err
	}
	updated, err := h.Fetch(ctx, a, opts, state.ID)
	if err != nil {
		return nil, err
	}
	actual, ok = updated.Spec[field].(bool)
	if field == "is_global" {
		if !ok || actual != want {
			return nil, fmt.Errorf("Function global state did not converge: want is_global=%t", want)
		}
		return updated, nil
	}
	if !ok {
		return nil, fmt.Errorf("Function response is missing boolean %s", field)
	}
	if actual != want {
		return nil, fmt.Errorf("Function activation did not converge: got %s=%t, want %t", field, actual, want)
	}
	return updated, nil
}

func (h valveHandler) Lookup(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	id := desired.Metadata.Name
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: h.valvesPath(id), authRequired: true})
	if err != nil {
		return nil, err
	}
	return h.decodeState(id, body, true)
}

func (h valveHandler) Create(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	return h.updateValves(ctx, a, opts, desired.Metadata.Name, desired.Spec)
}

func (h valveHandler) Update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	return h.updateValves(ctx, a, opts, firstNonEmpty(current.ID, desired.Metadata.Name), desired.Spec)
}

func (h valveHandler) updateValves(ctx context.Context, a *App, opts globalOptions, id string, spec map[string]any) (*resourceState, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: h.valvesPath(id) + "/update", body: jsonBody(spec), authRequired: true})
	if err != nil {
		return nil, err
	}
	return h.decodeState(id, body, false)
}

func (h valveHandler) decodeState(id string, body []byte, allowNull bool) (*resourceState, error) {
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		if allowNull {
			return nil, nil
		}
		return nil, errors.New("decode valve response: expected JSON object")
	}
	var spec map[string]any
	if err := json.Unmarshal(body, &spec); err != nil {
		return nil, err
	}
	return &resourceState{Name: id, ID: id, Spec: spec}, nil
}

func (h valveHandler) valvesPath(id string) string {
	return fmt.Sprintf("/api/v1/%s/id/%s/valves", h.resource, url.PathEscape(id))
}

func (h terminalServerConnectionHandler) Lookup(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	cfg, err := a.fetchTerminalServerConfig(ctx, opts)
	if err != nil {
		return nil, err
	}
	_, conn, err := lookupTerminalServerConnection(cfg.connections, desired.Metadata.Name)
	if err != nil {
		if errors.Is(err, errTerminalServerConnectionNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return h.stateFromConnection(conn)
}

func (h terminalServerConnectionHandler) Create(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	cfg, err := a.fetchTerminalServerConfig(ctx, opts)
	if err != nil {
		return nil, err
	}
	conn, err := h.connectionFromManifest(nil, desired)
	if err != nil {
		return nil, err
	}
	cfg.connections = append(cfg.connections, conn)
	return h.postAndFetch(ctx, a, opts, cfg, stringValue(conn["id"]))
}

func (h terminalServerConnectionHandler) Update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	cfg, err := a.fetchTerminalServerConfig(ctx, opts)
	if err != nil {
		return nil, err
	}
	idx, currentConn, err := lookupTerminalServerConnection(cfg.connections, firstNonEmpty(current.ID, desired.Metadata.Name))
	if err != nil {
		return nil, err
	}
	conn, err := h.connectionFromManifest(currentConn, desired)
	if err != nil {
		return nil, err
	}
	cfg.connections[idx] = conn
	return h.postAndFetch(ctx, a, opts, cfg, current.ID)
}

func (h terminalServerConnectionHandler) UpdateAccessGrants(ctx context.Context, a *App, opts globalOptions, current resourceState, grants []accessGrant) (*resourceState, error) {
	cfg, err := a.fetchTerminalServerConfig(ctx, opts)
	if err != nil {
		return nil, err
	}
	idx, conn, err := lookupTerminalServerConnection(cfg.connections, current.ID)
	if err != nil {
		return nil, err
	}
	if err := setTerminalServerAccessGrants(conn, grants); err != nil {
		return nil, err
	}
	cfg.connections[idx] = conn
	return h.postAndFetch(ctx, a, opts, cfg, current.ID)
}

func (h terminalServerConnectionHandler) postAndFetch(ctx context.Context, a *App, opts globalOptions, cfg *terminalServerConfig, ref string) (*resourceState, error) {
	body, err := cfg.body()
	if err != nil {
		return nil, err
	}
	response, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: terminalServersConfigPath, body: bytes.NewReader(body), authRequired: true})
	if err != nil {
		return nil, err
	}
	posted, err := decodeTerminalServerConfig(response)
	if err != nil {
		return nil, fmt.Errorf("decode terminal server config response: %w", err)
	}
	_, conn, err := lookupTerminalServerConnection(posted.connections, ref)
	if err != nil {
		return nil, err
	}
	return h.stateFromConnection(conn)
}

func (h terminalServerConnectionHandler) connectionFromManifest(current map[string]any, desired manifestDocument) (map[string]any, error) {
	if current != nil {
		if id, supplied := desired.Spec["id"]; supplied && !jsonEqual(id, current["id"]) {
			return nil, errors.New("TerminalServerConnection spec.id cannot change an existing connection ID")
		}
	}
	conn := copySpec(current)
	for key, value := range desired.Spec {
		conn[key] = value
	}
	for _, field := range []string{"id", "url"} {
		if value, ok := conn[field].(string); !ok || strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("TerminalServerConnection spec.%s must be a non-empty string for creation/update", field)
		}
	}
	if current == nil && stringValue(conn["id"]) != desired.Metadata.Name {
		return nil, fmt.Errorf("TerminalServerConnection identity is inconsistent: metadata.name %q must match spec.id %q", desired.Metadata.Name, stringValue(conn["id"]))
	}
	grants := desired.AccessGrants
	if grants == nil && current != nil {
		var err error
		grants, err = terminalServerAccessGrants(current)
		if err != nil {
			return nil, err
		}
	}
	if desired.AccessGrants != nil || len(grants) > 0 {
		if err := setTerminalServerAccessGrants(conn, grants); err != nil {
			return nil, err
		}
	}
	return conn, nil
}

func (h terminalServerConnectionHandler) stateFromConnection(conn map[string]any) (*resourceState, error) {
	grants, err := terminalServerAccessGrants(conn)
	if err != nil {
		return nil, err
	}
	id := stringValue(conn["id"])
	return &resourceState{
		Name:         id,
		ID:           id,
		Spec:         terminalServerManifestSpec(conn),
		AccessGrants: grants,
	}, nil
}

func terminalServerManifestSpec(conn map[string]any) map[string]any {
	spec := copySpec(conn)
	config, _ := conn["config"].(map[string]any)
	if config == nil {
		return spec
	}
	configCopy := copySpec(config)
	delete(configCopy, "access_grants")
	if len(configCopy) == 0 {
		delete(spec, "config")
	} else {
		spec["config"] = configCopy
	}
	return spec
}

func (h channelHandler) Update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	latest, err := h.Fetch(ctx, a, opts, current.ID)
	if err != nil {
		return nil, err
	}
	return h.endpointHandler.Update(ctx, a, opts, *latest, desired)
}

func (h channelHandler) UpdateAccessGrants(ctx context.Context, a *App, opts globalOptions, current resourceState, grants []accessGrant) (*resourceState, error) {
	latest, err := h.Fetch(ctx, a, opts, current.ID)
	if err != nil {
		return nil, err
	}
	payload := copySpec(latest.Spec)
	payload["access_grants"] = grants
	return h.postAndFetch(ctx, a, opts, fmt.Sprintf(h.updatePath, url.PathEscape(current.ID)), payload)
}

func (h modelHandler) List(ctx context.Context, a *App, opts globalOptions) ([]resourceState, error) {
	objects, err := a.listAllResources(ctx, opts, "/api/v1/models/all")
	if err != nil {
		return nil, err
	}
	states := make([]resourceState, 0, len(objects))
	for _, object := range objects {
		state, err := h.stateFromObject(object)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, nil
}

func (h modelHandler) Lookup(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	states, err := h.List(ctx, a, opts)
	if err != nil {
		return nil, err
	}
	for _, state := range states {
		if state.ID == desired.Metadata.Name {
			return &state, nil
		}
	}
	return nil, nil
}

func (h modelHandler) Fetch(ctx context.Context, a *App, opts globalOptions, id string) (*resourceState, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodGet, path: appendQuery("/api/v1/models/model", map[string]string{"id": id}), authRequired: true})
	if err != nil {
		return nil, err
	}
	return h.decodeState(body)
}

func (h modelHandler) Create(ctx context.Context, a *App, opts globalOptions, desired manifestDocument) (*resourceState, error) {
	return h.postAndFetch(ctx, a, opts, "/api/v1/models/create", modelManagedSpec(desired.Spec))
}

func (h modelHandler) Update(ctx context.Context, a *App, opts globalOptions, current resourceState, desired manifestDocument) (*resourceState, error) {
	payload := modelManagedSpec(desired.Spec)
	payload["id"] = current.ID
	if _, managed := desired.Spec["is_active"]; !managed {
		payload["is_active"] = current.Spec["is_active"]
	}
	return h.postAndFetch(ctx, a, opts, "/api/v1/models/model/update", payload)
}

func (h modelHandler) Delete(ctx context.Context, a *App, opts globalOptions, current resourceState) error {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/models/model/delete", body: jsonBody(map[string]string{"id": current.ID}), authRequired: true})
	if err != nil {
		return err
	}
	var deleted bool
	if err := json.Unmarshal(body, &deleted); err != nil {
		return fmt.Errorf("decode Model deletion result: %w", err)
	}
	if !deleted {
		return fmt.Errorf("server did not delete Model/%s", current.ID)
	}
	states, err := h.List(ctx, a, opts)
	if err != nil {
		return fmt.Errorf("verify Model deletion: %w", err)
	}
	for _, state := range states {
		if state.ID == current.ID {
			return fmt.Errorf("Model/%s still exists after deletion", current.ID)
		}
	}
	return nil
}

func (h modelHandler) UpdateAccessGrants(ctx context.Context, a *App, opts globalOptions, current resourceState, grants []accessGrant) (*resourceState, error) {
	payload := map[string]any{"id": current.ID, "name": firstNonEmpty(current.Name, current.ID), "access_grants": grants}
	return h.postAndFetch(ctx, a, opts, "/api/v1/models/model/access/update", payload)
}

func (h modelHandler) postAndFetch(ctx context.Context, a *App, opts globalOptions, path string, payload map[string]any) (*resourceState, error) {
	body, err := a.doRequest(ctx, opts, requestSpec{method: http.MethodPost, path: path, body: jsonBody(payload), authRequired: true})
	if err != nil {
		return nil, err
	}
	state, err := h.decodeState(body)
	if err != nil {
		return nil, err
	}
	if state.ID == "" {
		return nil, errors.New("decode Model response: missing id")
	}
	return h.Fetch(ctx, a, opts, state.ID)
}

func (h modelHandler) decodeState(body []byte) (*resourceState, error) {
	var object map[string]any
	if err := json.Unmarshal(body, &object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, errors.New("decode Model response: expected JSON object")
	}
	state, err := h.stateFromObject(object)
	if err != nil {
		return nil, err
	}
	return &state, nil
}

func (h modelHandler) stateFromObject(object map[string]any) (resourceState, error) {
	grants, err := decodeAccessGrants(object["access_grants"])
	if err != nil {
		return resourceState{}, fmt.Errorf("decode Model access_grants: %w", err)
	}
	return resourceState{
		Name:         stringValue(object["id"]),
		ID:           stringValue(object["id"]),
		Spec:         modelManagedSpec(object),
		AccessGrants: normalizeAccessGrants(grants),
	}, nil
}

func (a *App) runManifests(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		a.printManifestsHelp(a.out)
		return 0
	}
	action := args[0]
	pos := args[1:]
	if len(pos) != 0 {
		fmt.Fprintf(a.err, "unexpected manifest argument %q\n", pos[0])
		return 1
	}
	manifestOpts := manifestOptions{
		files:       splitCSV(flags.values["file"]),
		directories: splitCSV(flags.values["directory"]),
		output:      firstNonEmpty(opts.output, "table"),
		dryRun:      flags.bools["dry-run"],
		scope:       flags.values["scope"],
		yes:         flags.bools["yes"],
	}

	switch action {
	case "diff", "apply", "sync":
		if err := a.runManifestWorkflow(ctx, opts, action, manifestOpts); err != nil {
			return a.failRequest(err, opts.token)
		}
		return 0
	default:
		fmt.Fprintf(a.err, "unknown manifests command %q\n", action)
		return 1
	}
}

func splitCSV(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func (a *App) printManifestsHelp(w io.Writer) {
	fmt.Fprint(w, `Manage declarative Open WebUI resource manifests.

Usage:
  oictl manifests diff --file resource.json [--output table|json]
  oictl manifests apply (--file resource.yaml | --directory manifests/) [--dry-run] [--output table|json]
  oictl manifests sync --scope knowledge|models|prompts|tools|skills|functions|groups|channels|all (--file resource.json | --directory manifests/) [--dry-run] [--yes]

Workflows:
  diff   Preview create, update, delete, access-grant, and unchanged actions without mutation
  apply  Create or update declared resources without pruning omitted remote resources
  sync   Reconcile a scoped remote set to manifests and prune omitted resources after confirmation

Flags:
  --file path        JSON (.json) or YAML (.yaml) manifest file to load; comma-separated paths are accepted
  --directory path   Directory of .json/.yaml manifests to load deterministically; comma-separated paths are accepted
  --output string    Output format: table or json (default table)
  --dry-run          Produce a plan for apply or sync without sending mutation requests
  --scope string     Sync scope: knowledge, models, prompts, tools, skills, functions, groups, channels, or all
  --yes              Confirm destructive sync delete actions

Supported manifest kinds include ToolValve, FunctionValve, and TerminalServerConnection. Valve manifests and terminal server connections are not pruned by sync.
`)
}

func (a *App) runManifestWorkflow(ctx context.Context, opts globalOptions, action string, manifestOpts manifestOptions) error {
	handlers := manifestHandlers()
	docs, err := loadManifestDocuments(manifestOpts, handlers)
	if err != nil {
		return err
	}
	pruneKinds, err := syncScopeKinds(action, manifestOpts.scope)
	if err != nil {
		return err
	}
	resolver := principalResolver{app: a, opts: opts}
	if action == "apply" && !manifestOpts.dryRun {
		dependencies, err := preflightManifestDependencies(ctx, docs, handlers, &resolver)
		if err != nil {
			return err
		}
		if dependencies.hasDeferred() {
			plan, err := a.applyPhasedManifests(ctx, opts, docs, handlers, dependencies)
			if err != nil {
				return err
			}
			return writePlan(a.out, plan, manifestOpts.output)
		}
	} else if err := resolver.resolveDocuments(ctx, docs); err != nil {
		return err
	}
	plan, err := buildManifestPlan(ctx, a, opts, docs, handlers, pruneKinds)
	if err != nil {
		return err
	}
	hasDeletes := slices.ContainsFunc(plan.Actions, func(a planAction) bool { return a.Action == "delete" })
	if action == "sync" && hasDeletes && !manifestOpts.dryRun && !manifestOpts.yes {
		_ = writePlan(a.err, plan, "table")
		return errors.New("destructive sync actions require --yes")
	}
	if action != "diff" && !manifestOpts.dryRun {
		if err := executeManifestPlan(ctx, a, opts, plan, action); err != nil {
			return err
		}
	}
	return writePlan(a.out, plan, manifestOpts.output)
}

func (a *App) applyPhasedManifests(ctx context.Context, opts globalOptions, docs []manifestDocument, handlers map[string]resourceHandler, dependencies manifestDependencies) (manifestPlan, error) {
	// Validate identities and create payloads across the whole set before
	// any phase mutates it. Valve reads wait for their owners; other
	// resource lookups are safe now.
	var identityDocs []manifestDocument
	for _, doc := range docs {
		if doc.Kind != "ToolValve" && doc.Kind != "FunctionValve" {
			identityDocs = append(identityDocs, doc)
		}
	}
	if _, err := buildManifestPlan(ctx, a, opts, identityDocs, handlers, nil); err != nil {
		return manifestPlan{}, err
	}
	phases, err := dependencies.documentPhases(docs)
	if err != nil {
		return manifestPlan{}, err
	}
	plan := manifestPlan{}
	for _, phaseIndexes := range phases {
		phase := make([]manifestDocument, 0, len(phaseIndexes))
		for _, index := range phaseIndexes {
			phase = append(phase, docs[index])
		}
		if err := ensureResolvedGroupGrants(phase); err != nil {
			return manifestPlan{}, err
		}
		phasePlan, err := buildManifestPlan(ctx, a, opts, phase, handlers, nil)
		if err != nil {
			return manifestPlan{}, err
		}
		if err := executeManifestPlan(ctx, a, opts, phasePlan, "apply"); err != nil {
			return manifestPlan{}, err
		}
		if err := dependencies.resolveAppliedGroups(ctx, a, opts, docs, handlers["Group"]); err != nil {
			return manifestPlan{}, err
		}
		plan.Actions = append(plan.Actions, phasePlan.Actions...)
	}
	return plan, nil
}

func canonicalOwnerID(doc manifestDocument) string {
	return firstNonEmpty(stringValue(doc.Spec["id"]), doc.Metadata.Name)
}

func loadManifestDocuments(opts manifestOptions, handlers map[string]resourceHandler) ([]manifestDocument, error) {
	paths, err := discoverManifestPaths(opts)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, errors.New("at least one manifest --file or --directory is required")
	}
	docs := make([]manifestDocument, 0, len(paths))
	seen := map[string]string{}
	for _, path := range paths {
		doc, err := readManifestDocument(path)
		if err != nil {
			return nil, err
		}
		if err := validateManifestDocument(&doc, handlers); err != nil {
			return nil, err
		}
		identity := doc.Kind + "/" + doc.Metadata.Name
		if doc.Kind == "Tool" || doc.Kind == "Function" {
			identity = doc.Kind + "/" + canonicalOwnerID(doc)
		}
		if previous, ok := seen[identity]; ok {
			return nil, fmt.Errorf("duplicate manifest identity %s (canonical) in %s and %s", identity, previous, doc.Source)
		}
		seen[identity] = doc.Source
		docs = append(docs, doc)
	}
	return docs, nil
}

func discoverManifestPaths(opts manifestOptions) ([]string, error) {
	var paths []string
	paths = append(paths, opts.files...)
	for _, dir := range opts.directories {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, fmt.Errorf("read manifest directory %s: %w", dir, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("manifest directory %s is not a directory", dir)
		}
		if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			switch filepath.Ext(path) {
			case ".json", ".yaml":
				paths = append(paths, path)
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("walk manifest directory %s: %w", dir, err)
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func readManifestDocument(path string) (manifestDocument, error) {
	ext := filepath.Ext(path)
	if ext != ".json" && ext != ".yaml" {
		return manifestDocument{}, fmt.Errorf("manifest %s has unsupported extension %q; expected .json or .yaml", path, ext)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return manifestDocument{}, fmt.Errorf("read manifest %s: %w", path, err)
	}
	var raw any
	switch ext {
	case ".json":
		raw, err = decodeSingleJSONValue(body)
	case ".yaml":
		raw, err = decodeSingleYAMLValue(body)
	}
	if err != nil {
		return manifestDocument{}, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	doc, err := decodeManifestObject(path, raw)
	if err != nil {
		return manifestDocument{}, err
	}
	if err := normalizeManifestDocument(&doc); err != nil {
		return manifestDocument{}, err
	}
	return doc, nil
}

func decodeSingleJSONValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("unexpected trailing JSON data")
		}
		return nil, err
	}
	return value, nil
}

func decodeSingleYAMLValue(data []byte) (any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var value any
	if err := dec.Decode(&value); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty YAML document")
		}
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("multiple YAML documents are not supported")
		}
		return nil, err
	}
	if _, err := json.Marshal(value); err != nil {
		return nil, fmt.Errorf("YAML value is not JSON-compatible: %w", err)
	}
	return value, nil
}

func decodeManifestObject(path string, raw any) (manifestDocument, error) {
	obj, ok := raw.(map[string]any)
	if !ok || obj == nil {
		return manifestDocument{}, fmt.Errorf("parse manifest %s: manifest must be an object", path)
	}
	doc := manifestDocument{Source: path}
	for key, value := range obj {
		switch key {
		case "apiVersion":
			text, ok := value.(string)
			if !ok {
				return manifestDocument{}, fmt.Errorf("parse manifest %s: apiVersion must be a string", path)
			}
			doc.APIVersion = text
		case "kind":
			text, ok := value.(string)
			if !ok {
				return manifestDocument{}, fmt.Errorf("parse manifest %s: kind must be a string", path)
			}
			doc.Kind = text
		case "metadata":
			meta, ok := value.(map[string]any)
			if !ok || meta == nil {
				return manifestDocument{}, fmt.Errorf("parse manifest %s: metadata must be an object", path)
			}
			for metaKey, metaValue := range meta {
				if metaKey != "name" {
					return manifestDocument{}, fmt.Errorf("parse manifest %s: unknown metadata field %q", path, metaKey)
				}
				name, ok := metaValue.(string)
				if !ok {
					return manifestDocument{}, fmt.Errorf("parse manifest %s: metadata.name must be a string", path)
				}
				doc.Metadata.Name = name
			}
		case "spec":
			spec, ok := value.(map[string]any)
			if !ok || spec == nil {
				return manifestDocument{}, fmt.Errorf("parse manifest %s: spec must be a non-null object", path)
			}
			doc.Spec = spec
		case "access_grants":
			grants, err := decodeStrictAccessGrants(value)
			if err != nil {
				return manifestDocument{}, fmt.Errorf("parse manifest %s: %w", path, err)
			}
			doc.AccessGrants = grants
		default:
			return manifestDocument{}, fmt.Errorf("parse manifest %s: unknown field %q", path, key)
		}
	}
	return doc, nil
}

func decodeStrictAccessGrants(raw any) ([]accessGrant, error) {
	if raw == nil {
		return nil, errors.New("access_grants must be an array, not null")
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, errors.New("access_grants must be an array")
	}
	grants := make([]accessGrant, 0, len(items))
	for _, item := range items {
		grant, err := decodeStrictAccessGrant(item)
		if err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	return grants, nil
}

func decodeStrictAccessGrant(raw any) (accessGrant, error) {
	obj, ok := raw.(map[string]any)
	if !ok || obj == nil {
		return accessGrant{}, errors.New("access grant entry must be an object")
	}
	var grant accessGrant
	for key, value := range obj {
		text, ok := value.(string)
		switch key {
		case "principal_type":
			if !ok {
				return accessGrant{}, fmt.Errorf("access grant field %q must be a string", key)
			}
			grant.PrincipalType = text
		case "principal_id":
			if !ok {
				return accessGrant{}, fmt.Errorf("access grant field %q must be a string", key)
			}
			grant.PrincipalID = text
		case "principal_ref":
			if !ok {
				return accessGrant{}, fmt.Errorf("access grant field %q must be a string", key)
			}
			grant.PrincipalRef = text
		case "principal_email":
			if !ok {
				return accessGrant{}, fmt.Errorf("access grant field %q must be a string", key)
			}
			grant.PrincipalEmail = text
		case "principal_name":
			if !ok {
				return accessGrant{}, fmt.Errorf("access grant field %q must be a string", key)
			}
			grant.PrincipalName = text
		case "permission":
			if !ok {
				return accessGrant{}, fmt.Errorf("access grant field %q must be a string", key)
			}
			grant.Permission = text
		default:
			return accessGrant{}, fmt.Errorf("unknown access grant field %q", key)
		}
	}
	return grant, nil
}

func normalizeManifestDocument(doc *manifestDocument) error {
	var err error
	for _, field := range []*string{&doc.APIVersion, &doc.Kind, &doc.Metadata.Name} {
		if *field, err = renderManifestString(doc.Source, *field); err != nil {
			return err
		}
	}
	if doc.Spec != nil {
		if _, err := renderManifestValue(doc.Source, doc.Spec); err != nil {
			return err
		}
	}
	for i := range doc.AccessGrants {
		grant := &doc.AccessGrants[i]
		for _, field := range []*string{&grant.PrincipalType, &grant.PrincipalID, &grant.PrincipalRef, &grant.PrincipalEmail, &grant.PrincipalName, &grant.Permission} {
			if *field, err = renderManifestString(doc.Source, *field); err != nil {
				return err
			}
		}
	}
	return resolveManifestContentFile(doc)
}

func renderManifestValue(source string, value any) (any, error) {
	switch typed := value.(type) {
	case string:
		return renderManifestString(source, typed)
	case map[string]any:
		for key, child := range typed {
			rendered, err := renderManifestValue(source, child)
			if err != nil {
				return nil, err
			}
			typed[key] = rendered
		}
		return typed, nil
	case []any:
		for i, child := range typed {
			rendered, err := renderManifestValue(source, child)
			if err != nil {
				return nil, err
			}
			typed[i] = rendered
		}
		return typed, nil
	default:
		return value, nil
	}
}

func renderManifestString(source string, value string) (string, error) {
	if !strings.Contains(value, "${") {
		return value, nil
	}
	var out strings.Builder
	for {
		start := strings.Index(value, "${")
		if start < 0 {
			out.WriteString(value)
			return out.String(), nil
		}
		out.WriteString(value[:start])
		value = value[start+2:]
		end := strings.IndexByte(value, '}')
		if end < 0 {
			out.WriteString("${")
			out.WriteString(value)
			return out.String(), nil
		}
		name := value[:end]
		if !isManifestEnvName(name) {
			return "", fmt.Errorf("manifest %s contains unsupported environment placeholder ${%s}; use simple ${VAR} placeholders", source, name)
		}
		replacement, ok := os.LookupEnv(name)
		if !ok {
			return "", fmt.Errorf("manifest %s references unset environment variable %s", source, name)
		}
		out.WriteString(replacement)
		value = value[end+1:]
	}
}

func isManifestEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			continue
		}
		if i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}

func resolveManifestContentFile(doc *manifestDocument) error {
	if doc.Spec == nil {
		return nil
	}
	contentFile, hasContentFile := doc.Spec["content_file"]
	if !hasContentFile {
		return nil
	}
	if _, hasContent := doc.Spec["content"]; hasContent {
		return fmt.Errorf("manifest %s %s/%s declares both spec.content and spec.content_file", doc.Source, doc.Kind, doc.Metadata.Name)
	}
	path, ok := contentFile.(string)
	if !ok || strings.TrimSpace(path) == "" {
		return fmt.Errorf("manifest %s %s/%s spec.content_file must be a non-empty string", doc.Source, doc.Kind, doc.Metadata.Name)
	}
	resolved := path
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(doc.Source), resolved)
	}
	body, err := os.ReadFile(resolved)
	if err != nil {
		return fmt.Errorf("manifest %s %s/%s read spec.content_file %s: %w", doc.Source, doc.Kind, doc.Metadata.Name, path, err)
	}
	if !utf8.Valid(body) {
		return fmt.Errorf("manifest %s %s/%s spec.content_file %s is not valid UTF-8", doc.Source, doc.Kind, doc.Metadata.Name, path)
	}
	doc.Spec["content"] = string(body)
	delete(doc.Spec, "content_file")
	return nil
}

func validateManifestDocument(doc *manifestDocument, handlers map[string]resourceHandler) error {
	if strings.TrimSpace(doc.APIVersion) == "" {
		return fmt.Errorf("manifest %s missing apiVersion", doc.Source)
	}
	if doc.APIVersion != manifestAPIVersion {
		return fmt.Errorf("manifest %s has unsupported apiVersion %q; expected %s", doc.Source, doc.APIVersion, manifestAPIVersion)
	}
	if strings.TrimSpace(doc.Kind) == "" {
		return fmt.Errorf("manifest %s missing kind", doc.Source)
	}
	handler, ok := handlers[doc.Kind]
	if !ok {
		kinds := make([]string, 0, len(handlers))
		for kind := range handlers {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		return fmt.Errorf("manifest %s kind %q is unsupported; supported kinds: %s", doc.Source, doc.Kind, strings.Join(kinds, ", "))
	}
	if strings.TrimSpace(doc.Metadata.Name) == "" {
		return fmt.Errorf("manifest %s missing metadata.name", doc.Source)
	}
	if doc.Spec == nil {
		return fmt.Errorf("manifest %s missing spec", doc.Source)
	}
	if err := validateManifestFields(*doc); err != nil {
		return err
	}
	if doc.Kind == "Model" {
		if err := validateModelDocument(doc); err != nil {
			return err
		}
	}
	if doc.AccessGrants != nil {
		if _, ok := handler.(grantResourceHandler); !ok {
			return fmt.Errorf("manifest %s kind %s does not support access_grants", doc.Source, doc.Kind)
		}
		grants, err := validateAccessGrants(doc.AccessGrants, true)
		if err != nil {
			return fmt.Errorf("manifest %s invalid access_grants: %w", doc.Source, err)
		}
		doc.AccessGrants = grants
	}
	return nil
}

func validateModelDocument(doc *manifestDocument) error {
	rawID, supplied := doc.Spec["id"]
	if !supplied {
		return fmt.Errorf("manifest %s kind Model requires spec.id", doc.Source)
	}
	id, ok := rawID.(string)
	if !ok || strings.TrimSpace(id) == "" {
		return fmt.Errorf("manifest %s Model spec.id must be a non-empty string", doc.Source)
	}
	if id != doc.Metadata.Name {
		return fmt.Errorf("manifest %s Model identity is inconsistent: metadata.name %q must match spec.id %q", doc.Source, doc.Metadata.Name, id)
	}
	name, ok := doc.Spec["name"].(string)
	if !ok || strings.TrimSpace(name) == "" {
		return fmt.Errorf("manifest %s kind Model requires spec.name", doc.Source)
	}
	if rawBase, supplied := doc.Spec["base_model_id"]; supplied && rawBase != nil {
		if _, ok := rawBase.(string); !ok {
			return fmt.Errorf("manifest %s Model spec.base_model_id must be a string or null", doc.Source)
		}
	}
	for _, field := range []string{"meta", "params"} {
		value, supplied := doc.Spec[field]
		if !supplied {
			return fmt.Errorf("manifest %s kind Model requires spec.%s object", doc.Source, field)
		}
		if object, ok := value.(map[string]any); !ok || object == nil {
			return fmt.Errorf("manifest %s Model spec.%s must be a non-null object", doc.Source, field)
		}
	}
	return nil
}

func validateManifestFields(doc manifestDocument) error {
	if doc.Kind == "Group" || doc.Kind == "Knowledge" {
		for _, field := range []string{"name", "description"} {
			if value, supplied := doc.Spec[field]; supplied {
				if _, ok := value.(string); !ok {
					return fmt.Errorf("%s spec.%s must be a string", doc.Kind, field)
				}
			}
		}
	}
	if doc.Kind == "Tool" || doc.Kind == "Function" || doc.Kind == "Prompt" {
		for _, field := range []string{"id", "name", "command", "content"} {
			if value, supplied := doc.Spec[field]; supplied {
				text, ok := value.(string)
				if !ok || (field != "content" && strings.TrimSpace(text) == "") {
					return fmt.Errorf("%s spec.%s must be a non-empty string", doc.Kind, field)
				}
			}
		}
		if value, supplied := doc.Spec["meta"]; supplied && (doc.Kind == "Tool" || doc.Kind == "Function") {
			if object, ok := value.(map[string]any); !ok || object == nil {
				return fmt.Errorf("%s spec.meta must be an object", doc.Kind)
			}
		}
		if doc.Kind == "Tool" || doc.Kind == "Function" {
			ownerID := canonicalOwnerID(doc)
			if ownerID != strings.ToLower(ownerID) {
				return fmt.Errorf("%s ID %q must be lowercase", doc.Kind, ownerID)
			}
		}
	}
	if doc.Kind == "ToolValve" || doc.Kind == "FunctionValve" {
		if doc.Metadata.Name != strings.ToLower(doc.Metadata.Name) {
			return fmt.Errorf("%s metadata.name %q must be lowercase", doc.Kind, doc.Metadata.Name)
		}
	}
	for _, field := range []string{"is_active", "is_global"} {
		if value, supplied := doc.Spec[field]; supplied && (doc.Kind == "Model" || doc.Kind == "Skill" || doc.Kind == "Function") {
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s spec.%s must be a boolean", doc.Kind, field)
			}
		}
	}
	return nil
}

type manifestPlan struct {
	Actions []planAction `json:"actions"`
}

type planAction struct {
	Action        string            `json:"action"`
	Kind          string            `json:"kind"`
	Name          string            `json:"name"`
	ID            string            `json:"id,omitempty"`
	Changes       []fieldChange     `json:"changes,omitempty"`
	GrantsAdded   []accessGrant     `json:"grants_added,omitempty"`
	GrantsRemoved []accessGrant     `json:"grants_removed,omitempty"`
	Desired       *manifestDocument `json:"-"`
	Current       *resourceState    `json:"-"`
	Handler       resourceHandler   `json:"-"`
}

type fieldChange struct {
	Field   string `json:"field"`
	Current any    `json:"current,omitempty"`
	Desired any    `json:"desired,omitempty"`
}

type manifestDependencies struct {
	requires   map[string]map[string]bool
	groupOwner map[string]string
}

func (d manifestDependencies) hasDeferred() bool { return len(d.requires) > 0 }

func (d *manifestDependencies) require(dependent string, owner string) {
	if d.requires[dependent] == nil {
		d.requires[dependent] = map[string]bool{}
	}
	d.requires[dependent][owner] = true
}

func (d manifestDependencies) documentPhases(docs []manifestDocument) ([][]int, error) {
	remaining := make(map[string]int, len(docs))
	for index, doc := range docs {
		remaining[doc.Kind+"/"+doc.Metadata.Name] = index
	}
	completed := map[string]bool{}
	var phases [][]int
	for len(remaining) > 0 {
		var phase []int
		for index, doc := range docs {
			key := doc.Kind + "/" + doc.Metadata.Name
			if _, ok := remaining[key]; !ok {
				continue
			}
			ready := true
			for owner := range d.requires[key] {
				if !completed[owner] {
					ready = false
					break
				}
			}
			if ready {
				phase = append(phase, index)
			}
		}
		if len(phase) == 0 {
			keys := make([]string, 0, len(remaining))
			for key := range remaining {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			return nil, fmt.Errorf("manifest dependency cycle involving %s", keys[0])
		}
		for _, index := range phase {
			key := docs[index].Kind + "/" + docs[index].Metadata.Name
			delete(remaining, key)
			completed[key] = true
		}
		phases = append(phases, phase)
	}
	return phases, nil
}

func (d manifestDependencies) resolveAppliedGroups(ctx context.Context, a *App, opts globalOptions, docs []manifestDocument, handler resourceHandler) error {
	resolved := map[string]resourceState{}
	for docIndex := range docs {
		if docs[docIndex].AccessGrants == nil {
			continue
		}
		for grantIndex := range docs[docIndex].AccessGrants {
			grant := docs[docIndex].AccessGrants[grantIndex]
			if grant.PrincipalType != "group" || grant.PrincipalID != "" {
				continue
			}
			selectorKind, selector := grantSelector(grant)
			owner, managed := d.groupOwner[selectorKind+"\x00"+selector]
			if !managed {
				continue
			}
			state, ok := resolved[owner]
			if !ok {
				var ownerDoc *manifestDocument
				for index := range docs {
					if docs[index].Kind+"/"+docs[index].Metadata.Name == owner {
						ownerDoc = &docs[index]
						break
					}
				}
				if ownerDoc == nil {
					return fmt.Errorf("manifest dependency owner %s was not found", owner)
				}
				current, err := handler.Lookup(ctx, a, opts, *ownerDoc)
				if err != nil {
					return err
				}
				if current == nil || current.ID == "" {
					return fmt.Errorf("manifest %s %s/%s invalid access_grants: group principal %q could not be resolved after apply", docs[docIndex].Source, docs[docIndex].Kind, docs[docIndex].Metadata.Name, selector)
				}
				state = *current
				resolved[owner] = state
			}
			docs[docIndex].AccessGrants[grantIndex] = grant.withPrincipalID(state.ID)
		}
		docs[docIndex].AccessGrants = normalizeAccessGrants(docs[docIndex].AccessGrants)
	}
	return nil
}

func ensureResolvedGroupGrants(docs []manifestDocument) error {
	for _, doc := range docs {
		for _, grant := range doc.AccessGrants {
			if grant.PrincipalType == "group" && grant.PrincipalID == "" {
				_, selector := grantSelector(grant)
				return fmt.Errorf("manifest %s %s/%s invalid access_grants: group principal %q could not be resolved after apply", doc.Source, doc.Kind, doc.Metadata.Name, selector)
			}
		}
	}
	return nil
}

func preflightManifestDependencies(ctx context.Context, docs []manifestDocument, handlers map[string]resourceHandler, resolver *principalResolver) (manifestDependencies, error) {
	dependencies := manifestDependencies{requires: map[string]map[string]bool{}, groupOwner: map[string]string{}}
	ownerStates := map[string][]resourceState{}
	for _, doc := range docs {
		ownerKind := ""
		switch doc.Kind {
		case "FunctionValve":
			ownerKind = "Function"
		case "ToolValve":
			ownerKind = "Tool"
		default:
			continue
		}
		sameSet := matchingOwnerDocuments(docs, ownerKind, doc.Metadata.Name)
		if len(sameSet) > 1 {
			return manifestDependencies{}, fmt.Errorf("manifest %s %s/%s owner %s/%s is ambiguous", doc.Source, doc.Kind, doc.Metadata.Name, ownerKind, doc.Metadata.Name)
		}
		states, ok := ownerStates[ownerKind]
		if !ok {
			ownerHandler, ok := handlers[ownerKind].(syncResourceHandler)
			if !ok {
				return manifestDependencies{}, fmt.Errorf("%s manifests do not support list or sync pruning", ownerKind)
			}
			var err error
			states, err = ownerHandler.List(ctx, resolver.app, resolver.opts)
			if err != nil {
				return manifestDependencies{}, err
			}
			ownerStates[ownerKind] = states
		}
		remote := matchingOwnerStates(states, doc.Metadata.Name)
		if len(remote) > 1 {
			return manifestDependencies{}, fmt.Errorf("manifest %s %s/%s owner %s/%s is ambiguous", doc.Source, doc.Kind, doc.Metadata.Name, ownerKind, doc.Metadata.Name)
		}
		if len(sameSet) == 0 && len(remote) == 0 {
			return manifestDependencies{}, fmt.Errorf("manifest %s %s/%s owner %s/%s could not be resolved", doc.Source, doc.Kind, doc.Metadata.Name, ownerKind, doc.Metadata.Name)
		}
		if len(sameSet) == 1 {
			dependencies.require(doc.Kind+"/"+doc.Metadata.Name, ownerKind+"/"+sameSet[0].Metadata.Name)
		}
	}

	for docIndex := range docs {
		if docs[docIndex].AccessGrants == nil {
			continue
		}
		for grantIndex := range docs[docIndex].AccessGrants {
			grant := docs[docIndex].AccessGrants[grantIndex]
			if grant.PrincipalID != "" || grant.PrincipalType == "user" {
				resolved, err := resolver.resolveGrant(ctx, docs[docIndex], grant)
				if err != nil {
					return manifestDependencies{}, err
				}
				docs[docIndex].AccessGrants[grantIndex] = resolved
				continue
			}
			selectorKind, selector := grantSelector(grant)
			groups, err := resolver.groups(ctx)
			if err != nil {
				return manifestDependencies{}, err
			}
			remote := matchingPrincipalGroups(groups, selectorKind, selector)
			if len(remote) > 1 {
				return manifestDependencies{}, fmt.Errorf("manifest %s %s/%s invalid access_grants: group principal %q is ambiguous", docs[docIndex].Source, docs[docIndex].Kind, docs[docIndex].Metadata.Name, selector)
			}
			sameSet := matchingGroupDocuments(docs, selectorKind, selector)
			if len(sameSet) > 1 {
				return manifestDependencies{}, fmt.Errorf("manifest %s %s/%s invalid access_grants: group principal %q is ambiguous", docs[docIndex].Source, docs[docIndex].Kind, docs[docIndex].Metadata.Name, selector)
			}
			if len(remote) == 1 {
				docs[docIndex].AccessGrants[grantIndex] = grant.withPrincipalID(remote[0].ID)
				continue
			}
			if len(sameSet) == 0 {
				return manifestDependencies{}, fmt.Errorf("manifest %s %s/%s invalid access_grants: group principal %q could not be resolved", docs[docIndex].Source, docs[docIndex].Kind, docs[docIndex].Metadata.Name, selector)
			}
			owner := "Group/" + sameSet[0].Metadata.Name
			dependencies.require(docs[docIndex].Kind+"/"+docs[docIndex].Metadata.Name, owner)
			dependencies.groupOwner[selectorKind+"\x00"+selector] = owner
		}
		docs[docIndex].AccessGrants = normalizeAccessGrants(docs[docIndex].AccessGrants)
	}
	return dependencies, nil
}

func matchingOwnerDocuments(docs []manifestDocument, kind string, selector string) []manifestDocument {
	var matches []manifestDocument
	for _, doc := range docs {
		if doc.Kind == kind && canonicalOwnerID(doc) == selector {
			matches = append(matches, doc)
		}
	}
	return matches
}

func matchingOwnerStates(states []resourceState, selector string) []resourceState {
	var matches []resourceState
	for _, state := range states {
		if state.ID == selector {
			matches = append(matches, state)
		}
	}
	return matches
}

func matchingGroupDocuments(docs []manifestDocument, selectorKind string, selector string) []manifestDocument {
	var matches []manifestDocument
	for _, doc := range docs {
		if doc.Kind != "Group" {
			continue
		}
		name := stringValue(doc.Spec["name"])
		id := stringValue(doc.Spec["id"])
		if selectorKind == "name" && name == selector || selectorKind == "ref" && (doc.Metadata.Name == selector || id == selector || name == selector) {
			matches = append(matches, doc)
		}
	}
	return matches
}

func groupStateMatches(state resourceState, desired manifestDocument) bool {
	desiredAliases := []string{desired.Metadata.Name, stringValue(desired.Spec["id"]), stringValue(desired.Spec["name"])}
	stateAliases := []string{state.ID, state.Name, stringValue(state.Spec["id"]), stringValue(state.Spec["name"])}
	for _, desiredAlias := range desiredAliases {
		if desiredAlias == "" {
			continue
		}
		for _, stateAlias := range stateAliases {
			if desiredAlias == stateAlias {
				return true
			}
		}
	}
	return false
}

func canonicalChannelSpec(spec map[string]any) map[string]any {
	normalized := copySpec(spec)
	if name, ok := normalized["name"].(string); ok {
		normalized["name"] = strings.ToLower(name)
	}
	return normalized
}

func groupSpecForCompare(spec map[string]any) map[string]any {
	normalized := copySpec(spec)
	delete(normalized, "id")
	return normalized
}

func buildManifestPlan(ctx context.Context, a *App, opts globalOptions, docs []manifestDocument, handlers map[string]resourceHandler, pruneKinds []string) (manifestPlan, error) {
	plan := manifestPlan{}
	resolved := map[string]string{}
	channelCreates := map[string]string{}
	ownerCreates := map[string]string{}
	for i := range docs {
		doc := docs[i]
		handler := handlers[doc.Kind]
		current, err := handler.Lookup(ctx, a, opts, doc)
		if err != nil {
			return manifestPlan{}, err
		}
		if current == nil {
			if doc.Kind == "Tool" || doc.Kind == "Function" {
				key := doc.Kind + "/" + canonicalOwnerID(doc)
				if owner, exists := ownerCreates[key]; exists {
					return manifestPlan{}, fmt.Errorf("manifests %s and %s create the same canonical owner %s", owner, doc.Metadata.Name, key)
				}
				ownerCreates[key] = doc.Metadata.Name
			}
			if doc.Kind == "Channel" {
				if name := strings.ToLower(stringValue(doc.Spec["name"])); name != "" {
					if owner, exists := channelCreates[name]; exists {
						return manifestPlan{}, fmt.Errorf("Channel manifests %s and %s create the same canonical name %q", owner, doc.Metadata.Name, name)
					}
					channelCreates[name] = doc.Metadata.Name
				}
			}
			plan.Actions = append(plan.Actions, planAction{Action: "create", Kind: doc.Kind, Name: doc.Metadata.Name, Desired: &docs[i], Handler: handler})
			continue
		}
		key := doc.Kind + "/" + current.ID
		if owner, exists := resolved[key]; exists {
			return manifestPlan{}, fmt.Errorf("manifests %s and %s resolve to the same remote %s", owner, doc.Metadata.Name, key)
		}
		resolved[key] = doc.Metadata.Name
		desiredSpec, currentSpec := doc.Spec, current.Spec
		switch doc.Kind {
		case "Channel":
			desiredSpec = canonicalChannelSpec(desiredSpec)
			currentSpec = canonicalChannelSpec(currentSpec)
		case "Group":
			desiredSpec = groupSpecForCompare(desiredSpec)
			currentSpec = groupSpecForCompare(currentSpec)
		case "Function", "Tool":
			currentSpec = functionSpecForCompare(desiredSpec, currentSpec, doc.Kind)
		case "Model":
			desiredSpec = normalizeModelSpecForCompare(desiredSpec)
			currentSpec = normalizeModelSpecForCompare(currentSpec)
		}
		changes := diffSpec(desiredSpec, currentSpec)
		if len(changes) > 0 {
			plan.Actions = append(plan.Actions, planAction{Action: "update", Kind: doc.Kind, Name: doc.Metadata.Name, ID: current.ID, Changes: changes, Desired: &docs[i], Current: current, Handler: handler})
		}
		grantsChanged := false
		if doc.AccessGrants != nil {
			added, removed := diffGrants(doc.AccessGrants, current.AccessGrants)
			grantsChanged = len(added) > 0 || len(removed) > 0
			if grantsChanged {
				plan.Actions = append(plan.Actions, planAction{Action: "replace-grants", Kind: doc.Kind, Name: doc.Metadata.Name, ID: current.ID, GrantsAdded: added, GrantsRemoved: removed, Desired: &docs[i], Current: current, Handler: handler})
			}
		}
		if len(changes) == 0 && !grantsChanged {
			plan.Actions = append(plan.Actions, planAction{Action: "unchanged", Kind: doc.Kind, Name: doc.Metadata.Name, ID: current.ID, Desired: &docs[i], Current: current, Handler: handler})
		}
	}
	for _, kind := range pruneKinds {
		handler, ok := handlers[kind].(syncResourceHandler)
		if !ok {
			return manifestPlan{}, fmt.Errorf("%s manifests do not support list or sync pruning", kind)
		}
		states, err := handler.List(ctx, a, opts)
		if err != nil {
			return manifestPlan{}, err
		}
		for i := range states {
			state := states[i]
			if _, retained := resolved[kind+"/"+state.ID]; !retained {
				plan.Actions = append(plan.Actions, planAction{Action: "delete", Kind: kind, Name: firstNonEmpty(state.Name, state.ID), ID: state.ID, Current: &states[i], Handler: handler})
			}
		}
	}
	sort.SliceStable(plan.Actions, func(i, j int) bool {
		left, right := plan.Actions[i], plan.Actions[j]
		leftResource := left.Kind + "/" + left.Name
		rightResource := right.Kind + "/" + right.Name
		if leftResource != rightResource {
			return leftResource < rightResource
		}
		if left.Action == "update" && right.Action == "replace-grants" {
			return true
		}
		if left.Action == "replace-grants" && right.Action == "update" {
			return false
		}
		return left.Action < right.Action
	})
	return plan, validateManifestPlan(plan)
}

func executeManifestPlan(ctx context.Context, a *App, opts globalOptions, plan manifestPlan, workflow string) error {
	if err := validateManifestPlan(plan); err != nil {
		return err
	}
	latest := map[string]*resourceState{}
	managedACL := map[string]planAction{}
	for _, action := range plan.Actions {
		key := action.Kind + "/" + action.Name
		if action.Desired != nil && action.Desired.AccessGrants != nil && action.Action != "unchanged" {
			managedACL[key] = action
		}
		switch action.Action {
		case "unchanged":
			continue
		case "create":
			state, err := action.Handler.Create(ctx, a, opts, *action.Desired)
			if err != nil {
				return fmt.Errorf("create %s/%s: %w", action.Kind, action.Name, err)
			}
			if state != nil {
				latest[key] = state
				if action.Desired.AccessGrants != nil {
					updated, err := replaceActionGrants(ctx, a, opts, action, *state)
					if err != nil {
						return err
					}
					latest[key] = updated
				}
			}
		case "update":
			updated, err := action.Handler.Update(ctx, a, opts, *action.Current, *action.Desired)
			if err != nil {
				return fmt.Errorf("update %s/%s: %w", action.Kind, action.Name, err)
			}
			latest[key] = updated
		case "replace-grants":
			updated, err := replaceActionGrants(ctx, a, opts, action, *action.Current)
			if err != nil {
				return err
			}
			latest[key] = updated
		case "delete":
			if workflow != "sync" {
				continue
			}
			syncHandler, ok := action.Handler.(syncResourceHandler)
			if !ok {
				return fmt.Errorf("delete %s/%s: %s manifests do not support delete or sync pruning", action.Kind, action.Name, action.Kind)
			}
			if err := syncHandler.Delete(ctx, a, opts, *action.Current); err != nil {
				return fmt.Errorf("delete %s/%s: %w", action.Kind, action.Name, err)
			}
		}
	}
	// Each handler returns post-write readback. Check the last state, not an
	// intermediate ACL write, including content-only actions with managed ACLs.
	for key, action := range managedACL {
		state := latest[key]
		if state == nil || !grantsEqual(action.Desired.AccessGrants, state.AccessGrants) {
			return fmt.Errorf("final access grants did not converge for %s", key)
		}
	}
	return nil
}

func replaceActionGrants(ctx context.Context, a *App, opts globalOptions, action planAction, target resourceState) (*resourceState, error) {
	grantHandler, ok := action.Handler.(grantResourceHandler)
	if !ok {
		return nil, fmt.Errorf("replace grants for %s/%s: access grants are unsupported for %s manifests", action.Kind, action.Name, action.Kind)
	}
	updated, err := grantHandler.UpdateAccessGrants(ctx, a, opts, target, action.Desired.AccessGrants)
	if err != nil {
		return nil, fmt.Errorf("replace grants for %s/%s: %w", action.Kind, action.Name, err)
	}
	if updated != nil && !grantsEqual(action.Desired.AccessGrants, updated.AccessGrants) {
		return nil, fmt.Errorf("server filtered access grants for %s/%s", action.Kind, action.Name)
	}
	return updated, nil
}

func validateManifestPlan(plan manifestPlan) error {
	retained, deleted := map[string]bool{}, map[string]bool{}
	for _, action := range plan.Actions {
		if action.Kind == "TerminalServerConnection" && (action.Action == "create" || action.Action == "update") {
			var currentSpec map[string]any
			if action.Current != nil {
				currentSpec = action.Current.Spec
			}
			if _, err := (terminalServerConnectionHandler{}).connectionFromManifest(currentSpec, *action.Desired); err != nil {
				return fmt.Errorf("%s %s/%s: %w", action.Action, action.Kind, action.Name, err)
			}
		}
		if (action.Action == "create" || action.Action == "update") && (action.Kind == "Tool" || action.Kind == "Function" || action.Kind == "Prompt" || action.Kind == "Group" || action.Kind == "Knowledge" || action.Kind == "Skill" || action.Kind == "Channel") {
			// Use the same native form requirements as Create/Update before any
			// action (or dependency phase) is allowed to mutate resources.
			if _, err := (endpointHandler{kind: action.Kind}).manifestPayload(*action.Desired, action.Current); err != nil {
				return fmt.Errorf("%s %s/%s: %w", action.Action, action.Kind, action.Name, err)
			}
		}
		id := action.ID
		if action.Current != nil {
			id = firstNonEmpty(action.Current.ID, id)
		}
		if id == "" {
			continue
		}
		key := action.Kind + "/" + id
		if action.Action == "delete" {
			deleted[key] = true
		} else {
			retained[key] = true
		}
		if deleted[key] && retained[key] {
			return fmt.Errorf("conflicting manifest plan retains and deletes %s", key)
		}
	}
	return nil
}

func writePlan(w io.Writer, plan manifestPlan, output string) error {
	if output == "json" {
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(plan)
	}
	if output != "" && output != "table" {
		return fmt.Errorf("unsupported output format %q", output)
	}
	if len(plan.Actions) == 0 {
		_, err := fmt.Fprintln(w, "No changes")
		return err
	}
	for _, action := range plan.Actions {
		line := strings.ToUpper(action.Action) + " " + action.Kind + "/" + action.Name
		if action.ID != "" {
			line += " id=" + action.ID
		}
		if len(action.Changes) > 0 {
			fields := make([]string, 0, len(action.Changes))
			for _, change := range action.Changes {
				fields = append(fields, change.Field)
			}
			line += " fields=" + strings.Join(fields, ",")
		}
		if len(action.GrantsAdded) > 0 || len(action.GrantsRemoved) > 0 {
			line += fmt.Sprintf(" grants=+%d,-%d", len(action.GrantsAdded), len(action.GrantsRemoved))
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

type syncScopeSpec struct {
	name string
	kind string
}

var canonicalSyncScopes = []syncScopeSpec{
	{name: "channels", kind: "Channel"},
	{name: "functions", kind: "Function"},
	{name: "groups", kind: "Group"},
	{name: "knowledge", kind: "Knowledge"},
	{name: "models", kind: "Model"},
	{name: "prompts", kind: "Prompt"},
	{name: "skills", kind: "Skill"},
	{name: "tools", kind: "Tool"},
}

func syncScopeKinds(action string, scope string) ([]string, error) {
	if action != "sync" {
		return nil, nil
	}
	if strings.TrimSpace(scope) == "" {
		return nil, errors.New("manifests sync requires --scope knowledge|models|prompts|tools|skills|functions|groups|channels|all")
	}
	if scope == "all" {
		kinds := make([]string, 0, len(canonicalSyncScopes))
		for _, entry := range canonicalSyncScopes {
			kinds = append(kinds, entry.kind)
		}
		return kinds, nil
	}
	for _, entry := range canonicalSyncScopes {
		if entry.name == scope {
			return []string{entry.kind}, nil
		}
	}
	return nil, fmt.Errorf("unsupported sync scope %q", scope)
}

func validateAccessGrants(grants []accessGrant, allowSelectors bool) ([]accessGrant, error) {
	validated := make([]accessGrant, 0, len(grants))
	for _, grant := range grants {
		grant.PrincipalType = strings.TrimSpace(grant.PrincipalType)
		grant.PrincipalID = strings.TrimSpace(grant.PrincipalID)
		grant.PrincipalRef = strings.TrimSpace(grant.PrincipalRef)
		grant.PrincipalEmail = strings.TrimSpace(grant.PrincipalEmail)
		grant.PrincipalName = strings.TrimSpace(grant.PrincipalName)
		grant.Permission = strings.TrimSpace(grant.Permission)
		if grant.PrincipalType != "user" && grant.PrincipalType != "group" {
			return nil, errors.New("only user and group grant principal types are supported")
		}
		if allowSelectors {
			selectors := 0
			for _, selector := range []string{grant.PrincipalID, grant.PrincipalRef, grant.PrincipalEmail, grant.PrincipalName} {
				if selector != "" {
					selectors++
				}
			}
			if selectors == 0 {
				return nil, errors.New("exactly one principal selector is required")
			}
			if selectors > 1 {
				return nil, errors.New("only one principal selector is allowed")
			}
			if grant.PrincipalEmail != "" && grant.PrincipalType != "user" {
				return nil, errors.New("principal_email is only supported for user grants")
			}
			if refType, refValue, ok := splitPrincipalRef(grant.PrincipalRef); ok {
				if refValue == "" {
					return nil, errors.New("principal_ref selector is required")
				}
				if refType != grant.PrincipalType {
					return nil, fmt.Errorf("principal_ref type %q does not match principal_type %q", refType, grant.PrincipalType)
				}
			}
		} else {
			if grant.PrincipalRef != "" || grant.PrincipalEmail != "" || grant.PrincipalName != "" {
				return nil, errors.New("principal_ref, principal_email, and principal_name are only supported in manifests")
			}
			if grant.PrincipalID == "" {
				return nil, errors.New("principal_id is required")
			}
		}
		if grant.Permission != "read" && grant.Permission != "write" {
			return nil, errors.New("only read and write permissions are supported")
		}
		validated = append(validated, grant)
	}
	return normalizeAccessGrants(validated), nil
}

func normalizeAccessGrants(grants []accessGrant) []accessGrant {
	seen := map[string]accessGrant{}
	var unresolved []accessGrant
	for _, grant := range grants {
		if grant.PrincipalID == "" {
			unresolved = append(unresolved, grant)
			continue
		}
		grant = grant.withPrincipalID(grant.PrincipalID)
		key := grant.PrincipalType + "\x00" + grant.PrincipalID + "\x00" + grant.Permission
		seen[key] = grant
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]accessGrant, 0, len(keys)+len(unresolved))
	for _, key := range keys {
		result = append(result, seen[key])
	}
	result = append(result, unresolved...)
	return result
}

func (r *principalResolver) resolveDocuments(ctx context.Context, docs []manifestDocument) error {
	for docIndex := range docs {
		if docs[docIndex].AccessGrants == nil {
			continue
		}
		for grantIndex := range docs[docIndex].AccessGrants {
			grant, err := r.resolveGrant(ctx, docs[docIndex], docs[docIndex].AccessGrants[grantIndex])
			if err != nil {
				return err
			}
			docs[docIndex].AccessGrants[grantIndex] = grant
		}
		docs[docIndex].AccessGrants = normalizeAccessGrants(docs[docIndex].AccessGrants)
	}
	return nil
}

func (r *principalResolver) resolveGrant(ctx context.Context, doc manifestDocument, grant accessGrant) (accessGrant, error) {
	if grant.PrincipalID != "" {
		return grant.withPrincipalID(grant.PrincipalID), nil
	}
	selectorKind, selector := grantSelector(grant)
	if selector == "" {
		return grant, fmt.Errorf("manifest %s %s/%s invalid access_grants: exactly one principal selector is required", doc.Source, doc.Kind, doc.Metadata.Name)
	}
	var resolvedID string
	var err error
	switch grant.PrincipalType {
	case "user":
		resolvedID, err = r.resolveUserID(ctx, selectorKind, selector)
	case "group":
		resolvedID, err = r.resolveGroupID(ctx, selectorKind, selector)
	default:
		err = fmt.Errorf("unsupported principal_type %q", grant.PrincipalType)
	}
	if err != nil {
		return grant, fmt.Errorf("manifest %s %s/%s invalid access_grants: %w", doc.Source, doc.Kind, doc.Metadata.Name, err)
	}
	return grant.withPrincipalID(resolvedID), nil
}

func (r *principalResolver) resolveUserID(ctx context.Context, selectorKind string, selector string) (string, error) {
	users, err := r.users(ctx)
	if err != nil {
		return "", err
	}
	if selectorKind == "ref" {
		for _, user := range users {
			if user.ID == selector {
				return user.ID, nil
			}
		}
	}
	var matches []principalUser
	for _, user := range users {
		switch selectorKind {
		case "email":
			if user.Email == selector {
				matches = append(matches, user)
			}
		case "name":
			if user.Name == selector {
				matches = append(matches, user)
			}
		case "ref":
			if user.Email == selector || user.Name == selector {
				matches = append(matches, user)
			}
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("user principal %q could not be resolved", selector)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("user principal %q is ambiguous", selector)
	}
	return matches[0].ID, nil
}

func (r *principalResolver) resolveGroupID(ctx context.Context, selectorKind string, selector string) (string, error) {
	groups, err := r.groups(ctx)
	if err != nil {
		return "", err
	}
	matches := matchingPrincipalGroups(groups, selectorKind, selector)
	if len(matches) == 0 {
		return "", fmt.Errorf("group principal %q could not be resolved", selector)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("group principal %q is ambiguous", selector)
	}
	return matches[0].ID, nil
}

func matchingPrincipalGroups(groups []principalGroup, selectorKind string, selector string) []principalGroup {
	var matches []principalGroup
	for _, group := range groups {
		switch selectorKind {
		case "name":
			if group.Name == selector {
				matches = append(matches, group)
			}
		case "ref":
			if group.ID == selector || group.Name == selector {
				matches = append(matches, group)
			}
		}
	}
	return matches
}

func (r *principalResolver) users(ctx context.Context) ([]principalUser, error) {
	if r.userCache != nil {
		return r.userCache, nil
	}
	objects, err := r.app.listAllResources(ctx, r.opts, "/api/v1/users/")
	if err != nil {
		return nil, err
	}
	users := make([]principalUser, 0, len(objects))
	for _, object := range objects {
		users = append(users, principalUser{ID: stringValue(object["id"]), Name: stringValue(object["name"]), Email: stringValue(object["email"])})
	}
	r.userCache = users
	return users, nil
}

func (r *principalResolver) groups(ctx context.Context) ([]principalGroup, error) {
	if r.groupCache != nil {
		return r.groupCache, nil
	}
	objects, err := r.app.listAllResources(ctx, r.opts, "/api/v1/groups/")
	if err != nil {
		return nil, err
	}
	groups := make([]principalGroup, 0, len(objects))
	for _, object := range objects {
		groups = append(groups, principalGroup{ID: stringValue(object["id"]), Name: stringValue(object["name"])})
	}
	r.groupCache = groups
	return groups, nil
}

func grantSelector(grant accessGrant) (string, string) {
	if grant.PrincipalEmail != "" {
		return "email", grant.PrincipalEmail
	}
	if grant.PrincipalName != "" {
		return "name", grant.PrincipalName
	}
	if grant.PrincipalRef != "" {
		_, value, _ := splitPrincipalRef(grant.PrincipalRef)
		return "ref", value
	}
	return "", ""
}

func splitPrincipalRef(ref string) (string, string, bool) {
	prefix, value, ok := strings.Cut(ref, ":")
	if !ok {
		return "", ref, false
	}
	prefix = strings.TrimSpace(prefix)
	value = strings.TrimSpace(value)
	if prefix != "user" && prefix != "group" {
		return "", ref, false
	}
	return prefix, value, true
}

func diffGrants(desired []accessGrant, current []accessGrant) ([]accessGrant, []accessGrant) {
	desired = normalizeAccessGrants(desired)
	current = normalizeAccessGrants(current)
	desiredSet := map[string]accessGrant{}
	currentSet := map[string]accessGrant{}
	for _, grant := range desired {
		desiredSet[grant.PrincipalType+"\x00"+grant.PrincipalID+"\x00"+grant.Permission] = grant
	}
	for _, grant := range current {
		currentSet[grant.PrincipalType+"\x00"+grant.PrincipalID+"\x00"+grant.Permission] = grant
	}
	var added, removed []accessGrant
	for key, grant := range desiredSet {
		if _, ok := currentSet[key]; !ok {
			added = append(added, grant)
		}
	}
	for key, grant := range currentSet {
		if _, ok := desiredSet[key]; !ok {
			removed = append(removed, grant)
		}
	}
	sortAccessGrants(added)
	sortAccessGrants(removed)
	return added, removed
}

func grantsEqual(left []accessGrant, right []accessGrant) bool {
	added, removed := diffGrants(left, right)
	return len(added) == 0 && len(removed) == 0
}

func sortAccessGrants(grants []accessGrant) {
	sort.Slice(grants, func(i, j int) bool {
		left := grants[i].PrincipalType + "/" + grants[i].PrincipalID + "/" + grants[i].Permission
		right := grants[j].PrincipalType + "/" + grants[j].PrincipalID + "/" + grants[j].Permission
		return left < right
	})
}

func decodeAccessGrants(value any) ([]accessGrant, error) {
	if value == nil {
		return nil, nil
	}
	switch typed := value.(type) {
	case []accessGrant:
		if typed == nil {
			return nil, nil
		}
		grants := make([]accessGrant, 0, len(typed))
		for _, item := range typed {
			grant, err := validateServerAccessGrant(item)
			if err != nil {
				return nil, err
			}
			grants = append(grants, grant)
		}
		return grants, nil
	case []map[string]any:
		if typed == nil {
			return nil, nil
		}
		grants := make([]accessGrant, 0, len(typed))
		for _, item := range typed {
			grant, err := decodeServerAccessGrant(item)
			if err != nil {
				return nil, err
			}
			grants = append(grants, grant)
		}
		return grants, nil
	case []any:
		if typed == nil {
			return nil, nil
		}
		grants := make([]accessGrant, 0, len(typed))
		for _, item := range typed {
			switch entry := item.(type) {
			case accessGrant:
				grant, err := validateServerAccessGrant(entry)
				if err != nil {
					return nil, err
				}
				grants = append(grants, grant)
			case map[string]any:
				grant, err := decodeServerAccessGrant(entry)
				if err != nil {
					return nil, err
				}
				grants = append(grants, grant)
			default:
				return nil, errors.New("access grant entry must be an object")
			}
		}
		return grants, nil
	default:
		return nil, errors.New("access_grants must be an array")
	}
}

func decodeServerAccessGrant(obj map[string]any) (accessGrant, error) {
	if obj == nil {
		return accessGrant{}, errors.New("access grant entry must be an object")
	}
	for _, forbidden := range []string{"principal_ref", "principal_email", "principal_name"} {
		if _, exists := obj[forbidden]; exists {
			return accessGrant{}, fmt.Errorf("server access grant cannot contain local selector field %q", forbidden)
		}
	}
	readRequired := func(field string) (string, error) {
		raw, ok := obj[field]
		if !ok || raw == nil {
			return "", fmt.Errorf("access grant field %q is required", field)
		}
		text, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("access grant field %q must be a string", field)
		}
		return text, nil
	}
	var grant accessGrant
	var err error
	if grant.PrincipalType, err = readRequired("principal_type"); err != nil {
		return accessGrant{}, err
	}
	if grant.PrincipalID, err = readRequired("principal_id"); err != nil {
		return accessGrant{}, err
	}
	if grant.Permission, err = readRequired("permission"); err != nil {
		return accessGrant{}, err
	}
	return validateServerAccessGrant(grant)
}

func validateServerAccessGrant(grant accessGrant) (accessGrant, error) {
	if grant.PrincipalRef != "" || grant.PrincipalEmail != "" || grant.PrincipalName != "" {
		return accessGrant{}, errors.New("server access grant cannot contain local selector fields")
	}
	if grant.PrincipalType != "user" && grant.PrincipalType != "group" {
		return accessGrant{}, fmt.Errorf("invalid access grant principal_type %q", grant.PrincipalType)
	}
	if strings.TrimSpace(grant.PrincipalID) == "" {
		return accessGrant{}, errors.New(`access grant field "principal_id" must be a non-empty string`)
	}
	if grant.Permission != "read" && grant.Permission != "write" {
		return accessGrant{}, fmt.Errorf("invalid access grant permission %q", grant.Permission)
	}
	return grant, nil
}

func diffSpec(desired map[string]any, current map[string]any) []fieldChange {
	changes := make([]fieldChange, 0)
	fields := make([]string, 0, len(desired))
	for field := range desired {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		if !jsonEqual(desired[field], current[field]) {
			changes = append(changes, fieldChange{Field: field, Current: current[field], Desired: desired[field]})
		}
	}
	return changes
}

func jsonEqual(left any, right any) bool {
	var leftNorm, rightNorm any
	leftBody, _ := json.Marshal(left)
	rightBody, _ := json.Marshal(right)
	_ = json.Unmarshal(leftBody, &leftNorm)
	_ = json.Unmarshal(rightBody, &rightNorm)
	return reflect.DeepEqual(leftNorm, rightNorm)
}

func modelManagedSpec(object map[string]any) map[string]any {
	spec := map[string]any{}
	for _, field := range []string{"id", "base_model_id", "name", "meta", "params", "is_active"} {
		if value, ok := object[field]; ok {
			spec[field] = value
		}
	}
	return spec
}

func normalizeModelSpecForCompare(spec map[string]any) map[string]any {
	normalized := copySpec(spec)
	meta, ok := normalized["meta"].(map[string]any)
	if !ok {
		return normalized
	}
	metaCopy := copySpec(meta)
	for _, key := range []string{"capabilities", "description", "knowledge", "profile_image_url", "background_image_url", "i18n", "voice", "voice_avatar"} {
		if value, ok := metaCopy[key]; ok && value == nil {
			delete(metaCopy, key)
		}
	}
	normalized["meta"] = metaCopy
	return normalized
}

func functionSpecForCompare(desired map[string]any, current map[string]any, kind string) map[string]any {
	desiredMeta, ok := desired["meta"].(map[string]any)
	if _, supplied := desired["meta"]; supplied && !ok {
		return current
	}
	currentMeta, ok := current["meta"].(map[string]any)
	if !ok {
		return current
	}
	normalizedCurrent := copySpec(current)
	normalizedMeta := copySpec(currentMeta)
	// Source manifests are server-derived unless explicitly managed. Form
	// defaults must not turn an explicitly empty meta object into perpetual drift.
	if _, managed := desiredMeta["manifest"]; !managed {
		delete(normalizedMeta, "manifest")
	}
	if _, managed := desiredMeta["description"]; !managed && normalizedMeta["description"] == nil {
		delete(normalizedMeta, "description")
	}
	if _, managed := desiredMeta["has_user_valves"]; !managed && normalizedMeta["has_user_valves"] == false {
		delete(normalizedMeta, "has_user_valves")
	}
	if _, managed := desiredMeta["i18n"]; !managed && normalizedMeta["i18n"] == nil {
		delete(normalizedMeta, "i18n")
	}
	if kind == "Function" {
		if _, managed := desiredMeta["toggle"]; !managed {
			delete(normalizedMeta, "toggle")
		}
	}
	normalizedCurrent["meta"] = normalizedMeta
	return normalizedCurrent
}

func managedSpec(object map[string]any, fields []string) map[string]any {
	if len(fields) == 0 {
		return object
	}
	spec := map[string]any{}
	for _, field := range fields {
		if value, ok := object[field]; ok {
			spec[field] = value
		}
	}
	return spec
}

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func copySpec(spec map[string]any) map[string]any {
	copy := make(map[string]any, len(spec))
	for key, value := range spec {
		copy[key] = value
	}
	return copy
}
