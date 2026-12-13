# Authorizing stdio Servers That Run Next to the Agent (`transport: local`)

English | [日本語](local-stdio-servers_ja.md)

Status: proposed (under review)

> Nothing in this document is implemented yet. Configuration keys and the API may change before implementation.

## Background

Many stdio MCP servers keep state (browser automation, file operations, ...). When Manifold starts one process and shares it between agents, their state gets mixed. Giving each agent its own process brings routing across pods, keeping state through long absences and isolation between agents, which go far beyond a gateway's job (this was tried in PR #530 and dropped).

If the stdio server runs next to the agent instead (in the agent's own environment), sessions and state stay inside the agent. What remains is policy: which tools each person may use has to be decided centrally by administrators in Manifold.

So the process runs next to the agent, and Manifold takes on only two things:

- **The tool list**: administrators can see the tools and decide who may use them.
- **Decisions**: OPA decides whether a tool may be shown and whether it may be called.

## Requirements

| # | Requirement |
| - | ----------- |
| R1 | Administrators can see the tool list in Manifold (`/mcp/list?tools=true`) before any agent has run the server. Without the list, no policy can be written |
| R2 | stdio servers get the same OPA filtering of the tool list and the same call authorization. The decision input (`user`, `groups`, `server`, `service`, `tool`) and the policies are the same as for existing backends |
| R3 | Manifold does not start stdio processes and keeps neither agent sessions nor state |
| R4 | The gateway image stays the current single distroless binary |
| R5 | Existing configuration and behavior do not change (`transport: stdio` stays as it is) |
| R6 | The relay runs on Linux, macOS and Windows |

## Architecture

```mermaid
flowchart LR
  subgraph E[Agent environment]
    A[Agent] -- stdio --> G[Relay<br/>manifold stdio guard]
    G -- stdio --> P[MCP server]
  end
  G -- decision API<br/>HTTP --> F[Front proxy<br/>verifies the caller, sets headers]
  F --> M[Manifold]
  M --> O[OPA]
  M -.-> C[(Tool list<br/>tools.file)]
  D[Administrator] -- /mcp/list?tools=true --> M
```

| Part | Responsibility |
| ---- | -------------- |
| Manifold | The tool list (for administrators) and the decision API |
| Relay (`manifold stdio guard`) | Starting the MCP server, applying decisions on `tools/list` and `tools/call` |
| Agent | Starts the relay as its MCP server. Sessions and state stay with the agent |

## Manifold configuration

```yaml
mcpServers:
  files:
    description: File operations next to the agent
    transport: local            # Runs next to the agent. Manifold neither starts nor connects to it
    service:                    # Optional, as for other servers
      code: files
    tools:
      file: ./files-tools.json  # Tool list written by manifold stdio generate (required)
      exclude: ["delete_*"]     # Optional, as for other servers
```

- `transport: local` is a new value for servers that run next to the agent. Manifold does not connect to them and does not expose them at `/mcp/<name>`. They are used only for the tool list and the decision API.
- The server name (`files`) is the `server` of the decision input. The agent-side relay is given this name.
- `tools.file` is required. It holds the list written by `manifold stdio generate`.
- `tools.include` / `exclude` work as for other servers. Excluded tools appear neither in the list nor in decisions (always denied).
- `tools.overrides` (renaming and new descriptions) and `tools.resultFilter` cannot be used with `local` (configuration validation rejects them). Renaming would require the relay to rewrite names in both directions between the agent and the process, and shaping results would become the relay's job too.
- `command`, `args` and `env` are not written here. The command to start lives in the agent-side configuration.

## Generating the tool list (`manifold stdio generate`)

Where a runtime is available (a developer machine or CI), start the server once and write its tool list to a file.

```bash
manifold stdio generate -o files-tools.json -- \
  npx -y @modelcontextprotocol/server-filesystem@2.4.3 .

# In CI: check that the list is not stale (exit code 1 on a difference)
manifold stdio generate --check files-tools.json -- \
  npx -y @modelcontextprotocol/server-filesystem@2.4.3 .
```

- It starts the server, runs `initialize` and `tools/list` (with pagination), and writes the result in the shape of a `tools/list` result (`{"tools": [...]}`). Each tool keeps its `name`, `description`, `inputSchema`, `outputSchema` and `annotations` unchanged.
- Tools are sorted by name so that the output is the same every time. Added or removed tools and schema changes can then be reviewed as git diffs.
- `--check` is used the same way as `manifold openapi generate --check`.
- Manifold reads the file at startup and validates the tool names (the existing tool name rules). A missing or unreadable file fails startup.

`/mcp/list?tools=true` returns the file's tools in the same shape as for other servers (`summary` empty, `description` from the file).

## Decision API

The API the relay calls. It uses the existing `Decider` (`AllowedTools` and `Allow`) as is.

### Filtering the list

```http
POST /authz/v1/tools/list
Content-Type: application/json

{"server": "files", "tools": ["read_file", "write_file", "format_disk"]}
```

```json
{"tools": ["read_file"], "unknown": ["format_disk"]}
```

- `tools` carries the tool names the process actually returned.
- The response's `tools` are those in the tool list (`tools.file` with `include` / `exclude` applied) that the policy allows, in the order given.
- `unknown` are tools that are not in the tool list. No policy can have been decided for a tool administrators have not seen, so they are not shown. The relay logs them as a warning, prompting administrators to regenerate the list.

### Authorizing a call

```http
POST /authz/v1/tools/call
Content-Type: application/json

{"server": "files", "tool": "write_file"}
```

```json
{"allowed": false}
```

- A tool that is not in the tool list is always `false`.

### Common rules

- **Identifying the caller**: the same as for the existing `/mcp/<name>`. A front proxy verifies the caller and sets headers such as `authz.headers.userID` / `userGroups`, which Manifold trusts ([Prerequisites](../authorization.md#prerequisites)). The relay only sends the user's credential (the `Authorization` header).
- **With `authz.enabled: false`**: no policy decision is made; only filtering by the tool list applies.
- **Failing closed**: `403` when the caller cannot be identified, `503` on a Decider error. The relay treats anything other than `200` as a denial.
- **A server that is not `transport: local`**, or one that does not exist, gets `404`.
- **Logs**: the same `authz decision` log as today (with `method` such as `POST /authz/v1/tools/call`).
- **Why the path is versioned**: relays are distributed to agent environments, so Manifold and relay versions stay out of step for long periods. Incompatible changes ship under a new version path.

## Relay (`manifold stdio guard`)

Instead of starting the MCP server directly, the agent starts the relay. The relay starts the command after `--` as a child process and relays stdio messages between it and the agent.

```json
{
  "mcpServers": {
    "files": {
      "command": "manifold",
      "args": ["stdio", "guard", "--server", "files", "--",
               "npx", "-y", "@modelcontextprotocol/server-filesystem@2.4.3", "."],
      "env": {
        "MANIFOLD_URL": "https://manifold.example.com",
        "MANIFOLD_TOKEN": "..."
      }
    }
  }
}
```

| Argument / variable | Meaning |
| ------------------- | ------- |
| `--server` | The server name in Manifold's configuration (the `server` of the decision input) |
| `MANIFOLD_URL` (or `--url`) | Where the decision API is called (the front proxy) |
| `MANIFOLD_TOKEN` (or `--token-file`) | The user's credential for the decision API, sent as `Authorization: Bearer` |

Per message:

| Message | Behavior |
| ------- | -------- |
| `tools/list` response (process → agent) | Calls `POST /authz/v1/tools/list` with the tool names in the response and returns only the allowed tools. Paginated responses are filtered page by page |
| `tools/call` request (agent → process) | Calls `POST /authz/v1/tools/call`. If not allowed, the request never reaches the process, and the same error as the existing gateway is returned (JSON-RPC `-32603`, `tool not allowed by policy`) |
| `notifications/tools/list_changed` | Passed through. When the agent lists again, the list is filtered again |
| Anything else | Passed through (`resources/*` and `prompts/*` are outside decisions, as in the existing gateway) |

- **The decision API is unreachable, or answers with anything other than `200`**: `tools/list` returns an empty list and `tools/call` is denied (failing closed).
- **Caching**: `tools/list` decisions are cached for 30 seconds. `tools/call` is never cached and is decided every time, so policy changes apply to calls immediately.
- **Shutdown**: when the agent closes stdin, the relay closes the child's stdin, waits for it to finish, then stops it (with its descendants on Linux and macOS, the process itself on Windows). If the child exits first, the relay exits with the same exit code.
- **Standard error**: the child's stderr is passed through to the agent.
- **Secrets**: the relay never writes `MANIFOLD_TOKEN` to logs, and does not pass it to the child's environment.
- The relay is the same binary as Manifold (statically linked, so copying it into the agent's environment is enough).

## Trust assumptions

The relay runs inside the agent's environment. If the user controls that environment, they can start the server directly without the relay and bypass the decisions. Decisions are therefore effective when:

- **Operators control the agent's execution environment** (containers or images provided by the organization). Users cannot remove the relay.
- **The credentials the server uses are handed out only after a decision** (tokens for external APIs, for example). Bypassing the relay leaves the server without credentials, so nothing can actually be done. This mechanism is out of scope for this design (if needed, the decision API can be extended to return credentials).

When users control their environment and hold the credentials themselves, the relay's decisions only protect against mistakes. The documentation states this assumption plainly.

## Compatibility

- **Configuration**: `transport: local` is a new value and does not affect existing configurations. The behavior of `transport: stdio` does not change.
- **Persistent data**: none is used.
- **Rollback**: older versions do not know `transport: local` and refuse to start with a configuration that uses it. Remove `local` servers from the configuration before rolling back (to be written in `docs/upgrading`).
- **Relay and Manifold versions**: the decision API path is versioned, and incompatible changes ship under a new version.

## Rejected alternatives

| Alternative | Why it was rejected |
| ----------- | ------------------- |
| Manifold starts a process per agent (PR #530) | Needs routing across pods, keeping state through long absences and isolation between agents, which go beyond a gateway's job. The distroless gateway cannot run npx and the like |
| Run processes in a separate component (a runner) and save state to object storage | Amounts to building a sandbox platform. Running as the same OS user is weak isolation, and saved files cannot be guaranteed to be consistent |
| Put a stdio-to-HTTP tool (supergateway, ...) behind Manifold | Manifold would have to hold a connection per agent, which cannot be shared across multiple pods |
| Have agent-side relays report the tool list | The list does not exist until someone runs the server, so administrators cannot decide policy in advance. False reports could add tools |
| Fetch the tool list from a list-only process | Works, but needs a container with the runtime next to the gateway. Start with files, and add something like `tools.url` if asked for |
| Write `command` / `args` in Manifold's configuration for the relay to fetch | The agent-side configuration is enough to say what to start. Drift between the list and reality is handled by not showing tools that are not in the list |
| Add a dedicated key for who starts the server (`runAt`, ...) | One more value of `transport` expresses it |
| Decide inside the relay (distributing policies to relays) | Needs a way to handle policies and caller verification locally. Keeping decisions in Manifold makes policy changes apply everywhere at once and keeps decision logs in one place |

## Implementation order

1. Configuration (`transport: local`, loading and validating `tools.file`), listing in `/mcp/list?tools=true`, and `manifold stdio generate`.
2. The decision API (`/authz/v1/tools/list`, `/authz/v1/tools/call`).
3. The relay (`manifold stdio guard`).
4. Documentation (authorization, MCP backends, configuration reference) and samples.

Step 1 alone already lets administrators see the tool list and write policies.
