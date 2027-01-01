# Configuration

[← Documentation](../README.md#documentation) · [日本語](configuration_ja.md)

Place a configuration file (`config.yaml`) in the current directory or in a `config/` subdirectory.
Configuration values support environment variable expansion in the form `${VAR}` or `${VAR:-default}`. `$VAR` is expanded too, so write `$$` for a literal `$` (a `$` in the value that `${VAR}` brings in is not expanded).

To use a different file, pass its name without the extension with `-c` / `--config` (`manifold gateway -c config`).

This page covers how the config file is laid out and the settings shared by every server. Settings that belong to one feature are documented with that feature.

## Top-level keys

| Key | What it configures | Documented in |
| --- | ------------------ | ------------- |
| `include` | Splitting the config across files | [Splitting the config across files](#splitting-the-config-across-files-include) |
| `gateway` | Port, TLS, encryption key, shutdown, timeouts | [`gateway`](#gateway) |
| `gateway.specRefresh` | Periodic refresh of OpenAPI specs | [OpenAPI / Swagger backends](openapi.md#refreshing-the-spec-periodically-gatewayspecrefresh) |
| `gateway.edge` / `identities` | WebMCP reverse gateway | [Design document](design/webmcp-reverse-gateway.md) |
| `mcpServers.<name>` | An MCP backend or an OpenAPI / Swagger backend | [`mcpServers.<name>`](#mcpserversname) |
| `agents.<name>` | An A2A agent | [A2A agents](a2a-agents.md#agentsname) |
| `oauth.cimd` | Accepting downstream clients through CIMD | [Downstream client registration](oauth-clients.md#oauthcimd-reference) |
| `redis` / `sqlite` / `memory` | Where sessions and tokens are kept | [Session and token store](#session-and-token-store) |
| `storage` | Storing binary responses | [File inputs and binary responses](files.md#storing-binary-responses-storage) |
| `fileFetch` | Downloading files from URLs | [File inputs and binary responses](files.md#downloading-files-from-urls-filefetch) |
| `authz` | Tool authorization (OPA) | [Tool authorization](authorization.md) |
| `guardrail` | Guardrails | [Guardrails](guardrails.md) |
| `audit` | Audit log | [Audit log](audit-log.md) |
| `toolMetrics` | Tool-call metrics sent to a queue | [Tool-call metrics](tool-metrics.md) |
| `telemetry` | OpenTelemetry | [Observability](observability.md) |

## Splitting the config across files (`include`)

A top-level `include` list merges the `mcpServers` and `agents` sections from other YAML files into the config, similar to LiteLLM's include directive:

```yaml
# config.yaml
include:
  - serviceA.yaml       # relative to this file (may only contain `mcpServers` / `agents`)
  - serviceB.yaml
  - services.d/*.yaml   # glob patterns are merged in lexical order
gateway:
  port: 9998
  encryptKey: ${ENCRYPT_KEY}
sqlite:
  path: ./tmp/manifold.db
```

```yaml
# serviceA.yaml
mcpServers:
  notion:
    transport: http
    url: https://mcp.notion.com/mcp
    description: Notion MCP server
```

```yaml
# serviceB.yaml
mcpServers:
  google:
    baseURL: https://www.googleapis.com/calendar/v3
    spec: https://example.com/calendar/openapi.yaml
    description: Google Calendar API
```

- Included files may only contain the `mcpServers` and `agents` keys; any other key (including a nested `include`) is an error.
- Included files are merged in list order, and the main config file is merged last, so its own values win. Servers with different names are combined; a server defined in several files has its settings merged.
- Maps are merged recursively; lists and scalars are replaced as a whole.
- Paths are relative to the main config file and may use `${VAR}` expansion. A missing file is an error (a glob with no match is not).

## Grouping servers into a service (`service`)

A service often exposes several API sets — an MCP server, an OpenAPI spec, an A2A agent. `service` groups those `mcpServers` / `agents` entries under one service code, so [tool authorization](authorization.md) can grant a whole service instead of listing every top-level key:

```yaml
mcpServers:
  billing-api:
    description: Billing REST API
    baseURL: https://billing.example.com/api
    spec: https://billing.example.com/openapi.yaml
    service:
      code: billing       # passed to the policy as input.service
      name: Billing       # display name for UIs (/mcp/list)
  billing-mcp:
    transport: http
    url: https://billing.example.com/mcp
    description: Billing MCP server
    service:
      code: billing       # name omitted: "Billing" from billing-api is used
agents:
  billing-assistant:
    url: https://billing-agent.example.com
    description: Use for billing questions.
    service:
      code: billing
```

- `service.code` defaults to the entry's own name (its top-level key), so a config without `service` keeps one service per server. It follows the server-name character rules (alphanumerics, `_` and `-`).
- `service.name` is only for display and defaults to the code. Entries sharing a code must not set different names; an entry that omits it takes the name another entry of the same service set.
- The URL path (`/mcp/{name}`), OAuth endpoints and everything else keyed by server name are unchanged; `service` only adds `input.service` to authz decisions and `service` to `/mcp/list` entries.
- `service` on an agent under `mcpServers.<name>.agents` is ignored: its skills are tools of that server, so they belong to the server's service.

A policy that matches `<service>/<tool>` instead of `<server>/<tool>` (compare [`examples/opa/policy.rego`](../examples/opa/policy.rego)) then grants `billing/*` across all three entries:

```rego
allow if {
	some group in input.groups
	some pattern in data.policies[group].tools
	glob.match(pattern, ["/"], sprintf("%s/%s", [input.service, input.tool]))
}
```

## `gateway`

| Field        | Type   | Description                                                                                                      |
| ------------ | ------ | ---------------------------------------------------------------------------------------------------------------- |
| `port`       | int    | Listening port (default: 8081)                                                                                   |
| `key`        | string | TLS private key file path (optional)                                                                             |
| `cert`       | string | TLS certificate file path (optional)                                                                             |
| `publicURL` | string | URL of the gateway as clients see it (scheme and host, such as `https://gateway.example.com`). Used for the OAuth metadata and the callback URL given to the upstream. When unset, it is built from the request's `Host` and `X-Forwarded-Proto`. Set it if you use OAuth on a gateway that untrusted parties can reach (see [Public URL](oauth-clients.md#public-url-gatewaypublicurl)) |
| `encryptKey` | string | Token encryption key. Base64-encoded 32-byte AES-256 key. Generate with `openssl rand -base64 32`. **Required with `redis` or `sqlite`**; with the in-memory store a random key is generated at startup when unset |
| `specRefresh.interval` | duration | Interval for re-fetching OpenAPI mode specs (e.g. `5m`). Unset or `0` disables refreshing |
| `specRefresh.rejectOn` | string | Reject a refreshed spec whose changes reach this level (`ERR`, `WARN` or `INFO`) and keep serving the current tools. Unset, `""` or `NONE` never rejects (default). See [Breaking changes during refresh](openapi.md#breaking-changes-during-refresh) |
| `shutdown.drainDelay` | duration | After SIGTERM, `/readyz` turns `503` and the gateway keeps serving for this long before it stops accepting connections, so Kubernetes can remove the pod from the Service endpoints first. Set `-1s` (disabled) when a `preStop` sleep hook already does this (default: `5s`; negative disables the wait) |
| `shutdown.timeout` | duration | How long graceful shutdown waits for in-flight requests to finish (default: `30s`) |
| `timeouts.readHeader` | duration | Max time to read request headers (default: `10s`; negative = unlimited) |
| `timeouts.idle` | duration | Max idle time of a keep-alive connection (default: `120s`; negative = unlimited) |
| `timeouts.read` | duration | Max time to read a whole request including the body (default: unlimited). Leave unset: MCP Streamable HTTP / SSE and the edge WebSocket are long-lived |
| `timeouts.write` | duration | Max time to write a response (default: unlimited). Leave unset for the same reason as `timeouts.read` |
| `maxRequestBodySize` | int | Max request body size in bytes for `/mcp/{server_name}`; larger requests get `413` (default: `0` = unlimited). Tool arguments carrying base64 file content travel in this body, so if you use them set it to at least `fileFetch.maxSize` × 4/3 (base64 overhead) plus headroom
| `allowedOrigins` | []string | Origins of the web pages that may call `/mcp/{server_name}` of a [server that does not check its caller](authentication.md#requests-from-web-pages), such as `https://chat.example.com`. Custom schemes of apps (such as `tauri://localhost`) work too. `"*"` allows every origin (default: empty, so requests from web pages get `403`) |

## `mcpServers.<name>`

Server names (`<name>`) are used in URL paths, so only alphanumerics, `_`, and `-` are allowed.

| Field           | Type              | Description                                                          |
| --------------- | ----------------- | -------------------------------------------------------------------- |
| `description`   | string            | Server description (**required**; included in `/mcp/list` responses) |
| `service.code`  | string            | Service code grouping this entry with others (default: the server name). Passed to authz as `input.service` (see [Grouping servers into a service](#grouping-servers-into-a-service-service)) |
| `service.name`  | string            | Service display name for UIs (default: the service code). Returned by `/mcp/list` |
| `transport`     | string            | Transport for MCP backends (`http` or `stdio`)                       |
| `url`           | string            | Endpoint for the HTTP transport                                      |
| `command`       | string            | Command for the stdio transport                                      |
| `args`          | []string          | Arguments for the stdio command                                      |
| `env`           | map[string]string | Environment variables for the stdio process. Each is passed under the name you wrote and also under its lower-case form (`GITHUB_TOKEN` also as `github_token`; if you write the lower-case name separately, that value is used; when the whole `env` comes from a `${VAR}` holding JSON, only the names as written are passed). The process also inherits the gateway's own environment. When the value is empty, a name with upper-case letters is not passed, so the inherited value stays. An unquoted `true` / `false` is passed as `1` / `0`; quote it (`"true"`) to pass the word itself |
| `callTimeout`   | duration          | Timeout of one request to a backend: for an MCP backend (`http` / `stdio` / `reverse`), such as `tools/call` or `tools/list` (default `60s`); for an OpenAPI / Swagger server, the one HTTP request a `tools/call` sends upstream (default `10s`; fetching the spec is not affected). To set it per environment, use `${VAR:-default}` expansion, e.g. `callTimeout: ${CRM_CALL_TIMEOUT:-10s}`. A longer call can still be cut short by an Ingress or load balancer in front of the gateway with a shorter timeout, and by graceful shutdown after `shutdown.timeout` (default `30s`). A timed-out call returns an error to the caller; on `reverse`, a timed-out `tools/call` is a tool error saying the tab did not respond, and a timed-out `tools/list` when the tab connects fails that connection. It does not stop the stdio process |
| `spec`          | string            | Path, URL, or `configmap://<namespace>/<name>/<key>` reference to an OpenAPI/Swagger specification. Required for OpenAPI mode unless `tools.file` is set — the gateway never reads it then, but `manifold openapi generate`, `--check`, and `openapi tools --from-spec` need it |
| `baseURL`       | string            | API base URL for OpenAPI mode. With `spec`, defaults to the spec's first `servers` entry (a relative one is resolved against the spec URL); config validation (and gateway startup) fails when that yields no absolute http(s) URL, so set `baseURL` explicitly when a local spec file has no `servers` or only relative ones such as `/api/v1` (behavior change in 1.19). Required with `tools.file` alone. Credentials are sent to this host, so setting it is recommended when the spec is fetched from a host other than the API ([details](openapi.md#refreshing-the-spec-periodically-gatewayspecrefresh)) |
| `headers`       | map[string]string | Extra headers added to API requests                                  |
| `authValue`     | object            | Static authentication settings (`header`, `prefix`, `value`; see [Authentication](authentication.md#static-header-authvalue))         |
| `oauth2`        | object            | OAuth 2.0 settings (see [Authentication](authentication.md#oauth-20-oauth2))                                       |
| `tokenExchange` | object            | Token Exchange settings (see [Authentication](authentication.md#api-key-token-exchange-tokenexchange))                                  |
| `clientRegistration` | string | How Manifold registers with this upstream MCP server during OAuth auto-discovery (`http` transport): `dcr` or `cimd`. Unset: try CIMD first (when `cimdClientID` is set and the upstream supports it), otherwise DCR. When set, only that method is used with no fallback: `cimd` requires `cimdClientID` and fails discovery if no authorization server supports CIMD; `dcr` cannot be combined with `cimdClientID` and needs a `registration_endpoint`. Cannot be combined with `oauth2` |
| `cimdClientID`  | string            | OAuth Client ID Metadata Document URL (`https://`) that Manifold presents to this upstream MCP server (`http` transport). Used instead of DCR when the upstream supports CIMD; cannot be combined with `oauth2`. See [docs/cimd/upstream-cimd.md](cimd/upstream-cimd.md) |
| `googleServiceAccount` | object     | Google service account settings, OpenAPI mode and `http` transport only (see [Authentication](authentication.md#google-service-account-googleserviceaccount)) |
| `forwardCallerToken` | bool | Forward the caller's `Authorization: Bearer` token to the backend (`http` transport only; default `false`). Only to the host of `url`. Cannot be combined with `authValue` / `oauth2` / `tokenExchange` / `googleServiceAccount`, and disables upstream OAuth auto-discovery for the server (see [Authentication](authentication.md#forwarding-the-callers-token-forwardcallertoken)) |
| `auth.jwt`      | object            | Verify the client's Bearer JWT at the gateway (see [Authentication](authentication.md#verifying-client-jwts-at-the-gateway-authjwt))            |
| `specRefreshInterval` | duration    | Per-server override of `gateway.specRefresh.interval`. `0` disables refreshing for this server |
| `specRefreshRejectOn` | string      | Per-server override of `gateway.specRefresh.rejectOn` (`ERR`, `WARN`, `INFO`). `NONE` (or `""`) never rejects for this server |
| `tools.file`    | string            | Path to a generated tools file (see [`mcpServers.<name>.tools`](openapi-cli.md#the-generated-file-toolsfile)). When set, the gateway starts from this file instead of fetching `spec` |
| `tools.include` / `tools.exclude` | []string | Glob patterns selecting the exposed tools. On an OpenAPI / Swagger server `exclude` also matches `operationId`s and keeps matching operations out of the catalog entirely (see [Choosing which tools to expose](tool-selection.md)) |
| `tools.overrides` | map[string]object | Per tool (original name): `name`, `description`, `summary` (shown by `/mcp/list?tools=true` only), and `tool` to name the original tool explicitly. Keys keep the case written in the config file, so `getPetById:` matches the tool `getPetById` (keys differing only by case are rejected) |
| `tools.operationOverrides` | []object | OpenAPI mode only. Per operation: `operationId` (exact, case-sensitive) and `summary` / `description` replacing the spec's values (`""` clears one). Applied while the catalog is built, without needing `tools.file`. The entries can also be kept in a separate file with `tools.operationOverridesFile` (see [Overriding an operation's summary and description](openapi.md#overriding-an-operations-summary-and-description-toolsoperationoverrides)) |
| `tools.operationOverridesFile` | string | OpenAPI mode only. Path to a YAML / JSON file with an `operationOverrides` list in the same form, read at startup and added after the inline entries; for keeping many overrides in their own ConfigMap (see [Keeping the overrides in a separate file](openapi.md#keeping-the-overrides-in-a-separate-file-toolsoperationoverridesfile)) |
| `agents`        | map[string]object | A2A agents attached to this service; their skills are added to its tools as `<agent>__<skill>`. Not for `transport: reverse` (see [`mcpServers.<name>.agents.<agent>`](a2a-agents.md#mcpserversnameagentsagent)) |
| `apps`          | bool              | Treat hosts that don't declare MCP Apps support per request as supporting it. `http` / `stdio` only (see [MCP Apps](mcp-backends.md#mcp-apps-apps)) |
| `prompts.url` / `prompts.file` | string | Source of the prompts document for an OpenAPI-mode server; exactly one (see [Prompts for an OpenAPI backend](openapi.md#prompts-for-an-openapi-backend-prompts)) |
| `a2ui.forms`    | bool              | Give write tools an A2UI input form; the API is called when the form is submitted. OpenAPI mode only (see [A2UI forms for write tools](a2ui-forms.md)) |
| `a2ui.assumeSupport` | bool         | Treat callers that don't declare A2UI support per request (`_meta.a2ui`) as supporting it |
| `a2ui.inline`   | bool              | Return the whole form as an A2UI Express `<a2ui>` block in the tool result, for the agent to output as is, instead of serving the layout as a resource |
| `a2ui.catalog`  | string            | Path to the agent's A2UI catalog (`catalog.json`); the form is written with its components. Default: the v1.0 basic catalog |
| `a2ui.components` | map[string]object | Per role (`Text`, `Column`, `Card`, `Button`, `TextField`, `CheckBox`, `ChoicePicker`, `DateTimeInput`): `component`, the catalog's component, and `properties`, role property → component property. Requires `catalog` |

`authValue` / `oauth2` / `tokenExchange` / `googleServiceAccount` / `forwardCallerToken` are mutually exclusive; only one may be configured at a time. `auth.jwt` is independent of them: it governs the client-to-gateway side, the others the gateway-to-backend side.

## Session and token store

Sessions and OAuth tokens are kept in one of three stores. How the store is chosen is described under [`memory`](#memory).

### `redis`

| Field          | Type     | Description                                           |
| -------------- | -------- | ----------------------------------------------------- |
| `url`          | string   | Redis URL (e.g. `redis://user:pass@localhost:6379/0`, or `rediss://...` for TLS). The gateway fails to start if it cannot be parsed |
| `addrs`        | []string | List of host:port pairs (for Cluster/Sentinel)        |
| `user`         | string   | Username                                              |
| `password`     | string   | Password                                              |
| `db`           | int      | Database number                                       |
| `master_name`  | string   | Sentinel master name                                  |
| `tls`          | bool     | Connect over TLS 1.2 or later and verify the server certificate against the system trust store (or `tls_ca_file`). Also applies to `url`; a `rediss://` URL enables TLS without it. Use it for services that require in-transit encryption, such as Amazon ElastiCache |
| `tls_ca_file`  | string   | PEM file of the CA certificates that verify the server certificate. When set, these CAs replace the system trust store. Requires `tls: true` or a `rediss://` URL |
| `tls_cert_file` | string  | PEM file of the client certificate presented to the server (mutual TLS). Set together with `tls_key_file`. Requires `tls: true` or a `rediss://` URL |
| `tls_key_file` | string   | PEM file of the private key for `tls_cert_file` |
| `tls_server_name` | string | Host name matched against the server certificate (default: the host being connected to). Requires `tls: true` or a `rediss://` URL |
| `cluster_mode` | bool     | Enable Cluster mode                                   |
| `key_prefix`   | string   | Prefix prepended to every key stored in Redis (default: empty) |

Setting a `tls_*` field without `tls: true` or a `rediss://` URL fails validation at startup instead of connecting in plain text. `cluster_mode` and `master_name` do not read `url`, so they need `tls: true`. The certificate files are read once at startup, so restart the gateway after replacing them. Manifold adds no setting that turns off server certificate verification. The `skip_verify=true` query of a `rediss://` URL (a go-redis option) does turn it off, and the `tls_*` fields do not override it. Remove `skip_verify` and point `tls_ca_file` at your private CA instead.

With `cluster_mode` or `master_name`, `tls_server_name` applies to every node. Leave it unset when each node presents a certificate for its own host name.

Example with a private CA and a client certificate:

```yaml
redis:
  addrs: ["redis.internal:6380"]
  tls: true
  tls_ca_file: /etc/manifold/redis/ca.pem
  tls_cert_file: /etc/manifold/redis/client.pem
  tls_key_file: /etc/manifold/redis/client-key.pem
```

### `sqlite`

| Field  | Type   | Description                                   |
| ------ | ------ | --------------------------------------------- |
| `path` | string | Database file path (`:memory:` for in-memory) |

### `memory`

| Field     | Type | Description |
| --------- | ---- | ----------- |
| `enabled` | bool | Keep sessions and tokens in process memory, even when `redis` is configured |

The store is chosen in this order: `sqlite.path` → `memory.enabled` → `redis` → in memory. The in-memory store loses sessions and OAuth tokens on restart and is not shared between replicas; use `redis` or `sqlite` for production.
