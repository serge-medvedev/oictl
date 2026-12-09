package cli

import (
	"fmt"
	"strings"
)

// Current input contracts and examples used by command help.
type jsonInputHelp struct {
	usage, input, examples string
}

const jsonBodySources = `  Sources: --data JSON | --file PATH (choose one).
  --file reads stdin when PATH is -. --data is literal text,
  not @file expansion. Repeated scalar options retain the last value.
`

var jsonInputReferences = map[string]jsonInputHelp{
	"manifests diff":   {"manifests diff (--file PATH[,PATH...] | --directory DIR[,DIR...])", manifestInputHelp, manifestExamples},
	"manifests apply":  {"manifests apply (--file PATH[,PATH...] | --directory DIR[,DIR...]) [--dry-run]", manifestInputHelp, manifestExamples},
	"manifests sync":   {"manifests sync (--file PATH[,PATH...] | --directory DIR[,DIR...]) --scope SCOPE [--dry-run] [--yes]", manifestInputHelp, manifestExamples},
	"api":              {"api <endpoint> [--method METHOD] [--header NAME:VALUE] [--api-key-header NAME]", "  Optional request body. The endpoint defines its request fields.\n  The CLI forwards bytes unchanged. --method defaults to GET and is sent verbatim.\n  Repeated --header values set request headers. --api-key-header selects the credential header.\n  Set the connection with --base-url or OPEN_WEBUI_URL, --token or OPEN_WEBUI_API_KEY, or a profile.\n  Example JSON for --method POST /api/v1/auths/signin:", "{\"email\":\"user@example.com\",\"password\":\"example-password\"}"},
	"functions create": {"functions create", functionFieldsHelp, functionExample},
	"functions update": {"functions update <function-id>", functionFieldsHelp, functionExample},
	"functions sync":   {"functions sync --yes", "  Required object with a functions array of complete function records.\n  --yes is required. Omitted remote functions are removed. An empty functions array clears the inventory.\n  Each record requires id, name, type, content, meta, created_at, and updated_at.\n  user_id is nullable. is_active and is_global are booleans. valves is a nullable object.\n  The server validates the Python class and replaces inventory state.", "{\"functions\":[{\"id\":\"example_function\",\"name\":\"Example Function\",\"type\":\"pipe\",\"content\":\"class Pipe:\\n    def pipe(self, body: dict):\\n        return 'Example'\\n\",\"meta\":{},\"created_at\":0,\"updated_at\":0}]}"},
	"functions valves update": {"functions valves update <function-id>", `  Required valve-values JSON object. Keys/types/requiredness/defaults are
  resource-defined by the function's valve schema. Inspect separately:
  oictl functions valves spec <function-id>
  Server removes null values and stores explicitly supplied validated values.
  No universal valve fields. Empty-object example is illustrative for a resource
  with no required valves; it is not a guarantee for every function.`, `{}`},
	"functions valves user update": {"functions valves user update <function-id>", `  Required valve-values JSON object for the authenticated user's function
  user valves. Keys/types/defaults are resource-defined; no positional user ID.
  Inspect separately: oictl functions valves user spec <function-id>
  Server removes null values and stores explicitly supplied validated values.
  Example is illustrative for a resource with no required user valves.`, `{}`},
	"skills create": {"skills create", skillCreateHelp, skillExample + "\n" + skillPackageExample},
	"skills update": {"skills update <skill-id>", skillUpdateHelp, skillUpdateExamples},
	"skills access-update": {"skills access-update <skill-id>", `  Required JSON object with required access_grants:array of grant objects.
  This replaces grants only, not the full skill form.` + nativeGrantsHelp, `{"access_grants":[]}`},
	"tools create": {"tools create", toolFieldsHelp, toolExample},
	"tools update": {"tools update <tool-id>", toolFieldsHelp, toolExample},
	"tools access-update": {"tools access-update <tool-id>", `  Required JSON object with required access_grants:array of grant objects.
  Replaces grants only, not tool source/metadata.` + nativeGrantsHelp, `{"access_grants":[]}`},
	"tools load-url": {"tools load-url", `  Required JSON object: url:string required, server validates an HTTP(S) URL.
  Server fetches tool source from it. No positional URL or field defaults.`, `{"url":"https://tools.example.com/example.py"}`},
	"tools valves update": {"tools valves update <tool-id>", `  Required valve-values JSON object. Keys/types/requiredness/defaults belong
  to the selected tool's resource-defined valve schema. Inspect separately:
  oictl tools valves spec <tool-id>
  Server removes null values and stores explicitly supplied validated values.
  Example is illustrative for a tool with no required valves, not a fixed schema.`, `{}`},
	"providers openai config update": {"providers openai config update", openAIConfigHelp, openAIConfigExample},
	"providers ollama config update": {"providers ollama config update", ollamaConfigHelp, ollamaConfigExample},
	"providers openai verify": {"providers openai verify", `  JSON object with required url:string and key:string; optional nullable
  config:object, default null (treated as {}). CLI permits no body; upstream
  requires this verification form, NOT the OPENAI_API_CONFIGS envelope.
` + openAIOptionsHelp, `{"url":"https://provider.example.com/v1","key":"example-key","config":{}}`},
	"providers ollama verify": {"providers ollama verify", `  JSON object with required url:string; key:optional nullable string=null.
  CLI permits no body; upstream requires this connection verification object.
  Supply the connection directly; no OLLAMA_API_CONFIGS envelope.`, `{"url":"https://ollama.example.com","key":null}`},
	"providers openai request": {"providers openai request <path> [--method METHOD] [--header NAME:VALUE] [--stream]", `  Optional JSON body forwarded to the selected OpenAI-compatible endpoint. Endpoint and
  HTTP method own root shape/fields/defaults; no universal fixed schema.
  --method defaults GET. Supply the method with --method.
  --stream enables the existing streaming response path; headers may repeat.
  Illustrative --method POST chat/completions body: required model:string,
  messages:array of message objects with role:string and content:string for this
  simple text example; additional message shapes/options belong to the provider.`, `{"model":"example-model","messages":[{"role":"user","content":"Hello"}],"stream":false}`},
	"providers ollama request": {"providers ollama request <path> [--method METHOD] [--header NAME:VALUE] [--stream]", `  Optional JSON body forwarded to the selected Ollama-compatible endpoint. Endpoint and
  HTTP method own input types/requiredness/defaults, not a universal CLI schema.
  --method defaults GET; no positional METHOD. --stream uses streaming output.
  Illustrative --method POST api/generate body: model:string required;
  prompt:string and stream:boolean are endpoint options (server stream default true).`, `{"model":"example-model","prompt":"Hello","stream":false}`},
	"channels create": {"channels create", channelFieldsHelp + `
  Creation also accepts type:optional nullable string, default null.
  type "group" or "dm" uses user_ids/group_ids to populate membership; dm needs
  user_ids. Standard channels (null type) require admin. Name is lowercased.`, `{"name":"example-channel","description":"Examples","is_private":false}`},
	"channels update": {"channels update <channel-id>", channelFieldsHelp + `
  Full replacement: omitted name becomes ""; description/is_private/data/meta
  become null. Omitted/null access_grants preserves grants; [] clears them.
  type is creation-only and not changed by this form.`, `{"name":"example-channel","description":"Updated examples","is_private":false}`},
	"channels members add": {"channels members add <channel-id>", `  Required JSON object. user_ids and group_ids:optional arrays of strings,
  each server default []. Adds the listed users and members of listed groups;
  omission adds nobody for that selector. No nullable fields in this form.`, `{"user_ids":["user-a"],"group_ids":[]}`},
	"channels members remove": {"channels members remove <channel-id>", `  Required JSON object. user_ids:optional array of strings, server default [].
  Removes listed users; omission does not select all members. No group_ids field.`, `{"user_ids":["user-a"]}`},
	"channels members active": {"channels members active <channel-id>", "  Required JSON object with is_active:boolean.\n  This changes the current user membership activity.", "{\"is_active\":true}"},
	"channels messages post": {"channels messages post <channel-id>", `  Required JSON object with content:string (required).
  Optional nullable strings, default null: temp_id, reply_to_id, parent_id.
  Optional nullable free-form objects, default null: data and meta.
  parent_id selects a thread; reply_to_id selects a quoted message.
  data.files, when supplied, is an array of file objects with id:string.
  Server assigns message identity/timestamps; those are not required input.`, `{"content":"Example message","data":{"files":[]},"parent_id":null}`},
	"channels reactions add":    {"channels reactions add <channel-id> <message-id>", "  Required JSON object with name:string.", "{\"name\":\"thumbsup\"}"},
	"channels reactions remove": {"channels reactions remove <channel-id> <message-id>", "  Required JSON object with name:string.", "{\"name\":\"thumbsup\"}"},
	"webhooks channels create":  {"webhooks channels create <channel-id>", channelWebhookHelp, `{"name":"Example webhook","profile_image_url":null}`},
	"webhooks channels ensure":  {"webhooks channels ensure <channel-id> --name NAME", "  --name selects an existing webhook by exact name. Multiple matches fail.\n  If no match exists, provide a JSON creation object whose name matches --name.\n  The CLI reads creation input only when it needs to create the webhook.", "{\"name\":\"Example webhook\",\"profile_image_url\":null}"},
	"webhooks channels update":  {"webhooks channels update <channel-id> <webhook-id>", channelWebhookHelp + "\n  This is a replacement form. Omitted image resets to null.", `{"name":"Updated webhook","profile_image_url":null}`},
	"webhooks events create": {"webhooks events create", `  Required JSON object: url:string required; name:optional nullable string,
  default null; enabled:optional boolean, default true.
` + eventWebhookFieldsHelp, `{"name":"Example events","url":"https://hooks.example.com/events","enabled":true,"events":["*"],"targets":[{"type":"user","id":"user-a"}]}`},
	"webhooks events update": {"webhooks events update <webhook-id>", `  Required JSON object. All fields optional nullable, default null:
  name:string, url:string, enabled:boolean, events:array, targets:array.
  Omitted fields retain existing values; explicit null is applied:
  enabled:null becomes false, url:null becomes "", name:null resets the name.
` + eventWebhookFieldsHelp, `{"enabled":false,"events":["*"],"targets":null}`},
	"groups create":       {"groups create", groupFieldsHelp, `{"name":"Example Team","description":"Example group","permissions":{"workspace":{"models":true}}}`},
	"groups update":       {"groups update <group-id>", groupFieldsHelp, `{"name":"Example Team","description":"Updated group","permissions":{"workspace":{"models":true}}}`},
	"groups users add":    {"groups users add <group-id>", groupMembersHelp, `{"user_ids":["user-a","user-b"]}`},
	"groups users remove": {"groups users remove <group-id>", groupMembersHelp, `{"user_ids":["user-a"]}`},
	"users update": {"users update <user-id>", `  Required JSON object. Optional nullable strings, all default null:
  role, name, email, profile_image_url, password. Omitted/null values preserve
  existing values; empty password also preserves it. Nonempty password changes
  it under server password policy. Email is lowercased; profile URLs validated.
  Role is an unconstrained form string, not a CLI enum.`, `{"name":"Updated Example User","role":"user"}`},
	"users settings update": {"users settings update [--allow-sensitive-ui-keys]", `  Required JSON settings object. ui:optional nullable free-form object,
  ui keys/types belong to the UI version; for example theme:string.
  Server shallow-patches UI keys: omitted keys retain their values;
  per-key null removes that key. Nested objects replace that key's value;
  this is not a recursive merge. Omission, {}, and ui:null preserve existing UI.
  Unmentioned top-level settings are retained; settings allow extra top-level keys.
  ui.toolServers requires --allow-sensitive-ui-keys in the CLI.
  Example is illustrative of current-user UI preferences, not a cross-user patch.`, `{"ui":{"theme":"dark"}}
{"ui":{"language":null}}`},
	"chats import": {"chats import", `  Required JSON object with chats:array (required). Each element requires
  chat:free-form object; optional nullable variables:object=null, folder_id:string=null,
  meta:object={}, pinned:boolean=false, current_message_id:string=null,
  created_at:integer=null, updated_at:integer=null (server timestamps when absent).
  chat is the UI chat document: title:string, models:array of model ID strings,
  history:object with messages:object keyed by message ID and currentId:string|null;
  message objects conventionally carry id, role, content, parentId and childrenIds.
  These UI keys are extensible, not additional form-required fields.
  Import creates records; CLI does not normalize bare arrays or NDJSON exports.`, `{"chats":[{"chat":{"title":"Example chat","models":[],"history":{"messages":{},"currentId":null}},"pinned":false}]}`},
	"chats compact":      {"chats compact <chat-id>", "  Optional JSON object with model:nullable string.\n  Omitted model uses the server-selected compaction model.", "{\"model\":\"example-model\"}"},
	"chats tags set":     {"chats tags set <chat-id>", "  Required JSON object with name:string. The operation targets one tag.", "{\"name\":\"example\"}"},
	"chats tags delete":  {"chats tags delete <chat-id>", "  Required JSON object with name:string. The operation targets one tag.", "{\"name\":\"example\"}"},
	"automations create": {"automations create", automationHelp, automationExample},
	"automations update": {"automations update <automation-id>", automationHelp, automationExample},
	"scim users create": {"scim users create [--scim-token TOKEN]", `  Required JSON resource object: userName:string, displayName:string,
  emails:array (required). Optional nullable externalId:string, name:object,
  password:string, photos:array, default null; active:optional boolean=true.
  Server uses first email, falling back to userName; active chooses user/pending.
` + scimUserNestedHelp, `{"userName":"user@example.com","displayName":"Example User","emails":[{"value":"user@example.com","primary":true}],"active":true}`},
	"scim users replace": {"scim users replace <id> [--scim-token TOKEN]", `  Required JSON object; all resource fields are optional nullable, default null:
  id:string, externalId:string, userName:string, name:object, displayName:string,
  emails:array, active:boolean, photos:array. No password field on replacement.
  Despite PUT, this upstream implementation retains omitted/null values; only
  nonempty names/email/photo lists update, while active:false deactivates a user.
` + scimUserNestedHelp, `{"displayName":"Updated Example User","emails":[{"value":"user@example.com"}],"photos":null}`},
	"scim users patch": {"scim users patch <id> [--scim-token TOKEN]", scimPatchHelp + `
  User PATCH supports add/replace with a supported path, or a pathless
  nonempty attribute object whose keys are supported paths (not nested objects).
  Supported values: active:boolean; userName, displayName,
  emails[primary eq true].value, name.formatted:string; externalId:string|null.
  Only remove externalId is supported. An existing admin is not demoted by active.
  Invalid operations return 400; unsupported paths return 400/invalidPath,
  invalid typed values or pathless bodies 400/invalidValue, missing remove path
  400/noTarget, and other removals 400/mutability. All operations validate before
  persistence; omitted attributes retain their current values.`, `{"Operations":[{"op":"replace","path":"active","value":false}]}
{"Operations":[{"op":"add","path":"displayName","value":"Example User"}]}
{"Operations":[{"op":"replace","value":{"displayName":"Updated Example User","externalId":"example-idp-id"}}]}
{"Operations":[{"op":"remove","path":"externalId"}]}`},
	"scim groups create": {"scim groups create [--scim-token TOKEN]", `  Required JSON object: displayName:string required; members:optional nullable
  array, server default []. Creates a group with listed membership.
` + scimGroupNestedHelp, `{"displayName":"Example Team","members":[{"value":"user-a"}]}`},
	"scim groups replace": {"scim groups replace <id> [--scim-token TOKEN]", `  Required JSON object: displayName:optional nullable string=null;
  members:optional nullable array=null. Omitted/null members preserves membership;
  [] clears it; supplied list replaces it. Omitted/empty name preserves the name.
` + scimGroupNestedHelp, `{"displayName":"Example Team","members":[]}`},
	"scim groups patch": {"scim groups patch <id> [--scim-token TOKEN]", scimPatchHelp + `
  Supported operations: replace displayName with string; add/replace members
  with array of {"value":"user-id"}; remove with path members[value eq "user-id"].
  Omitted fields not targeted by these operations retain existing values.`, `{"Operations":[{"op":"add","path":"members","value":[{"value":"user-a"}]}]}`},
	"auth login": {"auth login [--save]", `  JSON object: required email:string and password:string. CLI permits no body,
  but the server requires both fields. --save saves the returned token;
  selecting --profile also saves it. No fields/defaults are inserted by the CLI.`, `{"email":"user@example.com","password":"example-password"}`},
	"auth profile update": {"auth profile update", `  JSON object: required name:string, profile_image_url:string.
  Optional nullable bio:string, gender:string, date_of_birth:string (YYYY-MM-DD),
  all default null. Full profile form: omission clears those optional values.
  Server validates profile image URLs. CLI permits no body; upstream requires it.`, `{"name":"Example User","profile_image_url":"/user.png","bio":null,"gender":null,"date_of_birth":null}`},
	"auth password update": {"auth password update", `  JSON object: required password:string (current), new_password:string.
  Server checks current password and password policy. No defaults.
  CLI permits no body; upstream requires both fields.`, `{"password":"old-example-password","new_password":"new-example-password"}`},
	"auth admin-config set": {"auth admin-config set", adminConfigHelp, adminConfigExample},
	"auth ldap-server-config set": {"auth ldap-server-config set", `  JSON object. Required strings: label, host, app_dn, app_dn_password, search_base.
  Optional nullable port:integer, certificate_path:string default null;
  ciphers:nullable string defaults "ALL".
  Optional strings: attribute_for_mail="mail", attribute_for_username="uid",
  search_filters="", attribute_for_groups="memberOf".
  Optional booleans: use_tls=true, validate_cert=true,
  enable_group_management=false, enable_group_creation=false.
  Values above are server defaults on this full replacement form.
  CLI permits no body; upstream requires the object.`, `{"label":"Directory","host":"ldap.example.com","app_dn":"cn=reader,dc=example,dc=com","app_dn_password":"example-password","search_base":"dc=example,dc=com"}`},
	"auth ldap-config set": {"auth ldap-config set", `  JSON object: enable_ldap is optional nullable boolean, server default null.
  The endpoint writes the supplied/default value; this is not a merge patch.
  CLI permits no body; upstream requires an object.`, `{"enable_ldap":false}`},
	"auth oauth-config set": {"auth oauth-config set", oauthConfigHelp, `{"ENABLE_OAUTH":true,"OAUTH_PROVIDER_NAME":"Example"}`},
	"tasks config set":      {"tasks config set", taskConfigHelp, taskConfigExample},
	"models create":         {"models create", modelFieldsHelp + "\n  Supply the native model form, including params. The CLI does not insert form defaults.", `{"id":"example-model","name":"Example Model","meta":{},"params":{}}`},
	"models update":         {"models update <model-id>", modelFieldsHelp + modelIDHelp + "\n  Supply a model update object with params. The positional target binds id and conflicting id values fail.", `{"name":"Example Model","meta":{"description":"Updated"},"params":{}}`},
	"models import":         {"models import", "  Required object with a models array of native model records.\n  Import upserts records without deleting omitted remote models.\n  Supply params explicitly. The CLI forwards the envelope unchanged.", `{"models":[{"id":"example-model","name":"Example Model","meta":{},"params":{}}]}`},
	"models sync":           {"models sync [--yes]", "  Required object with a models array of complete model records.\n  Each record requires id, user_id, name, params, meta, is_active, created_at, and updated_at.\n  base_model_id is nullable. access_grants contains stored grant records.\n  Sync replaces the complete remote inventory. An empty models array requires --yes.\n  The CLI does not insert params, metadata, owner, or timestamps.", "{\"models\":[{\"id\":\"example-model\",\"user_id\":\"user-a\",\"name\":\"Example Model\",\"meta\":{},\"params\":{},\"is_active\":true,\"created_at\":0,\"updated_at\":0}]}"},
	"models toggle": {"models toggle <model-id>", `  Optional JSON object; the upstream form requires only id:string.
  The server toggles existing active state; this is not an is_active setter.` + modelIDHelp, `{}`},
	"models delete": {"models delete <model-id>", `  Optional JSON object; upstream requires only id:string and deletes that model.` + modelIDHelp, `{}`},
	"models access-update": {"models access-update <model-id>", `  JSON object: required access_grants:array; optional nullable name:string,
  default null, used if the server must create a base-model entry.` + modelIDHelp + nativeGrantsHelp, `{"access_grants":[{"principal_type":"user","principal_id":"*","permission":"read"}]}`},
	"config import": {"config import", `  JSON object with required config:object, a flat configuration key/value map.
  Keys such as ui.default_locale belong to server configuration namespaces;
  values may be any JSON type appropriate to that key. Server upserts supplied
  keys and retains unmentioned keys; this is not a whole-configuration deletion.
  CLI permits no body; upstream requires this envelope.
  Example is illustrative of one UI configuration key.`, `{"config":{"ui.default_locale":"en"}}`},
	"config connections set": {"config connections set", `  JSON object: required ENABLE_DIRECT_CONNECTIONS:boolean and
  ENABLE_BASE_MODELS_CACHE:boolean. No defaults; both settings are replaced.
  CLI permits no body; server requires the object.`, `{"ENABLE_DIRECT_CONNECTIONS":false,"ENABLE_BASE_MODELS_CACHE":true}`},
	"config tool-servers set": {"config tool-servers set", `  JSON object with required TOOL_SERVER_CONNECTIONS:array of connection objects.
  Replaces the connection list; [] clears it. CLI permits no body; server requires it.
` + toolServerFieldsHelp, `{"TOOL_SERVER_CONNECTIONS":[{"url":"https://tools.example.com","path":"/openapi.json","auth_type":"bearer","key":"example-key","config":{}}]}`},
	"config tool-servers verify": {"config tool-servers verify", `  One connection object, NOT a TOOL_SERVER_CONNECTIONS envelope.
  CLI permits no body; server requires the form.
` + toolServerFieldsHelp, `{"url":"https://tools.example.com","path":"/openapi.json","auth_type":"bearer","key":"example-key","config":{}}`},
	"config terminal-servers set": {"config terminal-servers set", `  JSON object with required TERMINAL_SERVER_CONNECTIONS:array of connections.
  Replaces the list; [] clears it. CLI permits no body; server requires the form.
` + terminalFieldsHelp, `{"TERMINAL_SERVER_CONNECTIONS":[{"id":"shell-a","name":"Shell","url":"https://terminal.example.com","config":{"access_grants":[]}}]}`},
	"config terminal-servers verify": {"config terminal-servers verify", `  One connection object, not the full configuration envelope.
  CLI permits no body; server requires the form.
` + terminalFieldsHelp, `{"url":"https://terminal.example.com"}`},
	"config terminal-servers policy": {"config terminal-servers policy", `  JSON object: required url:string, policy_id:string.
  Optional nullable key:string="", auth_type:string="bearer", policy_data:object=null.
  Omitted policy_data or null reads the policy (GET); an object writes it (PUT).
  policy_data is a terminal-orchestrator-defined object. Defaults are server-owned;
  no universal policy fields. CLI permits no body; upstream requires the form.
  Example illustrates an empty policy document.`, `{"url":"https://terminal.example.com","policy_id":"example","policy_data":{}}`},
	"config terminal-servers lifecycle": {"config terminal-servers lifecycle", `  JSON object: required url:string, policy_id:string.
  Optional nullable key:string="", auth_type:string="bearer", lifecycle_data:object=null.
  Omitted lifecycle_data or null reads lifecycle (GET); an object writes it (PUT).
  lifecycle_data is terminal-orchestrator-defined. Defaults are server-owned.
  CLI permits no body; upstream requires the form. Example is illustrative.`, `{"url":"https://terminal.example.com","policy_id":"example","lifecycle_data":{}}`},
	"config terminal-servers refresh": {"config terminal-servers refresh", `  JSON object: required url:string. Optional nullable strings: key="",
  auth_type="bearer", user_id=null, policy_id=null. Optional booleans:
  only_idle=true, reset=false. Defaults are server-owned; selectors may be omitted.
  CLI permits no body; upstream requires the form.`, `{"url":"https://terminal.example.com","only_idle":true,"reset":false}`},
	"config terminal-servers access-grants diff": {"config terminal-servers access-grants diff <connection-id>", "  Required JSON array of resolved grants. Each grant requires principal_type, principal_id, and permission.\n  principal_type is user or group. permission is read or write. An empty array clears grants.\n  Principal selectors are not accepted.", "[{\"principal_type\":\"user\",\"principal_id\":\"user-a\",\"permission\":\"read\"}]"},
	"config terminal-servers access-grants set":  {"config terminal-servers access-grants set <connection-id>", "  Required JSON array of resolved grants. Each grant requires principal_type, principal_id, and permission.\n  principal_type is user or group. permission is read or write. An empty array clears grants.\n  Principal selectors are not accepted.", "[{\"principal_type\":\"user\",\"principal_id\":\"user-a\",\"permission\":\"read\"}]"},
	"config code-execution set":                  {"config code-execution set", codeConfigHelp, codeConfigExample},
	"config models set": {"config models set", `  JSON object. Required nullable strings: DEFAULT_MODELS, DEFAULT_PINNED_MODELS.
  Required MODEL_ORDER_LIST:array of string|null elements.
  Optional nullable free-form objects: DEFAULT_MODEL_METADATA, DEFAULT_MODEL_PARAMS
  (both default null). Inference parameters and metadata keys are model-dependent.
  Full settings form; omitted optional fields use server defaults, not a merge.
  CLI permits no body; upstream requires the object.`, `{"DEFAULT_MODELS":null,"DEFAULT_PINNED_MODELS":null,"MODEL_ORDER_LIST":[],"DEFAULT_MODEL_METADATA":{},"DEFAULT_MODEL_PARAMS":{}}`},
	"config suggestions": {"config suggestions", `  JSON object with required suggestions:array. Each element has required
  title:array of strings and content:string; no defaults. [] clears suggestions.
  CLI permits no body; upstream requires the object. There is no set subcommand.`, `{"suggestions":[{"title":["Example","Question"],"content":"Explain this topic."}]}`},
	"config banners set": {"config banners set", `  JSON object with required banners:array; [] clears banners. Each banner:
  required id:string, type:string, content:string, dismissible:boolean,
  timestamp:integer; optional nullable title:string defaults null.
  Full replacement list; CLI permits no body, upstream requires the form.`, `{"banners":[{"id":"notice","type":"info","content":"Example notice","dismissible":true,"timestamp":0}]}`},
	"config oauth-client register": {"config oauth-client register [--type TYPE]", `  JSON object: required url:string and client_id:string.
  Optional nullable strings, default null: client_name, client_secret,
  oauth_server_url, oauth_scope. --type is a query parameter, not a JSON field.
  CLI permits no body; upstream requires the form.`, `{"url":"https://tools.example.com","client_id":"example-client","oauth_scope":"openid"}`},
	"files upload": {"files upload <path> [--metadata JSON] [--process BOOL] [--process-in-background BOOL]", `  <path> is raw uploaded file content, not a JSON body file.
  The file part carries a MIME type inferred from filename/media bytes, with a
  binary fallback for unknown content. Server MIME-dependent media processing
  (including audio transcription) uses this type, subject to server configuration.
  --metadata is optional inline JSON sent unchanged as a multipart text field;
  the CLI does not validate it or read it from a file/stdin. The server expects
  an extensible object: optional file_hash:string (otherwise hashes file bytes),
  channel_id:string (associates upload with an accessible channel),
  knowledge_id:string (auto-links processed file to writable knowledge),
  directory_id:nullable string (directory for that knowledge association), and
  processing metadata such as language:string for transcription.
  Omission uses {} on the server. Stored under file.meta.data, not root file fields.
  Server process and process_in_background query defaults are true.
  Example illustrates metadata, not file bytes.`, `{"file_hash":"example-checksum","language":"en"}`},
	"files update-content": {"files update-content <file-id>", `  JSON object with required content:string (new text, including empty string).
  Replaces stored extracted content. No field defaults. CLI permits no body;
  the server requires the object.`, `{"content":"Updated file text"}`},
	"knowledge create": {"knowledge create", knowledgeFieldsHelp, `{"name":"Example Knowledge","description":"Reference documents"}`},
	"knowledge update": {"knowledge update <knowledge-id>", knowledgeFieldsHelp, `{"name":"Example Knowledge","description":"Updated reference documents"}`},
	"knowledge access-update": {"knowledge access-update <knowledge-id>", `  JSON object with required access_grants:array of grant objects.
  CLI permits no body; upstream requires this replacement form.` + nativeGrantsHelp, `{"access_grants":[]}`},
	"knowledge files update": {"knowledge files update <knowledge-id>", knowledgeFileHelp, `{"file_id":"file-a"}`},
	"knowledge files remove": {"knowledge files remove <knowledge-id>", knowledgeFileHelp, `{"file_id":"file-a"}`},
	"knowledge files move": {"knowledge files move <knowledge-id>", `  JSON object with required file_id:string and optional nullable
  directory_id:string (server default null moves file to root).
  CLI permits no body; upstream requires the object.`, `{"file_id":"file-a","directory_id":null}`},
	"knowledge files batch-add": {"knowledge files batch-add <knowledge-id>", `  JSON array (not {"file_ids":[...]}). Each element requires file_id:string;
  directory_id is optional nullable string, default null (root directory).
  Existing associations are skipped. CLI permits no body; server requires array.`, `[{"file_id":"file-a","directory_id":null}]`},
	"knowledge dirs create": {"knowledge dirs create <knowledge-id>", `  JSON object: required name:string; optional nullable parent_id:string,
  server default null (root). CLI permits no body; server requires the form.`, `{"name":"Examples","parent_id":null}`},
	"knowledge dirs update": {"knowledge dirs update <knowledge-id> <dir-id>", `  JSON object. name:optional nullable string defaults null (no rename);
  parent_id:optional nullable string defaults "__unset__" (no move).
  Explicit parent_id:null moves to root; a directory ID moves beneath it.
  CLI permits no body; upstream requires an object.`, `{"name":"Updated Examples","parent_id":null}`},
	"knowledge sync diff": {"knowledge sync diff <knowledge-id>", `  JSON object with required manifest:array. Each file entry requires
  filename:string, path:string, checksum:string, size:integer. No defaults.
  This is a file inventory, not the declarative oictl manifest envelope.
  CLI permits no body; upstream requires this object. Diff does not upload files.`, `{"manifest":[{"filename":"example.txt","path":"docs/example.txt","checksum":"example-checksum","size":12}]}`},
	"knowledge sync cleanup": {"knowledge sync cleanup <knowledge-id>", `  JSON object: required file_ids:array of strings; optional dir_ids:array
  of strings, server default []. Removes listed stale files/directories.
  CLI permits no body; upstream requires this object.`, `{"file_ids":["file-a"],"dir_ids":[]}`},
	"channels messages update": {
		"channels messages update <channel-id> <message-id>",
		`  Required JSON object with content: string (required).
  Optional nullable strings, server default null: temp_id, reply_to_id, parent_id.
  Optional nullable free-form objects, default null: data, meta.
  data.files, when supplied, is an array of file objects with id: string.
  Update replaces content; data/meta shallow-merge with stored objects.
  Omitted/null data/meta preserve existing keys, rather than clearing them.
  temp_id and reply/thread selectors are used on posting, not changed by update.`,
		`{"content":"Updated message","data":{"files":[]}}`,
	},
	"tools valves user update": {
		"tools valves user update <tool-id>",
		`  Required JSON valve-values object. Keys and value types are resource-defined
  by the selected tool's user-valve schema, not a universal CLI schema.
  Inspect separately: oictl tools valves user spec <tool-id>
  The server removes null values and stores explicitly supplied validated values;
  defaults and required fields belong to that resource. No positional user ID.
  Example is illustrative for a resource with no required user valves.`,
		`{}`,
	},
	"users create": {
		"users create",
		`  JSON object. Required strings: name, email, password.
  Optional nullable strings: role (server default "pending"),
  profile_image_url (server default "/user.png"). Role is a string, not a CLI enum.
  The server validates email, password policy and profile image URLs.
  A body source is required; the CLI does not insert these server defaults.`,
		`{"name":"Example User","email":"user@example.com","password":"example-password"}`,
	},
}

func (a *App) printJSONInputHelp(path string, ref jsonInputHelp) {
	fmt.Fprintf(a.out, "Usage:\n  oictl %s\n\nInput:\n%s\n", ref.usage, ref.input)
	if !strings.HasPrefix(path, "manifests ") && path != "files upload" {
		fmt.Fprint(a.out, jsonBodySources)
	}
	fmt.Fprint(a.out, "\nExamples:\n")
	for _, example := range strings.Split(ref.examples, "\n") {
		fmt.Fprintf(a.out, "  %s\n", example)
	}
}
