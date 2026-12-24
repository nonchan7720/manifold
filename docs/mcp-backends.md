# MCP backends

[← Documentation](../README.md#documentation) · [日本語](mcp-backends_ja.md)

Manifold proxies external MCP servers. It relays a backend's tools and prompts as they are, and puts authentication, tool authorization, guardrails, and the audit log in front of them.

## Connecting to an MCP backend

```yaml
gateway:
  port: 9999
  # openssl rand -base64 32
  encryptKey: ${ENCRYPT_KEY}

mcpServers:
  my-mcp-server:
    description: External MCP server
    transport: http
    url: http://localhost:8080/mcp

sqlite:
  path: ./tmp/manifold.db
```

The backend's tools (`tools/list` / `tools/call`) and prompts (`prompts/list` / `prompts/get`) are relayed as is. A backend that does not advertise the prompts capability returns an empty `prompts/list`, and `prompts/get` returns an unknown-prompt error. Since a prompt can tell the model how to use tools, `authz` applies to prompts with the same decisions as tools (see [Decision contract](authorization.md#decision-contract)); `tools.include` / `exclude` / `overrides` do not. `notifications/prompts/list_changed` from the backend is not relayed.

## Transports

| `transport` | Backend | How Manifold connects |
| ----------- | ------- | --------------------- |
| `http` | The MCP endpoint at `url` | Opens a fresh connection per request and never shares a session across callers |
| `stdio` | The process started with `command` / `args` / `env` | Connects on the first request, so the gateway does not depend on the backend at startup. All callers share one session |
| `reverse` | WebMCP tools that live in a browser tab | See the [WebMCP reverse gateway design document](design/webmcp-reverse-gateway.md) and the [browser extension](../tools/extension/README.md) |

One request to a backend (`tools/call`, `tools/list`, and so on) is bounded by `callTimeout` (default `60s`). Every field is listed under [`mcpServers.<name>`](configuration.md#mcpserversname).

## MCP Apps (`apps`)

An MCP backend (`http` / `stdio`) can serve [MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps): tools carrying `_meta.ui.resourceUri`, whose `ui://` resource (`text/html;profile=mcp-app`) the host renders. Manifold forwards `resources/list`, `resources/templates/list` and `resources/read` to the backend, and advertises the `resources` capability on these endpoints. With [authorization](authorization.md) enabled, resources are decided by the policy too: grant `<server>/resource:ui://**` so the host can render the UI.

Whether a caller supports MCP Apps decides what it gets:

- **Supporting hosts** get the backend's `tools/list` as is, `_meta.ui` included.
- **Other hosts** get `tools/list` without `_meta.ui`, and without the tools only the UI calls (`_meta.ui.visibility` without `"model"`).

A host declares support in `capabilities.extensions["io.modelcontextprotocol/ui"]`. Manifold serves MCP over stateless HTTP, so it only sees that declaration when the host sends it with every request (protocol `2026-07-28` and later); what an older host declared in `initialize` is gone by its next request. Set `apps: true` to treat every host on the endpoint as supporting MCP Apps when its request declares nothing:

```yaml
mcpServers:
  browser:
    description: Chrome DevTools with a live view
    transport: stdio
    command: browser-mcp
    apps: true
```

Toward the backend, an `http` backend is told the caller supports MCP Apps (in its `initialize`) only when Manifold treats the caller as supporting them. A `stdio` backend shares one session between every caller, so it is always told so; Manifold strips the UI for callers that don't support it. Tools with a UI should still return text content, for those callers.

Resources are not subject to `tools.include` / `exclude`; the endpoint's authentication applies, and so does [authorization](authorization.md) when it is enabled.

## Skills over MCP (`skill://`)

The skills of an upstream MCP server are passed through (`skills/list`, `skills/get`, and `resources/list` / `resources/read` for its `skill://` URIs). The gateway puts the server name into the URI (`skill://pdf/SKILL.md` becomes `skill://<server name>/pdf/SKILL.md`) so that skills of different servers do not collide, and rewrites it back on the way to the upstream. URIs with another scheme are not rewritten. If the upstream does not declare the extension, `skills/list` returns an empty list.

With [`authz`](authorization.md) enabled, `skills/list`, `skills/get` and `resources/*` are decided under the name `resource:<uri>`, using the URI with the server name (`resource:skill://<server name>/...`). To allow the skills, grant a rule such as `<server name>/resource:skill://**`.

For serving skills declared in an OpenAPI spec, see [Skills over MCP](openapi.md#skills-over-mcp-x-mcpskills).

## Tool summary in the catalog

Each tool in [`/mcp/list?tools=true`](authorization.md#tool-catalog-for-policy-authoring) has a `summary` next to its `description`, for showing a tool in a UI without its full description. For an MCP backend tool, `summary` is the first of these that is set and not blank:

1. The tool's `title` (the display name the MCP specification defines)
2. `annotations.title`
3. The string in `_meta["manifold.summary"]`, for a backend that has no title to give but wants a short line shown

Without any of them, `summary` is `""`. A non-string `_meta["manifold.summary"]` is ignored. A backend that sets only `_meta` can look like this:

```json
{
  "name": "search_issues",
  "description": "Searches issues by keyword, label and state. ...",
  "_meta": {"manifold.summary": "Search issues"}
}
```

`summary` only appears in `/mcp/list`. `tools/list` gets no `summary` field; it relays the backend's `title` and `_meta` as before.

An [A2A agent](a2a-agents.md)'s skill uses the same idea: its `summary` is the skill's `name`, the human-readable name the A2A specification defines (and the tool's `title` in `tools/list`). A skill in an Agent Card has no extension field like `_meta`, so there is no fallback.

To set the `summary` of an MCP backend's tool yourself, for example for a backend you cannot change, use [`tools.overrides.<tool>.summary`](tool-selection.md). It takes precedence over the tool's `title`, `annotations.title` and `_meta`. The `summary` of an A2A agent's skill cannot be overridden, neither for an agent under `agents` nor for one attached with `mcpServers.<name>.agents`.

## Related

- [Authentication](authentication.md) — authenticating to the backend. For an `http` backend without `oauth2`, Manifold discovers OAuth 2.1 automatically (see [Downstream client registration](oauth-clients.md#mapping-downstream-clients-to-upstream-clients) and [Upstream CIMD](cimd/upstream-cimd.md))
- [Choosing which tools to expose](tool-selection.md) and [Filtering tool results](result-filter.md)
- [Tool authorization](authorization.md), [Guardrails](guardrails.md), [Audit log](audit-log.md)
