# A2A agent example

Exposes an [A2A (Agent2Agent)](https://a2a-protocol.org/) agent through Manifold as an MCP server, next to any `mcpServers` you already have.

- Manifold fetches the agent's **Agent Card** from `agents.<name>.url` (`/.well-known/agent-card.json`; both the v0.3 and v1.0 card formats are accepted).
- Every **skill** in the card becomes one MCP tool named after the skill id. Set `skills: [translate, ...]` to expose only the listed skills (in that order); ids missing from the card are skipped with a warning.
- A `tools/call` sends an A2A `message/send` to the endpoint the card declares, with the caller's `sessionId` as the A2A `contextId`.
- Agents can also be attached to a service: write them under `mcpServers.<name>.agents` (see the commented `billing` block in `config.yaml`). The service keeps its own tools at `/mcp/<name>` and gains one tool per exposed skill of each agent, named `<agent>__<skill>` (e.g. `translator__translate`); `tools/call` on such a name is the same A2A `message/send`. `oauth2` is not available for these agents.
- The response context comes back in `_meta.a2a` (`contextId`, `taskId`, `state`, …).

## Run

You need an A2A agent to talk to. Any agent that publishes an Agent Card works; for a quick local one, run one of the [a2a-go examples](https://github.com/a2aproject/a2a-go/tree/main/examples) or the [a2a-samples](https://github.com/a2aproject/a2a-samples) and point `TRANSLATOR_AGENT_URL` at it.

```bash
cd examples/a2a-agent
# Generate once and reuse — see ../README.md
export ENCRYPT_KEY=${ENCRYPT_KEY:-$(openssl rand -base64 32)}
export TRANSLATOR_AGENT_URL=http://localhost:10000
manifold gateway
```

## Try it

```bash
# The agent is listed like any server; ?tools=true lists its skills
curl http://localhost:9999/mcp/list?tools=true
```

Connect from Claude Code and call a skill:

```bash
claude mcp add --transport http translator http://localhost:9999/mcp/translator \
  --header "Authorization: Bearer dummy"
```

Requests to `/mcp/{server_name}` must carry a Bearer token. The gateway does not verify its value for a top-level `agents` entry, so any value works here: `auth.jwt` is a `mcpServers.<name>` setting and an `agents` entry has no such field. If callers of the agent must be authenticated, do it in front of the gateway, or attach the agent to an `mcpServers.<name>` entry that sets `auth.jwt`. In this example the token is not forwarded to the agent either: to authenticate to an agent, set `authValue`, `oauth2` or `tokenExchange` (see [A2A agents](../../docs/a2a-agents.md)).

A call looks like this (tool name = skill id):

```json
{
  "name": "translate",
  "arguments": {
    "sessionId": "session-123",
    "message": "Translate this to Japanese: good morning",
    "data": { "targetLanguage": "ja" },
    "files": [
      { "url": "https://example.com/doc.txt" },
      { "base64": "aGVsbG8=", "filename": "hello.txt", "contentType": "text/plain" }
    ]
  }
}
```

and the result carries the A2A context:

```json
{
  "content": [{ "type": "text", "text": "おはようございます" }],
  "_meta": {
    "a2a": {
      "protocolVersion": "1.0",
      "contextId": "session-123",
      "taskId": "task-42",
      "state": "completed"
    }
  }
}
```

Authentication (`authValue` / `oauth2` / `tokenExchange`), extra headers and [OPA tool authorization](../opa/) work exactly as for `mcpServers`; with authz, the policy sees `server=translator` and `tool=<skill id>`.
