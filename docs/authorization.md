# Tool authorization (OPA sidecar)

[← Documentation](../README.md#documentation) · [日本語](authorization_ja.md)

Manifold can enforce which `server/tool` pairs a caller may use on `tools/call` and `tools/list`, delegating each decision to an external [OPA](https://www.openpolicyagent.org/) sidecar. Disabled by default (`authz.enabled: false`, preserving prior behavior); authentication, group resolution, and policy storage stay out of Manifold's scope — it trusts identity headers injected by an upstream layer and queries OPA for the decision.

## Configuration

```yaml
authz:
  enabled: true
  opaURL: http://localhost:8181
  timeout: 3s
  decisionPath:
    list: /v1/data/mcp/authz/allowed_tools
    call: /v1/data/mcp/authz/allow
    catalog: /v1/data/mcp/authz/allow_catalog
  headers:
    userID: x-user-id
    userGroups: x-user-groups
  input:
    user: user
    groups: groups
    server: server
    service: service
    tool: tool
    tools: tools
    toolName: name
    fromHeaders:
      tenant:
        header: x-tenant-id
        required: true
```

| Field | Type | Default | Description |
| ----- | ---- | ------- | ----------- |
| `enabled` | bool | `false` | Enables the authz middleware. Every other field below is only read when `true` |
| `opaURL` | string | `http://localhost:8181` | Base URL of the OPA sidecar (`http` or `https`) |
| `timeout` | duration | `3s` | Per-decision HTTP timeout |
| `decisionPath.list` | string | `/v1/data/mcp/authz/allowed_tools` | OPA data path queried once per `tools/list` |
| `decisionPath.call` | string | `/v1/data/mcp/authz/allow` | OPA data path queried once per `tools/call` |
| `decisionPath.catalog` | string | `/v1/data/mcp/authz/allow_catalog` | OPA data path queried once per `GET /mcp/list?tools=true` (see [Tool catalog for policy authoring](#tool-catalog-for-policy-authoring)) |
| `headers.userID` | string | `x-user-id` | Inbound header carrying the caller's user ID |
| `headers.userGroups` | string | `x-user-groups` | Inbound header carrying the caller's groups, comma-separated |
| `headers.bypass` | string | `x-authz-bypass` | Inbound header that, set to the exact string `true`, disables authz enforcement for that one request (see [Disabling authorization per tenant](#disabling-authorization-per-tenant)) |
| `input.user` | string | `user` | JSON key for the caller's user ID in every decision input |
| `input.groups` | string | `groups` | JSON key for the caller's groups in every decision input |
| `input.server` | string | `server` | JSON key for the server name in the `tools/call` input and in each `tools/list` array element |
| `input.service` | string | `service` | JSON key for the service code (`service.code`, or the server name when unset) in the `tools/call` input and in each `tools/list` array element |
| `input.tool` | string | `tool` | JSON key for the tool name in the `tools/call` input |
| `input.tools` | string | `tools` | JSON key for the tool array in the `tools/list` input |
| `input.toolName` | string | `name` | JSON key for the tool name in each `tools/list` array element |
| `input.fromHeaders` | map[string]object | `{}` | Maps a decision-input field name to the inbound HTTP header it is read from. Empty by default, adding nothing. See [Multi-tenant policy data](#multi-tenant-policy-data) |
| `input.fromHeaders.<field>.header` | string | — | Inbound header carrying the field's value. Required, and must be a valid HTTP header field name |
| `input.fromHeaders.<field>.required` | bool | `true` | When `true` (the default, including when the key is omitted), a missing or empty header denies the request. When `false`, the field is left out of the decision input instead |
| `input.fromHeaders.<field>.type` | string | `string` | How the raw header value becomes a JSON value: `string`, `list`, or `number`. Empty means `string`; anything else is rejected at startup |

Manifold treats the `headers.userID` value as an opaque string: it doesn't interpret it, just passes it through as-is to the key `authz.input.user` names in the decision input (default `user`). In a multi-tenant deployment, use a format that includes the tenant (e.g. `{tenant}:{user}`) so policies can tell tenants apart — or use `input.fromHeaders` instead (see [Multi-tenant policy data](#multi-tenant-policy-data)), in which case `headers.userID` doesn't need to carry the tenant. `headers.userGroups` values should likewise be immutable opaque IDs (e.g. [ULIDs](https://github.com/ulid/spec)) rather than display names, since display names can change.

`input` lets a policy author match an existing decision-input contract instead of renaming their policy to Manifold's defaults. The key names are subject to the following rules, and startup validation rejects a config that breaks them.

- Keys that appear together in the same input object must be pairwise distinct. There are three such groups:
  - `user` / `groups` / `server` / `service` / `tool` (the `tools/call` input)
  - `user` / `groups` / `tools` (the `tools/list` input)
  - `server` / `service` / `toolName` (each `tools/list` array element)
- Every key must be non-empty.
- `input.fromHeaders` field names must likewise be non-empty and must not collide with any of the (possibly renamed) top-level keys above — `user` / `groups` / `server` / `service` / `tool` / `tools`.
- The comparison is case-sensitive, since OPA input keys are: with the defaults in place, a field named `User` is accepted because `input.user` is a different key.
- `toolName` is not reserved: it only names a key inside the `tools` array elements, never a top-level one.
- The same header may be assigned to more than one field.

## Prerequisites

Manifold trusts `headers.userID` / `headers.userGroups` — and, if configured, `headers.bypass` and every header named in `input.fromHeaders` — on every request without verifying them itself, the same caveat as the WebMCP reverse gateway's `forwardAuth` mode (see the [Trust boundary section of its design document](design/webmcp-reverse-gateway.md#trust-boundary)). Before enabling `authz.enabled`:

- The fronting proxy must strip or overwrite any client-supplied headers of the same names, so a caller cannot forge its own identity
- Direct access to Manifold bypassing that proxy must be blocked at the network layer (e.g. a Kubernetes `NetworkPolicy`)
- **`headers.bypass` is more sensitive than the identity headers**: a caller that can set it to `true` disables authorization entirely for its own requests, regardless of identity or group membership. The fronting proxy must strip or overwrite it with the same rigor, and every network path that can reach Manifold without going through that proxy must be closed at the network layer — not merely authenticated separately

## Decision contract

Manifold POSTs `{"input": ...}` to OPA on each of the following requests.

| Request | Queried path | How often |
| ------- | ------------ | --------- |
| `tools/call` | `opaURL + decisionPath.call` | Every call |
| `tools/list` | `opaURL + decisionPath.list` | Once per list (batched across every tool, not queried per tool) |
| `GET /mcp/list?tools=true` | `opaURL + decisionPath.catalog` | Every request |

Prompts go through the same two tool decisions with the same input, because a prompt can carry instructions on how to use tools.

- `prompts/get` queries `decisionPath.call` with the prompt name as `tool`.
- `prompts/list` queries `decisionPath.list` with each prompt as an element of `tools`.
- The prompt name is passed with a `prompt:` prefix (the prompt `summarize_pet` is decided as `prompt:summarize_pet`) so a policy can tell a prompt from a tool of the same name. `:` is outside the characters MCP recommends for tool names.
- Grant prompts with `<server>/prompt:<name>` rules, e.g. `petstore/prompt:*` for every prompt of `petstore`.

An MCP backend's resources go through the same two decisions. Manifold forwards `resources/*` to the backend whatever the URI, so without a decision a user who is granted no tool at all could read the backend's resources (files, database rows, and so on).

- `resources/read` queries `decisionPath.call` with the URI as `tool`.
- `resources/list` queries `decisionPath.list` with each resource's URI, and `resources/templates/list` with each template's URI template, as an element of `tools`.
- The name is passed with a `resource:` prefix (`file:///reports/q1.csv` is decided as `resource:file:///reports/q1.csv`).
- Grant resources with `<server>/resource:<uri>` rules. A URI contains `/`, so with a glob that uses `/` as its delimiter, like the one in [`examples/opa/`](../examples/opa/), use `**` rather than `*`: `petstore/resource:ui://**` for only the [MCP Apps](mcp-backends.md#mcp-apps-apps) UI of `petstore`, `petstore/resource:**` for every resource.
- `resources/read` of a URI with a `.` or `..` segment (such as `file:///public/../secrets/x`, percent-encoded or not) is denied without querying the policy: it would still match a rule such as `file:///public/**` while pointing outside it. So is a URI with control characters (percent-encoded or not) or leading/trailing whitespace, or one nested in too many layers of percent-encoding to decode.
- `resources/read` of a URI that percent-encodes `/`, `\`, `;`, or a character that never needs encoding (letters, digits, `-._~`) is also decided with those decoded, and goes through only when both are allowed: `file:///reports/private%2Fq1.csv` is decided as `resource:file:///reports/private/q1.csv` too. Otherwise `*` would match the `%2F` and expose a file in a directory that is not granted. A `\`, encoded or not, becomes `/`, so a rule that grants URIs with Windows paths (`file:///C:\reports\q1.csv`) must also match the form written with `/` (`file:///C:/reports/q1.csv`). Other encodings, such as `%20`, are not decoded, so consider both spellings when you write a deny rule.
- A `file:` URI is also decided without its query and fragment, so that a rule for `file:///reports/*.csv` does not expose `file:///reports/salary.xlsx?.csv`. With other schemes, such as `https:`, the query is part of the name, so **a suffix pattern like `*.csv` does not restrict anything**: adding `?.csv` matches it. The same applies to a `file:` backend that percent-decodes the URI before parsing it, because `%3F` and `%23` are treated as part of the file name. Grant by directory, or write the exact URI.
- The URI is passed to the policy as is, including its query. If a backend exposes URIs that carry secrets, such as signed URLs, [mask the name in `input`](https://www.openpolicyagent.org/docs/management-decision-logs#masking-sensitive-data) so that it does not stay in OPA's decision log. Manifold's own log masks the query and fragment.
- `resources/list` and `resources/templates/list` are filtered by the same criteria: a URI that `resources/read` would deny is not listed.
- [Skills over MCP](openapi.md#skills-over-mcp-x-mcpskills) (OpenAPI servers and MCP backends) is decided with the same `resource:<uri>` names, using the URI the client sees (`resource:skill://<server name>/...`). `skills/list` queries `decisionPath.list`: a skill whose `SKILL.md` URI is denied is not listed, and denied URIs are removed from the `resources` of the listed skills. `skills/get` queries `decisionPath.call` with the requested `SKILL.md` URI, and its `resources` are filtered like those of `skills/list`. Grant them with `<server>/resource:skill://**`.

The examples below use the default `authz.input` key names; every key is renameable (see the table under [Configuration](#configuration)):

```jsonc
// tools/call
{"input": {"user": "user-042", "groups": ["team-finance"], "server": "billing-svc", "service": "billing", "tool": "create_invoice"}}
// → {"result": true}

// tools/list
{"input": {"user": "user-042", "groups": ["team-finance"], "tools": [{"server": "billing-svc", "service": "billing", "name": "create_invoice"}, ...]}}
// → {"result": [{"server": "billing-svc", "service": "billing", "name": "create_invoice"}, ...]}

// GET /mcp/list?tools=true
{"input": {"user": "user-042", "groups": ["team-finance"]}}
// → {"result": true}
```

`service` is the server's `service.code` (the server name when unset, so it equals `server` for a config without `service`). A policy that matches on `service` instead of `server` grants every server and agent of a service at once — see [Grouping servers into a service](configuration.md#grouping-servers-into-a-service-service). The `tools/list` result is matched back to the request by `server` and `name` only, so a policy may return the input entries as-is or just `{server, name}`.

> **Note: prompts with an existing policy**
> Tool decisions are unchanged, but prompts now reach the same two decisions, so an existing policy decides them too:
>
> - A rule that grants a whole server (e.g. `petstore/*`, since `*` matches `prompt:summarize_pet`) or ignores the name (e.g. "everything for this group") grants that server's prompts as well. A list of tool names (e.g. `petstore/getpetbyid`, `*/getpetbyid`) grants none, so prompts stay hidden until a `<server>/prompt:<name>` rule allows them.
> - MCP backends now advertise prompts, so clients call `prompts/list` / `prompts/get` and OPA receives more queries (none when a backend has no prompts).
> - Prompt names appear as `prompt:<name>` in `tool` / `tools[].name`, including in OPA's decision log.

> **Note: resources with an existing policy**
> In 1.32.x and earlier, `resources/*` was forwarded without a decision. An existing policy now decides resources too:
>
> - A rule that ignores the name (e.g. "everything for this group") grants resources as well. With a glob that uses `/` as its delimiter, `petstore/*` does not grant `file:///...` or `ui://...`, because `*` cannot cross the `/` in a URI, but it **does grant URIs without a `/`** (`memo:today`, `urn:isbn:...`). To keep resources hidden, exclude names that start with `resource:` in the rule. A list of tool names grants no resource. A resource that is not granted is not listed and cannot be read; grant it with a `<server>/resource:<uri>` rule.
> - For a backend that serves [MCP Apps](mcp-backends.md#mcp-apps-apps), the host cannot render the UI unless it can read the `ui://` resource. Grant `<server>/resource:ui://**`.
> - A request without identity headers is denied, as for tools.

Manifold does not prescribe a shape for OPA's `data` document; policies are free to structure it however they like — see [`examples/opa/`](../examples/opa/) for a working `policy.rego` and `data.json` (`data.policies[<group id>].tools` as a list of `<server>/<tool>` glob patterns, `data.policies[<group id>].catalog` as a boolean).

## Multi-tenant policy data

`input.fromHeaders` maps a decision-input field name to an inbound HTTP header, so a value the upstream identity layer already knows (a tenant ID, a region) reaches the policy without being encoded into `headers.userID`. Every configured field is resolved for every decision kind (`tools/call`, `tools/list`, and `GET /mcp/list?tools=true`) and added as a top-level field alongside `user` / `groups` / etc.:

```yaml
authz:
  input:
    fromHeaders:
      tenant:
        header: x-tenant-id
        required: true
      roles:
        header: x-roles
        required: false
        type: list
      seat_count:
        header: x-seat-count
        type: number
```

```jsonc
// tools/call
{"input": {"user": "user-042", "groups": ["team-finance"], "server": "billing-svc", "tool": "create_invoice", "tenant": "acme", "roles": ["admin", "auditor"], "seat_count": 42}}
```

`type` controls the JSON type the raw header value becomes:

| `type` | Decision input value | Notes |
| ------ | -------------------- | ----- |
| `string` (default) | The raw header value, unmodified | |
| `list` | An array of strings | Split on `,`, each element trimmed, blank elements dropped — the same rule `headers.userGroups` uses |
| `number` | A JSON number | The raw digits are sent through unrounded. A value that isn't a number denies the request, whether the field is required or not |

`required` defaults to `true` — omitting the key keeps the fail-closed behavior of the identity headers. With `required: false`, a missing or empty header (or a `list` with no non-blank element) leaves the field **out of the decision input entirely** rather than sending an empty value, so a policy should guard it:

```rego
# input.roles is absent on requests that carried no x-roles header, so read
# it through a default instead of indexing it directly.
roles := object.get(input, "roles", [])
```

That `tenant` field lets `data` be organized per tenant instead of flat, so one bundle can serve every tenant without a naming convention baked into `user`:

```rego
package mcp.authz

default allow := false

allow if {
	tenant_policies := data.tenants[input.tenant].policies
	some group in input.groups
	some pattern in tenant_policies[group].tools
	glob.match(pattern, ["/"], sprintf("%s/%s", [input.server, input.tool]))
}
```

This replaces the `{tenant}:{user}` convention described above for `headers.userID` — with `input.fromHeaders` resolving the tenant explicitly, `headers.userID` only needs to identify the user within that tenant.

### Distributing per-tenant data

Manifold only knows `opaURL` and `decisionPath.*`; how policy and `data` reach the sidecar is OPA's concern (see [Operating recommendations](#operating-recommendations) for serving them as a bundle over HTTP). Once `data` is keyed by tenant, you can choose how finely to split it:

```mermaid
flowchart LR
    M[Manifold] -->|"POST /v1/data/mcp/authz/allow<br/>input.tenant = acme"| O[OPA sidecar]
    O -.->|poll| B[(bundle service)]
    B -.->|"mcp-authz/policy.tar.gz<br/>roots: mcp/authz"| O
    B -.->|"tenants/acme/bundle.tar.gz<br/>roots: tenants/acme"| O
    B -.->|"tenants/globex/bundle.tar.gz<br/>roots: tenants/globex"| O
```

One OPA can load several bundles, each owning a disjoint subtree of `data`, so a tenant's policy data can be published and rolled back independently of every other tenant's. The OPA side of that looks like:

```yaml
services:
  bundles:
    url: https://bundles.example.com
bundles:
  policy:
    service: bundles
    resource: mcp-authz/policy.tar.gz
  tenant-acme:
    service: bundles
    resource: tenants/acme/bundle.tar.gz
  tenant-globex:
    service: bundles
    resource: tenants/globex/bundle.tar.gz
```

Each bundle's `.manifest` declares the subtree it owns; the Rego above keeps reading `data.tenants[input.tenant]` unchanged.

```jsonc
// mcp-authz/policy.tar.gz
{"revision": "2026-08-29-01", "roots": ["mcp/authz"]}
// tenants/acme/bundle.tar.gz
{"revision": "2026-08-29-01", "roots": ["tenants/acme"]}
```

Three constraints follow from how OPA merges bundles:

- **Roots must not overlap.** OPA refuses to activate a bundle whose root conflicts with another's (`["tenants"]` alongside `["tenants/acme"]`, for example), so splitting means splitting every tenant, and shared data cannot live in the same subtree as tenant-specific data
- **Splitting is not isolation.** Every bundle still lands in the one `data` tree of the one OPA process, so a policy that reads `data.tenants.globex` can. The tenant boundary is enforced by the policy indexing through `input.tenant`; bundle boundaries only scope updates and blast radius
- **Adding a tenant is an OPA config change.** `bundles:` is static, so each new tenant needs the sidecar reconfigured. OPA's [discovery](https://www.openpolicyagent.org/docs/management-discovery) feature can distribute the bundle list itself, at the cost of another moving part, and every bundle polls independently, so very large tenant counts do not scale gracefully this way

The alternative is to not share the sidecar at all: run one Manifold + OPA pair per tenant. Then the sidecar *is* the tenant, `data` needs no tenant level, and there is nothing for `input.fromHeaders` to resolve.

| Deployment | `tenant` via `input.fromHeaders` |
| ---------- | -------------------------------- |
| One Manifold + OPA serving several tenants | Required — the decision input is the only thing that tells tenants apart |
| One Manifold + OPA pair per tenant | Not needed — the sidecar implicitly identifies the tenant |

## Tool catalog for policy authoring

Writing a policy requires knowing every `<server>/<tool>` pair that exists, but `tools/list` only ever shows what the caller is already allowed to see. `GET /mcp/list?tools=true` returns the unfiltered catalog instead.

- When `authz.enabled` is `false`, it's open to anyone.
- When `true`, it queries `decisionPath.catalog` the same way `tools/call` queries `decisionPath.call`. The caller is identified by `headers.userID` / `headers.userGroups`. A missing identity, a policy deny, or a Decider error all answer `403 {"error": "forbidden"}`, without ever falling back to a static allowlist.

Servers that need the caller's own token (`forwardCallerToken: true`, `tokenExchange`, or `oauth2` configured or auto-discovered) are not queried: the entry has `"authRequired": true` and no `tools`. It still has `"error": "authentication required"`, so a client that treats `error` as a failed lookup keeps working, and `errorDetails` explains why the server was skipped and how to get its tools. A caller's token is valid for one server only and `/mcp/list` spans many, so it is never forwarded to the backends. Fetch those tools with `GET /mcp/list?tools=true&server=<name>` and that server's own token (see below), or with `tools/list` on `/mcp/<name>`.

Each tool has `name`, `summary` and `description`. `summary` is a short line for a UI: an OpenAPI operation's `summary`, for an MCP backend the tool's `title`, `annotations.title` or `_meta["manifold.summary"]`, or for an A2A agent the skill's `name` (see [Tool summary in the catalog](mcp-backends.md#tool-summary-in-the-catalog)). It is `""` when there is none.

To narrow the listing to one server, add `server=<name>`. The response keeps the same shape, `{"mcp": [entry]}`, with only that server's entry. An unknown name answers `404 {"error": "not found"}`. The `authz` check above applies first, as for the full listing. `server` also works without `tools=true` (the entry has no `tools`).

With `server=<name>`, the `decisionPath.catalog` input also carries `server` (the requested name) and `service` (the server's service code, or the server name when it has none), under the same keys and with the same values as in a `tools/call` decision. This lets a policy grant the catalog per server. The full listing (no `server`) sends only `user` and `groups`, as before, so existing policies decide the same way. The check still runs before the server is looked up, so an unknown name is also sent to OPA (with the requested name as both `server` and `service`): a denied caller gets `403` and never learns whether the server exists, and an allowed caller gets `404`.

```rego
package mcp.authz

# Only the ops team may read the petstore catalog.
allow_catalog if {
    input.server == "petstore"
    "team-ops" in input.groups
}
```

Note that a `fromHeaders` field named like the `server` / `service` input keys (`authz.input.server` / `authz.input.service`) collides with them. In `server=<name>` requests this is rejected (denied), the same as for `tools/call`; the full listing is unaffected because it has no such keys.

With `server=<name>&tools=true`, the caller's `Authorization: Bearer` token is used for that server's catalog request, and for that server only, so servers that need the caller's own token are actually queried instead of reported as `authRequired`. The full listing (no `server`) never forwards the token.

The `auth.jwt` verification and the use of the caller's token below happen only when `tools=true`. `server=<name>` without `tools=true` verifies nothing and returns only the server's name, description and service, the same public information as the full listing.

- If the server has `auth.jwt`, the token is verified the same way as on `/mcp/<name>`. A missing or invalid token answers `401 {"error": "unauthorized"}` with a `WWW-Authenticate` header pointing at the server's protected resource metadata, and the backend is not queried. The reason is only logged.
- The caller's token is only put into the context of that server's catalog request. How it reaches the upstream is decided by the server's authentication method, as on `/mcp/<name>` (see [What the backend receives](authentication.md#what-the-backend-receives)):
  - `forwardCallerToken` / `oauth2`: forwarded as is.
  - `tokenExchange`: used as the source of the exchange.
  - `authValue` / `googleServiceAccount` / no authentication: the caller's token is not sent.

  Without a token, none is sent, and an upstream `401` appears in `error` of the entry.

```sh
curl -H "Authorization: Bearer $TOKEN_FOR_INTERNAL_TOOLS" \
  "http://localhost:8080/mcp/list?tools=true&server=internal-tools"
```

### Servers with and without caller authentication in one listing

In the full listing, each entry is resolved on its own. One server that needs the caller's token, or one backend that fails, does not fail the listing: the response is still `200` with an entry for every server.

- A server that needs no caller token lists its `tools` as before.
- A server that needs the caller's own token has `authRequired: true` with `error` and `errorDetails`, and no `tools`.
- A WebMCP reverse server has `dynamic: true`.
- A backend that fails for another reason has only `error` (no `authRequired`).

The full listing never forwards `Authorization` to the backends. However, if `authz.enabled` is on and `authz.input.fromHeaders` (or similar) uses `Authorization`, the authz decision described above can answer `403` depending on whether the header is present. A client such as a server that shows the tool list in a UI can fill in every server like this:

1. Call `GET /mcp/list?tools=true` and show the entries.
2. For each entry with `authRequired: true`, call `GET /mcp/list?tools=true&server=<name>` with a token for that server, and replace the entry with the one returned. If the client has no valid token for that server, show the entry as needing sign-in. The other entries are not affected.

An example of the full listing (`GET /mcp/list?tools=true`) with mixed servers:

```jsonc
{
  "mcp": [
    {
      "name": "petstore",
      "description": "Swagger Petstore sample API",
      // service.code / service.name, defaulting to the server name.
      "service": {"code": "pets", "name": "Pet Store"},
      "tools": [
        {"name": "getpetbyid", "summary": "Find pet by ID.", "description": "Returns a single pet."}
      ]
    },
    // A WebMCP reverse server's tools only exist per-browser-connection, so
    // it reports "dynamic" instead of a tool list.
    {"name": "billing-svc", "description": "browser app", "service": {"code": "billing-svc", "name": "billing-svc"}, "dynamic": true},
    // A server that needs the caller's own token (forwardCallerToken / oauth2 / tokenExchange)
    // is not queried: it reports "authRequired" instead of a tool list.
    {"name": "internal-tools", "description": "Bearer backend", "service": {"code": "internal-tools", "name": "internal-tools"}, "authRequired": true, "error": "authentication required", "errorDetails": "this server needs the caller's own token, which is valid for this server only and is not forwarded from the full /mcp/list; list its tools with GET /mcp/list?tools=true&server=internal-tools (Authorization: Bearer with a token for this server), or with tools/list on /mcp/internal-tools"},
    // A backend that failed to connect still lists (with "error" instead of
    // "tools") rather than dropping out of the response.
    {"name": "crm", "description": "CRM MCP backend", "service": {"code": "crm", "name": "crm"}, "error": "connect: dial tcp: connection refused"}
  ]
}
```

## Disabling authorization per tenant

A fronting proxy that multiplexes several tenants behind one Manifold deployment can disable authz for a single request without flipping `authz.enabled` globally: set `headers.bypass` (default `x-authz-bypass`) to the exact string `true`. Any other value — `True`, `1`, empty, or the header missing — goes through the normal authz checks (fail-closed).

When bypassed, for that request:

- `tools/call` skips OPA and reaches the tool directly
- `tools/list` returns the backend's full tool list, unfiltered
- `GET /mcp/list?tools=true` returns `200` with the full catalog without querying `decisionPath.catalog`

This is equivalent to `authz.enabled: false` for that one request. Manifold logs `decision: bypass` (with `server` / `method`, no identity — none was resolved) so bypassed requests are distinguishable from `allow` / `deny` in an audit trail.

## Fail-closed behavior

Every ambiguous or failing case denies the request rather than allowing it:

- A missing or empty `headers.userID` / `headers.userGroups` denies without querying OPA
- A missing or empty header for a **required** field configured in `input.fromHeaders` denies the same way, without querying OPA. `required` defaults to `true`; a field with `required: false` is omitted from the input instead of denying
- An `input.fromHeaders` value that doesn't parse as its configured `type` (e.g. `type: number` on a non-numeric header) denies without querying OPA, regardless of `required`
- A non-200 response (including a redirect to another host, which is not followed), a response missing the expected `result` field, a response over 16 MiB, a timeout, or a connection failure to OPA all deny
- `tools/list` filtering is a convenience — it hides tools the caller cannot use so they don't clutter a client's tool picker — but it is not the enforcement point. Enforcement happens on `tools/call`; a client that already knows a tool's name (e.g. from a stale list) is still denied there
- A reverse (WebMCP) `mcpServers` entry always registers a `create_pairing_code` tool (see the [WebMCP reverse gateway design document](design/webmcp-reverse-gateway.md)), and `authz.enabled` covers it like any other tool. A group that should be able to pair with such a server needs `<server>/create_pairing_code` in its policy, or pairing itself is denied
- This also holds one level down, inside OPA itself: if a bundle fetch fails, OPA keeps enforcing with the last bundle it activated — a bundle server outage stops policy updates, not decisions. But if OPA has never activated a bundle since startup (the bundle server was unreachable at boot, for example), `data` stays empty and every decision comes back `false` / `[]`, which fail-closes the same way. Bundle fetch failures are still worth alerting on — see [Operating recommendations](#operating-recommendations)

## Operating recommendations

- Enable OPA's [decision log](https://www.openpolicyagent.org/docs/management-decision-logs) for an audit trail of every `allow` / `allowed_tools` / `allow_catalog` query. Each event should carry the decision, the same fields Manifold sent in that decision's input, and the revision of the policy data that produced it — without a data revision there's no way to tell which policy version a given decision was made under. The input fields differ per decision kind (see [Decision contract](#decision-contract)); the names below are the `authz.input` defaults, each of which is renameable:

  | Decision | Query | Input fields |
  | -------- | ----- | ------------- |
  | `allow` | `tools/call` | `user`, `groups`, `server`, `service`, `tool` |
  | `allowed_tools` | `tools/list` | `user`, `groups`, and a `tools` array of `{server, service, name}` entries |
  | `allow_catalog` | `GET /mcp/list?tools=true` | `user`, `groups` (plus `server`, `service` with `&server=<name>`) |

  Every `input.fromHeaders` field that resolved is present in all three, at the top level. A field with `required: false` is absent from the input on requests whose header was missing or empty, so a decision log missing it is expected rather than a dropped field.

- Distribute policy and data as an OPA [bundle](https://www.openpolicyagent.org/docs/management-bundles) served over HTTP rather than mounting local files, so policy updates don't require restarting the sidecar. Bundle mode also stamps every decision log event with `bundles.<name>.revision`, which is where that revision comes from
- Monitor OPA's bundle fetch status (see [Fail-closed behavior](#fail-closed-behavior) for what a failure does to enforcement): OPA's Health API (`GET /health?bundles=true`) reports unhealthy until every configured bundle has been activated at least once, so it doubles as a readiness probe. The status API and decision log also surface fetch failures

See [`examples/opa/`](../examples/opa/) for a runnable OPA sidecar with sample policy and data.
