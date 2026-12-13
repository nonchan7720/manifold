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
| `stdio` | The process started with `command` / `args` / `env` | Connects on the first request, so the gateway does not depend on the backend at startup. By default all callers share one session (process); with `session.scope: agent` each agent gets its own process (see [Per-agent sessions](#per-agent-sessions-session)) |
| `reverse` | WebMCP tools that live in a browser tab | See the [WebMCP reverse gateway design document](design/webmcp-reverse-gateway.md) and the [browser extension](../tools/extension/README.md) |

One request to a backend (`tools/call`, `tools/list`, and so on) is bounded by `callTimeout` (default `60s`). Every field is listed under [`mcpServers.<name>`](configuration.md#mcpserversname).

## Per-agent sessions (`session`)

Many stdio MCP servers (browser automation, REPLs, editors that remember open files, and so on) keep state inside the process. By default (`session.scope: shared`) every caller shares one process, so one agent's actions show up for another agent. With `session.scope: agent`, Manifold starts one process per agent and sends each agent's calls to its own process.

```yaml
identities:
  agents:
    source: jwt
    claim: sub
    issuer: https://idp.example.com
    jwksURL: https://idp.example.com/.well-known/jwks.json

gateway:
  stdio:
    maxProcesses: 50 # total stdio processes this pod may run

mcpServers:
  browser:
    description: A browser per agent
    transport: stdio
    command: npx
    # --isolated: keep each process's browser profile in memory. Without it,
    # every process uses the same profile directory and they conflict.
    args: ["@playwright/mcp@latest", "--isolated"]
    session:
      scope: agent
      identity: agents   # identities profile that identifies the agent
      maxProcesses: 40   # limit on this server's agent processes
      idleTimeout: 10m   # stop a process unused for this long
```

### Identifying the agent

The identity profile named by `session.identity` (`jwt` / `header` / `introspection`) derives the agent's key from the request. Profiles are written the same way as for the WebMCP reverse gateway (see [User identification (identity profiles)](design/webmcp-reverse-gateway.md#user-identification-identity-profiles)).

- A request whose key cannot be derived gets `401`; if the identity source (a JWKS or introspection endpoint) is unreachable, it gets `503`.
- Downstream authentication (the Bearer check and `auth.jwt`) still runs before identification.
- Manifold serves MCP over stateless HTTP, so it identifies agents by identity rather than by `Mcp-Session-Id`. A client that reconnects keeps its process as long as its key stays the same.
- To keep the same process across token refreshes, derive the key from a value that refreshes don't change, such as the JWT `sub`.

### Starting and stopping processes

- An agent's process starts on its first backend call (such as `tools/list` or `tools/call`); `initialize` alone does not start one.
- A process unused for `idleTimeout` (default `10m`) after its last call completes is stopped. A process with a call in progress is never stopped.
- If a process exits on its own, the next call starts a new one.
- In every case the state inside the process is lost. All processes are stopped when the gateway shuts down.
- Stopping a process stops its whole process tree (on Linux and macOS). Manifold starts each process in its own process group, and after the process exits it sends `SIGTERM` to what is left in the group (children such as the `node` started by `npx`, or a browser), then `SIGKILL` after 3 seconds. On Windows only the process itself is stopped.

### When an agent comes back

Pods are replaced and idle processes are stopped, so an agent that comes back after a while (a long break, a weekend) usually gets a new process, often on another pod. Its previous state is gone, and an agent that does not know it would carry on as if its pages or variables were still there.

With `session.notifyRestart` (default `true`), Manifold tells it. When it starts a new process for an agent that had one before, the agent's next `tools/call` is not executed and returns a tool error instead:

> The backend process for this agent was restarted (after being idle, after the process exited, or after the gateway was replaced), so its previous state (open pages, logins, variables and so on) is lost. This call was not executed. Set up the state again if needed, then retry.

- Only the first `tools/call` after the restart gets it; `tools/list` and the following calls run as usual.
- Whether an agent had a process is kept in the store (`stdio:agent:<hash>`, without the identity itself) for 7 days after its last process started or stopped, so it works across pods. With the in-memory store it is lost when the pod restarts.
- If the store cannot be reached, the call runs without the notice.
- Set `notifyRestart: false` for servers whose state the agent does not depend on.
- Raising `idleTimeout` keeps state for longer breaks, but the processes of absent agents keep their memory and count toward the limits (and toward autoscaling on the process count). Prefer a short `idleTimeout` with the notice.

### Limiting the number of processes

Each process uses the container's memory and CPU, so derive the limits from the pod's `resources.limits`.

| Setting | What it counts |
| ------- | -------------- |
| `session.maxProcesses` | That server's agent processes |
| `gateway.stdio.maxProcesses` | Every stdio process in the pod, including `shared` ones |

- At the limit, a call from an agent that has no process yet fails without starting one (`stdio process limit reached`). Agents that already have a process keep using it.
- Manifold never stops another agent's process to make room, since that would lose that agent's state while it may still be working. Room frees up when a process is stopped for idleness or exits.
- With multiple replicas, a pod that cannot start an agent's process gives up being its owner, so the agent's retry can be taken by a pod with room.
- Add pods before the limit is reached. To autoscale on the number of processes, see [Observability](observability.md#scaling-on-stdio-processes).

### Isolation and resources

An agent's process is a separate OS process, not a sandbox. Keep these in mind before giving agents of different users their own processes:

- **Files**: each process gets its own temporary directory (`TMPDIR`, `TMP` and `TEMP`), removed when the process stops; set `TMPDIR` in `env` to override it. Everything else (the working directory, `HOME`, caches) is shared by all processes. A server that keeps state in a fixed path (a browser profile, a history file) makes the processes conflict or see each other's data: start it in an isolated mode, as `--isolated` above does.
- **Privileges**: the processes run as the gateway's user, with the gateway's environment variables (including any secret passed to the gateway as one) and network access. A process of the same user can also read the others' command lines and environment variables under `/proc` (and, depending on the kernel's ptrace settings, their memory). Only run servers you trust with that.
- **Memory**: Manifold does not limit a single process. One process that grows without bound can get the whole pod OOM-killed, which stops every agent's process. Cap it with the server's own options where it has them (for Node.js, `NODE_OPTIONS: --max-old-space-size=512` in `env`), and size `maxProcesses` from the pod's memory limit.
- **Zombie processes**: when a process's children are stopped after the process itself, they become children of PID 1. If PID 1 is the gateway itself (the default when the container runs only `manifold`), nothing reaps them and they stay as zombie entries in the process table. In Kubernetes, set `shareProcessNamespace: true` on the pod so the pause container reaps them; with plain Docker, run with `--init`.

### Other notes

- `/mcp/list?tools=true` is not tied to an agent, so it starts one process dedicated to the tool catalog. That process counts toward the limits and is stopped after `idleTimeout`.
- Processes live in the memory of one pod, the agent's owner. With multiple replicas, set `gateway.stdio.advertiseURL` so that requests landing on other pods are forwarded to the owner (see [Routing stdio agents to the owner pod](kubernetes.md#routing-stdio-agents-to-the-owner-pod)).

## MCP Apps (`apps`)

An MCP backend (`http` / `stdio`) can serve [MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps): tools carrying `_meta.ui.resourceUri`, whose `ui://` resource (`text/html;profile=mcp-app`) the host renders. Manifold forwards `resources/list`, `resources/templates/list` and `resources/read` to the backend, and advertises the `resources` capability on these endpoints.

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

Toward the backend, an `http` backend is told the caller supports MCP Apps (in its `initialize`) only when Manifold treats the caller as supporting them. A `stdio` backend's session can serve several callers (even with `session.scope: agent`, one agent may call from hosts with and without UI support), so it is always told so; Manifold strips the UI for callers that don't support it. Tools with a UI should still return text content, for those callers.

Resources are not subject to tool authorization or `tools.include` / `exclude`; only the endpoint's authentication applies.

## Related

- [Authentication](authentication.md) — authenticating to the backend. For an `http` backend without `oauth2`, Manifold discovers OAuth 2.1 automatically (see [Downstream client registration](oauth-clients.md#mapping-downstream-clients-to-upstream-clients) and [Upstream CIMD](cimd/upstream-cimd.md))
- [Choosing which tools to expose](tool-selection.md) and [Filtering tool results](result-filter.md)
- [Tool authorization](authorization.md), [Guardrails](guardrails.md), [Audit log](audit-log.md)
