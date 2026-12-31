# A2A agents

[← Documentation](../README.md#documentation) · [日本語](a2a-agents_ja.md)

## Connecting to an A2A agent

Expose an [A2A (Agent2Agent)](https://a2a-protocol.org/) agent through Manifold. Each entry under `agents` is served at `/mcp/<name>` like an `mcpServers` entry (see [`agents.<name>`](#agentsname)).

```yaml
agents:
  translator:
    url: https://translator.example.com   # Agent Card is fetched from <url>/.well-known/agent-card.json
    description: |
      Translation agent. Always pass the caller's session id as sessionId.
      On _meta.a2a.state = input-required, reply with the same sessionId and the returned taskId.
    skills: [translate, summarize]        # optional: expose only these skills, in this order
    timeout: 30s                          # optional: timeout of one message/send (default 60s)
    oauth2:
      clientID: ${TRANSLATOR_CLIENT_ID}
      clientSecret: ${TRANSLATOR_CLIENT_SECRET}
      authURL: https://auth.example.com/authorize
      tokenURL: https://auth.example.com/token
```

### Agent Card and skills

- Manifold resolves the **Agent Card** (v0.3 and v1.0 formats) from `url` (plus `agentCardPath`, default `/.well-known/agent-card.json`) and sends messages to the endpoint the card declares — `url` is never used as the message endpoint. When `url` has a path other than `/` (`https://example.com/agents/translator`, for example) and `agentCardPath` is not set, `url` is taken as the URL of the card itself and fetched without appending `/.well-known/agent-card.json`. To fetch the card below that path, set `agentCardPath: /.well-known/agent-card.json` explicitly. The card is fetched at startup (a failure only logs a warning) and again on the first request if needed, then cached for the lifetime of the process.
- When `url` is `https://` and the card has no usable `https://` endpoint (only `http://` ones, or an `https://` one of an unsupported binding or version), messages are still sent, but without `headers`, `authValue`, or the caller's token, and a warning is logged, so that credentials never travel in cleartext. A usable `https://` endpoint is always preferred. For an agent behind a TLS-terminating proxy, declare the public `https://` URL in the card. If cleartext is acceptable, set `url` to `http://`.
- Every exposed **skill** (all skills in the card unless `skills` is set) becomes one MCP tool named after the skill id. The tool description is `description` (the operator's instruction to the calling agent) followed by the skill's name, description, tags and examples from the card. The skill's name is also the tool's `title`. `/mcp/list?tools=true` lists the skills, each with the skill's `name` as `summary` and its `description` as `description` (see [Tool summary in the catalog](mcp-backends.md#tool-summary-in-the-catalog)).
- `skills` limits which Agent Card skills become tools. Only the listed skill IDs are exposed, in the listed order; an ID that the card does not have is skipped with a warning log (startup is not affected). When `skills` is unset, every skill in the card is exposed. A skill that is not exposed cannot be called either: `tools/call` returns the same `unknown skill` error as for a skill the card does not have.

### Calling a skill

- `tools/call` arguments: `sessionId` (**required** — the calling agent's session id, forwarded as the A2A `contextId`), `taskId` (optional; continue a task, e.g. after `input-required`), and at least one of `message` (text), `data` (JSON object, sent as a data part) or `files` (each written like an OpenAPI file input — a base64 string / URL, or `{url|base64|text, filename, contentType}` — see [Binary fields and responses](files.md#binary-fields-and-responses)). The message text is sent as-is; the chosen skill id is passed in the message `metadata.skillId` since A2A has no per-request skill selector.
- Results: text and data parts become text content (data parts are also returned as `structuredContent`, which is always a JSON object: a single object part as is, an array or several parts as `{"items": [...]}`, a lone scalar only as text), file URLs become resource links, and file bytes are handled like OpenAPI binary responses (uploaded to [`storage`](files.md#storing-binary-responses-storage) and returned as a resource link when configured, inline otherwise). `_meta.a2a` carries `protocolVersion`, `contextId`, `taskId`, `state` (e.g. `completed`, `input-required`), `messageId` and the `artifacts` list. A task in `failed` / `rejected` state is an `isError` result.

### Authentication, authorization and limits

- Authentication (`authValue` / `oauth2` / `tokenExchange`), `headers` and [tool authorization](authorization.md) work as for `mcpServers`; the policy input is `server=<name>`, `service=<service.code, default name>`, `tool=<skill id>`.
- Streaming (`message/stream`), task polling and push notifications are not used; every call is a blocking `message/send`.

## Attaching agents to a service

To hand a service's callers agents that belong to it, put them under `agents` of that `mcpServers` entry (any transport except `reverse`, including OpenAPI). The service is still served at `/mcp/<name>` and configured as before; its `tools/list` now returns the service's own tools **plus one tool per exposed skill of each agent**.

```yaml
mcpServers:
  billing:                       # a service, configured as before
    transport: http
    url: https://billing.example.com/mcp
    description: Billing service
    agents:                      # A2A agents attached to this service
      translator:
        url: https://translator.example.com
        description: Use for translation.
        skills: [translate]      # optional
        timeout: 30s
      reviewer:
        url: https://reviewer.example.com
        description: Use for review.
```

- Tools are named `<agent>__<skill>` (double underscore), e.g. `translator__translate`. `tools/call` on such a name is a `message/send` to that agent's skill, exactly like a top-level agent's skill tool; `sessionId`, `taskId`, `message` / `data` / `files` and the result format are the same as above.
- Order: the service's own tools first, then the agents in name order, each agent's skills in card order (or in `skills` order when it is set). `/mcp/list?tools=true` returns the same list. A `tools/call` whose name does not start with an attached agent's `<agent>__` goes to the service as before.
- Name collisions: if an attached agent's tool name equals one of the service's own tools (e.g. the service has a tool `translator__translate` and the agent `translator` has a skill `translate`), the service's tool wins. It is listed once, `tools/call` reaches the service, and the agent's colliding skill is dropped from the list with a warning log. Rename the agent to resolve it.
- An agent whose Agent Card cannot be fetched is skipped from `tools/list` (and `/mcp/list?tools=true`) with an error log; the service's own tools and the other agents are still returned, and the card is fetched again on the next request.
- `oauth2` is not available for these agents. The OAuth flow belongs to the server: the caller's per-server upstream token is what the round tripper forwards, so an agent's own `oauth2` client settings would be silently ignored. Use `authValue`, `tokenExchange` or `headers`, or configure the agent under the top-level `agents` directive. See the [design document](design/service-agents.md) for the rationale.
- Not available on `transport: reverse` (those servers are resolved per user by the reverse gateway).
- [Tool authorization](authorization.md) sees the server's name, its service code and the composed tool name: `server=<server>`, `service=<the server's service.code>`, `tool=<agent>__<skill>`. The same policy therefore governs the service's own tools and its agents' skills, and `tools/list` is filtered accordingly.

## Configuration reference

### `agents.<name>`

A2A agents (see [Connecting to an A2A agent](#connecting-to-an-a2a-agent)). Names share the `mcpServers` namespace and follow the same character rules; a name used by both is a configuration error.

| Field           | Type              | Description                                                          |
| --------------- | ----------------- | -------------------------------------------------------------------- |
| `description`   | string            | Instruction for the calling agent (**required**). Prepended to every skill's tool description and returned by `/mcp/list` |
| `service.code`  | string            | Service code, same as [`mcpServers.<name>`](configuration.md#mcpserversname) (default: the agent name) |
| `service.name`  | string            | Service display name, same as [`mcpServers.<name>`](configuration.md#mcpserversname) (default: the service code) |
| `url`           | string            | Base URL the Agent Card is resolved from (**required**). Messages go to the endpoint declared in the card |
| `agentCardPath` | string            | Agent Card path relative to `url` (default `/.well-known/agent-card.json`; when `url` has a path other than `/`, nothing is appended by default and `url` is fetched as is) |
| `headers`       | map[string]string | Extra headers added to Agent Card and message requests               |
| `authValue`     | object            | Static authentication settings (`header`, `prefix`, `value`)         |
| `oauth2`        | object            | OAuth 2.0 settings (same as [`mcpServers.<name>.oauth2`](authentication.md#oauth-20-oauth2)). Only message requests carry the caller's token; the Agent Card is fetched with `headers` / `authValue` only |
| `tokenExchange` | object            | Token Exchange settings (same as [`mcpServers.<name>.tokenExchange`](authentication.md#api-key-token-exchange-tokenexchange)) |
| `skills`        | []string          | Agent Card skill IDs to expose as tools, in this order; IDs missing from the card are skipped with a warning. Unset exposes all skills |
| `timeout`       | duration          | Timeout of one `message/send` (default `60s`)                        |

`authValue` / `oauth2` / `tokenExchange` are mutually exclusive.

### `mcpServers.<name>.agents.<agent>`

A2A agents attached to a service (see [Attaching agents to a service](#attaching-agents-to-a-service)). `<agent>` follows the server-name character rules (alphanumerics, `_` and `-`) and must not contain `__`, which separates the agent from the skill in tool names (`<agent>__<skill>`). Agent names are scoped to the service, so they may repeat across services and may equal a top-level name.

| Field           | Type              | Description                                                          |
| --------------- | ----------------- | -------------------------------------------------------------------- |
| `description`   | string            | Instruction for the calling agent (**required**). Prepended to every skill's tool description in `tools/list`. `/mcp/list` does not return it: the entry there is the service, with the service's own `description` |
| `url`           | string            | Base URL the Agent Card is resolved from (**required**). Messages go to the endpoint declared in the card |
| `agentCardPath` | string            | Agent Card path relative to `url` (default `/.well-known/agent-card.json`; when `url` has a path other than `/`, nothing is appended by default and `url` is fetched as is) |
| `headers`       | map[string]string | Extra headers added to Agent Card and message requests               |
| `authValue`     | object            | Static authentication settings (`header`, `prefix`, `value`)         |
| `tokenExchange` | object            | Token Exchange settings (same as [`mcpServers.<name>.tokenExchange`](authentication.md#api-key-token-exchange-tokenexchange)) |
| `skills`        | []string          | Agent Card skill IDs to expose as tools, in this order; IDs missing from the card are skipped with a warning. Unset exposes all skills |
| `timeout`       | duration          | Timeout of one `message/send` (default `60s`)                        |

This is the same as [`agents.<name>`](#agentsname) **minus `oauth2`**, which is rejected here: the OAuth flow is per server, so use `authValue`, `tokenExchange` or `headers`, or a top-level `agents` entry. `service` is ignored here, since the agent's skills belong to the server's service. `authValue` / `tokenExchange` are mutually exclusive.
