# Design: Per-Agent Sessions for stdio Backends

English | [日本語](stdio-agent-sessions_ja.md)

Status: proposed (under review)

> Nothing in this document is implemented yet. Configuration keys may change before implementation.

## Background and goals

Many MCP servers that run over stdio (browser automation, REPLs, servers that edit files) keep state. Today a stdio backend shares one process with every caller, so the result of one agent's actions is visible to other agents.

This design has three goals:

- Give each agent its own process, and let the agent pick up where it left off without losing its artifacts.
- Control how many processes run at once, and how much disk they use.
- On Kubernetes, scale on the number of processes.

## Requirements

| # | Requirement |
| - | ----------- |
| R1 | Anything the user calls an agent is an agent. The unit (user, user × agent, ...) is not fixed; operators choose it through how an identity profile derives its key |
| R2 | File state (artifacts and so on) survives the loss of a pod or a cluster. Restoring it does not rely on the stdio MCP server. In-memory state (open pages, variables) does not need to survive |
| R3 | A process idle for longer than the idle timeout may be stopped, and R2 still holds |
| R4 | Processes are separated at least per agent |
| R5 | `env` keys reach the process with the case written in the configuration. Configuration values can come from environment variables (so secrets can be passed that way) |
| R6 | Settings that affect scale (limits, idle timeout, workspace size) can be set per MCP server |
| R7 | Works on Kubernetes, Docker and locally, on Linux, macOS and Windows |
| R8 | OPA policies apply to stdio too: the tool list is filtered, and each tool call is authorized. Decisions are made per person (`authz.headers.userID` / `userGroups`) |
| R9 | **Availability**: nothing depends on a particular pod, volume or cluster. In multi-cluster setups and with Deployments, any pod can continue an agent's work |
| R10 | Connecting and listing tools allocate no process and no disk for the agent (agents such as the Claude Agent SDK and Codex always list tools when they connect) |
| R11 | The gateway image stays the current single distroless binary |

## Terms

| Term | Meaning |
| ---- | ------- |
| Agent | Callers whose identity profile derives the same key (identityKey) |
| Agent ID | Hex of `sha256("stdio-agent\0" + server + "\0" + identityKey)`. The identity key can contain secrets (a header value, for example), so store keys and logs use this instead |
| Runner | The component that starts and runs stdio processes (`manifold runner`). It runs in an image that has the runtime (Node.js, Python, ...) |
| Workspace | The directory an agent's process reads and writes. The process's `HOME`, working directory and `TMPDIR` live under it |
| Version (manifest) | The list of files in a workspace at a point in time (path, hash, size, mode). The authoritative copy lives in object storage |
| Catalog | The description of a server: its tool list and so on. It does not depend on the agent |

## Architecture

```mermaid
flowchart LR
  A[Agent] -->|MCP / HTTP| G[Gateway<br/>distroless]
  G -->|tools/list etc.| C[(Catalog<br/>cache)]
  G -->|tools/call etc.<br/>routed by agent ID| R1[Runner 1]
  G --> R2[Runner 2]
  R1 --> P1[Process for<br/>agent A]
  R2 --> P2[Process for<br/>agent B]
  R1 <-->|restore / commit / lease| S[(S3-compatible<br/>object storage)]
  R2 <--> S
```

| Component | Role | Image |
| --------- | ---- | ----- |
| Gateway (`manifold gateway`) | Authentication, agent identification, OPA, catalog, routing to runners | The official distroless image (unchanged) |
| Runner (`manifold runner`) | Per-agent processes, workspace restore and commit, limits, idle reaping | Built by the user: an image with the runtime plus the `manifold` binary copied in ([sample](../../examples/stdio-runner/)) |
| Object storage | The authoritative copy of workspaces, and per-agent leases | S3-compatible, with conditional writes |

Runners are split into pools by runtime (one for Node.js, one for Python, ...). Each server picks its pool with `session.runner`. A single image with every runtime is avoided because it grows large and cannot scale each runtime separately.

The runner is a subcommand of the same `manifold` binary. When `gateway.stdio.runners` is not set, the gateway runs a runner inside itself (as stdio works today). Locally you keep using the single binary (R7).

## Configuration (proposed)

The gateway and the runner read the same configuration file. Secrets reach the runner through `${VAR}` in the runner's environment, so the gateway never sees them.

```yaml
identities:
  agents:
    source: jwt
    claim: sub
    issuer: https://idp.example.com
    jwksURL: https://idp.example.com/.well-known/jwks.json

gateway:
  encryptKey: ${ENCRYPT_KEY}
  stdio:
    # Runner pools. When unset, the gateway runs a runner in-process (for local use)
    runners:
      node:
        # DNS name of a headless Service. Runner pods are listed from its A records
        address: manifold-runner-node.manifold.svc.cluster.local:8091
      python:
        address: manifold-runner-python.manifold.svc.cluster.local:8091
    # Shared key that authenticates gateway-to-runner requests (same value on both)
    runnerKey: ${RUNNER_KEY}

runner:
  pool: ${RUNNER_POOL}      # The pool this runner belongs to. It runs only that pool's servers
  port: 8091
  maxProcesses: 50          # Limit on all processes on this runner
  workspace:
    root: /var/lib/manifold/workspaces
    maxDiskSize: 20Gi         # Total workspace size on this runner
    s3:
      bucket: manifold-workspaces
      keyPrefix: workspaces
      forcePathStyle: true    # MinIO and similar
      # Pass the endpoint and credentials with the standard AWS SDK variables
      # (AWS_ENDPOINT_URL_S3, AWS_ACCESS_KEY_ID, ...) or a workload identity such as IRSA

mcpServers:
  files:
    description: Per-agent file operations
    transport: stdio
    command: mcp-server-filesystem
    args: ["."]               # Relative to the working directory (the workspace)
    env:
      API_KEY: ${FILES_API_KEY}   # Key case is passed through as written (R5)
    session:
      scope: agent
      identity: agents
      runner: node            # The pool to run in (required with two or more pools)
      maxProcesses: 40        # Limit on this server's processes (per runner)
      idleTimeout: 10m
      workspace:
        maxSize: 500Mi        # Limit on one agent's workspace
        exclude: ["**/.cache/**"]  # Not saved (can be rebuilt)
      catalog:
        source: process       # process (default) | static
        # file: ./files-tools.json  # with source: static
```

## Gateway

### Method routing (R10)

| Kind | Methods | Handled by |
| ---- | ------- | ---------- |
| Server description | `initialize`, `tools/list`, `prompts/list`, `resources/list`, `resources/templates/list` | The gateway's catalog (shared by all agents) |
| Execution and state reads | `tools/call`, `resources/read`, `prompts/get`, `completion/complete` | The agent's process on a runner |

An agent that only connects and lists tools gets no process and no workspace.

### Catalog

| `session.catalog.source` | Where the list comes from | Fits |
| ------------------------ | ------------------------- | ---- |
| `process` (default) | A runner starts a catalog process, and the gateway caches its list | Servers with a fixed list |
| `static` | The list written in `file`. No process is ever started for listing | Servers whose list changes per session. The operator writes down every tool that can appear |

- With `process`, the list is fetched at startup, then again after a TTL (10 minutes by default) and when the backend sends a list-changed notification.
- Failing to fetch it does not fail gateway startup or health checks (R9). Until it is fetched, list requests return an error, and fetching is retried in the background with backoff.
- The catalog process never receives any agent's calls. It runs in an empty temporary workspace that is never saved.
- A `static` file path is resolved from the working directory, as with `tools.file`. The file has the shape of a `tools/list` result (`name`, `description`, `inputSchema`, `outputSchema`, `annotations`, `_meta`). A command dumps a running server's list in that shape (`manifold stdio dump-catalog <server>`).
- If a tool listed in a `static` file does not exist in the agent's process yet, `tools/call` returns the error the process gives.
- `tools.include` / `exclude` and OPA decisions (R8) apply on top in both cases, as they do today.

### Choosing a runner

- The gateway lists runner pods from the DNS of the headless Service of the pool named by the server's `session.runner` (re-resolved every few seconds). It orders runners by rendezvous hashing on the agent ID.
- It sends to the first runner. If that runner cannot be reached, or refuses because of a limit or the disk budget (`503` with a reason code), it sends to the next one.
- When runners come and go, some agents move to a different runner. In-memory state is not kept (R2), so the new runner restores the workspace and continues.
- Correctness does not depend on where a call goes (leases and versions protect it; see below). Rendezvous hashing is a performance measure that avoids recreating processes.
- In multi-cluster setups, each cluster's gateways send to that cluster's runners. Consistency across clusters is kept by the leases and versions in object storage.

### Between the gateway and runners

- A runner speaks MCP (Streamable HTTP) on a per-agent endpoint, `/v1/servers/{server}/agents/{agentID}/mcp`, and on `/v1/servers/{server}/catalog/mcp` for the catalog. The gateway connects with its existing HTTP backend client.
- Each request carries an HMAC signature made with `runnerKey`, bound to the method, path, agent ID and time (valid for one minute). Runners reject unsigned requests.
- Only the agent ID reaches the runner. Neither the identity key nor the user's token does.

## Runner

### Processes

- One process per agent (R4). `env` keys are passed as written (R5).
- Each process starts in its own process group and is stopped together with its descendants (Linux and macOS). On Windows the process itself is stopped.
- A process unused for `idleTimeout` is stopped (R3). Every call has already been committed, so nothing more needs saving at that point.

### Restoring and committing workspaces (R2)

Layout in object storage:

```text
<keyPrefix>/<server>/<agentID>/manifest.json   Manifest (the latest version)
<keyPrefix>/<server>/<agentID>/blobs/<sha256>  File contents, keyed by content hash
<keyPrefix>/<server>/<agentID>/lease.json      Lease (see below)
```

**Restore**: before starting a process, the runner reads the latest manifest, downloads the file contents in parallel, and unpacks them into `<root>/<server>/<agentID>/`. The path is the same on every runner, so servers that write absolute paths into their files keep working.

**Commit**: after each request to the process (anything other than the catalog kind) completes, and before its result is returned:
1. Walk the workspace and find files changed since the previous version (size and modification time decide; only changed files are hashed) and files that were removed. Paths matching `exclude` are skipped.
2. Upload only contents that are not stored yet.
3. Write the new manifest, conditional on the ETag of the manifest that was restored (`If-Match`). The commit is complete when this write succeeds.
4. Delete contents that the new manifest no longer references.

- Because the result is returned only after the commit completes, artifacts of every call the agent saw complete survive a runner crash.
- If the runner crashes midway, the manifest stays at the previous version and the agent sees the call fail. The agent can retry.
- If the commit fails (storage outage, or another runner advanced the version first), the call returns an error. The local workspace is discarded, and the next call restores from the latest version. Only changes the agent was never told were complete are lost, so R2 holds.
- If the workspace exceeds `maxSize`, nothing is committed and the call returns an error saying so.

### Per-agent leases (R9)

Calls for the same agent run one at a time, across runners and clusters.

- A runner takes `lease.json` with a conditional write to object storage: `If-None-Match: *` when it does not exist, `If-Match: <ETag>` when it has expired.
- While it has calls in flight, the holder extends the lease every 5 seconds (to 15 seconds ahead). When no call is in flight, it releases the lease by setting the expiry to now.
  - Holding the lease for the whole life of the process would block other clusters from serving that agent for up to `idleTimeout`, so the lease is held only during calls.
- Concurrent calls on the same runner share one lease. Other runners wait until it is released or expires (up to `callTimeout`).
- After taking the lease, a runner compares its local workspace version with the latest manifest. If it is stale, the runner stops the process, restores again and restarts (in-memory state is not kept).
- If the holder crashes, the lease expires within 15 seconds and another runner continues.
- Even if a lease is broken somehow (clock skew, a long pause), the manifest's `If-Match` makes the later writer fail, so no update is lost.
- Expiry is time-based, so runners are expected to keep their clocks in sync with NTP (with 5 seconds of allowance for skew).

### Limits and disk (R6)

| Setting | Counts | When exceeded |
| ------- | ------ | ------------- |
| `mcpServers.<name>.session.maxProcesses` | Processes of that server (per runner) | The runner refuses with `503`, and the gateway tries the next runner |
| `runner.maxProcesses` | All processes on the runner | Same |
| `runner.workspace.maxDiskSize` | Total workspace size on the runner. Starting a process reserves that server's `workspace.maxSize` | Same |
| `mcpServers.<name>.session.workspace.maxSize` | One agent's workspace | Nothing is committed and the call returns an error |

- Sizes are written in the same format as Kubernetes resources (`500Mi`, `10Gi`, `1G`, ...; `resource.Quantity` from `k8s.io/apimachinery`). Integers are accepted too and read as bytes (the downward API's `resourceFieldRef` passes byte integers).
- Disk is reserved up to the limit when a process starts, so concurrent starts cannot push the total past `maxDiskSize`.
- Runners do not stop other agents' processes to make room. If every runner is full, calls fail, so add runners before that happens ([Autoscaling](#autoscaling)).
- Set the runner pod's `ephemeral-storage` requests and limits to match `maxDiskSize`. When node disk is not enough, use a per-pod generic ephemeral volume. Its contents are only a cache, so availability is not affected.

### Shutdown

On SIGTERM, the runner fails readiness and stops accepting new agents. It waits for in-flight calls to complete (and commit), then stops its processes. Every call is committed as it completes, so shutdown loses no artifacts.

## Failure behavior

| Failure | Behavior |
| ------- | -------- |
| A runner pod dies | In-flight calls fail, and the agent can retry. The lease expires within 15 seconds and the next runner continues from the latest version. Artifacts of completed calls remain |
| A gateway pod dies | In-flight calls fail. Gateways keep no state, so another gateway continues |
| A cluster goes down | Gateways and runners in another cluster continue from the same bucket |
| Object storage is unreachable | Agent calls (execution) fail, so that changes that cannot be saved are never reported as complete. R2 takes priority. Listing (the catalog) is not affected |
| Runners are full | The call goes to the next runner. If all are full, it fails |
| Redis is unreachable | Runners do not coordinate through Redis, so agent calls are not affected (the gateway's auth sessions and the like behave as before) |

Multi-cluster setups must read and write the same bucket from every cluster. Asynchronous cross-region replication does not guarantee the conditional writes that leases rely on, so it cannot hold the authoritative copy.

## Security

- **Gateway secrets**: runners do not get Redis credentials, `encryptKey` and the like. A stdio process inherits only the runner's environment and the `env` values.
- **Gateway to runner**: runners accept only HMAC-signed requests. A NetworkPolicy that lets only gateways reach runners is recommended.
- **Identity keys**: runners, object storage keys and logs only ever see the hashed agent ID.
- **Workspace contents**: they can contain secrets (browser cookies, for example). Limit bucket access to runners and enable server-side encryption (SSE).
- **Isolation between agents**: processes and workspaces are separate per agent. Inside one runner they run as the same OS user, so other processes' command lines and environments are visible through `/proc`. Stronger isolation (a UID or container per agent) is out of scope for this design.
- **Zombie processes**: set `shareProcessNamespace: true` on runner pods (`--init` with plain Docker).

## Autoscaling

So that pools can scale on processes even without a metrics stack such as Prometheus, runners aggregate the pool's load themselves and compute the number of runners it needs (`desiredRunners`). KEDA gets it through the API KEDA expects from an external scaler (gRPC). Anything else gets the same value over HTTP.

```yaml
runner:
  autoscaling:
    targetUtilization: 0.7   # Add runners above this share of the limits (default 0.7)
    externalScaler:
      port: 8092             # KEDA external scaler (gRPC). Not started when unset
      # tls:                 # Serve over TLS (enableTLS / caCert on the KEDA side)
      #   certFile: /etc/manifold/tls/tls.crt
      #   keyFile: /etc/manifold/tls/tls.key
```

### Aggregating load

- Whichever runner is asked returns values for the whole pool. It lists the runners of its pool from the DNS of `gateway.stdio.runners.<pool>.address` (same configuration file), and collects each one's own values (`/v1/load`, signed with `runnerKey`) in parallel (2-second timeout).
- `desiredRunners` is `ceil(max(processes / (processCapacity × targetUtilization), diskReservedBytes / (diskCapacityBytes × targetUtilization)))`, at least 1. Capacity is derived from each runner's `maxProcesses` and `maxDiskSize`.
- A runner that does not answer counts as full, so the pool does not shrink while a runner is failing (erring on the safe side).
- Manifold owns the sizing formula. The scaler only follows this value, so changing `maxProcesses` or `maxDiskSize` does not require changing the scaler's configuration.

### KEDA external scaler

Runners implement the `externalscaler.ExternalScaler` service from KEDA's `externalscaler.proto`. A ScaledObject trigger of `type: external` connects to it directly. Neither Prometheus nor a metrics adapter is needed.

| RPC | Behavior |
| --- | -------- |
| `GetMetricSpec` | Returns `metricName: desired-runners`, `targetSizeFloat: 1` |
| `GetMetrics` | Returns `desiredRunners` in `metricValueFloat`. With the default `metricType` (`AverageValue`), the HPA sizes the pool to `desiredRunners` |
| `IsActive` | Always `true`. Pools never go to zero (because of catalog processes and the latency of the first call) |
| `StreamIsActive`, `StreamMetricSpec` | Not implemented (`Unimplemented`). An `external` trigger never calls `StreamIsActive`, and KEDA falls back to polling when `StreamMetricSpec` is `Unimplemented` |

- The pool is chosen with `pool` in the trigger's `metadata` (KEDA passes `metadata` as is in `scalerMetadata`). A pool other than the runner's own gets `InvalidArgument`.
- Why the target is fixed at 1 and the count goes in the value: KEDA reads `GetMetricSpec` only at the start. If it returned a target (say, "14 processes per runner"), KEDA would keep using the old target after the limits are changed. Returning the count as the value makes configuration changes apply from the next poll. Current load is visible in the HTTP response and the metrics.
- If every runner of a pool is down, KEDA cannot reach the scaler. Set the ScaledObject's `fallback` (`failureThreshold`, `replicas`).
- gRPC is plaintext by default: use it only inside the cluster, with a NetworkPolicy that lets only KEDA reach it. Setting `tls` serves it over TLS.
- The proto is a copy of KEDA's (Apache-2.0) kept in the repository, with generated code. The KEDA Go module is not added as a dependency (only the proto is needed, and the module pulls in a lot).

### HTTP (outside KEDA)

**`GET /v1/pools/{pool}/load`** (on the runner port) returns the same aggregate as JSON.

```json
{
  "pool": "node",
  "runners": 3,
  "reporting": 3,
  "processes": 31,
  "processCapacity": 60,
  "diskReservedBytes": 12884901888,
  "diskCapacityBytes": 32212254720,
  "desiredRunners": 3
}
```

The response holds numbers only, no agent identifiers. Like `/metrics`, it has no authentication; limit who can reach it with a NetworkPolicy.

### By environment

| Environment | How |
| ----------- | --- |
| KEDA | Connect a `type: external` trigger to the external scaler (the default in the [sample](../../examples/stdio-runner/k8s/keda.yaml)). Works with or without Prometheus |
| KEDA and Prometheus / Datadog / CloudWatch etc. | The same works. Reading `manifold_stdio_processes` and the like with that backend's scaler works too ([Prometheus example](../../examples/stdio-runner/k8s/keda-prometheus.yaml)) |
| HPA only (no KEDA) | HPA cannot read processes directly. Install an external metrics adapter (KEDA or similar). If that is not possible, use a CPU and memory HPA and set `minReplicas` to "expected concurrent agents ÷ (`maxProcesses` × `targetUtilization`)" |
| Outside Kubernetes (Docker, ECS, ...) | An external autoscaler or script reads `/v1/pools/{pool}/load`. Metrics sent over OTLP work too |

## Observability

| Metric (runner) | Type | Meaning |
| --------------- | ---- | ------- |
| `manifold_stdio_processes` | gauge | Running processes (`server`) |
| `manifold_stdio_process_rejections_total` | counter | Starts refused by a limit (`server`, `limit`: `server` / `runner` / `disk`) |
| `manifold_stdio_workspace_disk_bytes` | gauge | Reserved disk |
| `manifold_stdio_process_starts_total` / `_start_duration_seconds` | counter / histogram | Number and duration of starts, restore included (`server`, `result`) |
| `manifold_stdio_process_stops_total` | counter | Stops (`server`, `reason`: `idle` / `exited` / `shutdown` / `stale`) |
| `manifold_stdio_workspace_restore_duration_seconds` / `_bytes` | histogram | Restore duration and size |
| `manifold_stdio_workspace_commit_duration_seconds` / `_bytes` | histogram | Commit duration and size |
| `manifold_stdio_workspace_commit_failures_total` | counter | Failed commits (`reason`: `conflict` / `storage` / `too_large`) |
| `manifold_stdio_lease_wait_seconds` | histogram | Time spent waiting for a lease |

Autoscale runners on `desiredRunners` from [Autoscaling](#autoscaling), or on these metrics (`manifold_stdio_processes` and `manifold_stdio_workspace_disk_bytes`). Gateways keep scaling on request volume or CPU.

## Compatibility

- **Configuration**: a stdio server without `session` keeps sharing one process inside the gateway. Without `gateway.stdio.runners`, agent-scoped servers also run inside the gateway. Existing configurations keep working. Running `shared`-scope servers on runners is out of scope for this design (if needed, `session.runner` can be extended to `shared`).
- **Persistent data**: Redis / SQLite keys and values do not change. Workspaces only use new keys in object storage.
- **Rolling updates and rollback**: older versions do not know `session`. Rolling back makes agent scope unavailable, but the authoritative copies stay in object storage, so upgrading again continues where agents left off.
- **Case of `env` keys (R5)**: configuration loading currently lowercases them. This is fixed as a bug. Configurations that wrote uppercase keys will see the variable name the process receives change (from `api_key` to `API_KEY`), so this goes into `docs/upgrading`.

## Rejected alternatives

| Alternative | Why it was rejected |
| ----------- | ------------------- |
| Pin each agent to an owner pod and forward from other pods | Pod IPs are unreachable across clusters. When the owner pod dies, calls fail until the ownership expires (R9) |
| Keep workspaces on a shared (RWX) volume | Does not work across clusters or with Deployments (R9) |
| Save the workspace only when the process stops | When a pod dies, artifacts after the last save are lost (R2) |
| Checkpoint in-memory state with CRIU | Out of scope (R2). Linux only (R7), and needs privileges |
| Record tool calls and replay them to rebuild state | Repeats side effects (sending mail, for example) |
| Tell the agent that its state was lost | The requirement is not to lose it (R2); telling the agent does not meet it |
| Put runtimes in the gateway image (user-built, or official images with runtimes) | Loses the benefits of distroless, and stdio processes could see the gateway's secrets. The set of runtime combinations to maintain officially keeps growing (R11) |
| Start the agent's process when it lists tools at connect time | With thousands of agents that always list on connect, an unused process and a restore run for every connection (R10) |
| Add agent identity to the OPA input | Not required (R8). The identity key can contain secrets, which would leak into OPA decision logs as is |
| Have Manifold implement the Kubernetes external metrics API (an APIService) for HPA to read directly | Rebuilds what KEDA already is, and needs permission to register a cluster-wide API |
| Return processes and disk from the external scaler as two metrics, with targets derived from the configuration | KEDA reads targets (`GetMetricSpec`) only at the start, so it keeps the old targets after the limits change |
| Read the HTTP value with KEDA's `metrics-api` scaler | Works, but the external scaler is the connection KEDA is designed for, and it carries the pool in `scalerMetadata`. HTTP stays for everything other than KEDA |
| Let KEDA aggregate each runner's values with `aggregateFromKubeServiceEndpoints` of the `metrics-api` scaler | How a runner that does not answer is handled is undocumented, so the safe behavior (count it as full and do not shrink) cannot be guaranteed. Not usable outside KEDA |
| Aggregate load in the gateway | The gateway sits on the external request path. Scaling is the runners' concern, so the gateway stays out of it |
| Evict other agents' idle processes when full | Trying the next runner is enough. Every call is already committed, so eviction would not lose artifacts, but moving the call has less impact. Can be added if needed |

## Assumptions to verify

- **Conditional writes**: the target object storage supports `If-None-Match: *` and `If-Match` on `PutObject`. Runners test the bucket at startup and refuse to start if it is unsupported (so leases are never lost silently).
  - AWS S3 supports them.
  - RustFS 1.0.7 (single node) was checked with the AWS SDK for Go v2. `If-None-Match: *` on an existing key and `If-Match` with a stale ETag both return `412 PreconditionFailed`. With 30 concurrent conditional writes, exactly one succeeded in each of 5 runs. The [sample](../../examples/stdio-runner/) uses it.
  - MinIO is not used in the sample, because container images of its community edition are no longer published.
  - Other S3-compatible stores, and RustFS in distributed mode, are checked during implementation.
- **Restore and commit time**: measured with representative servers (file operations, browser) at several workspace sizes, to pick defaults for `maxSize` and `exclude`.

## Implementation order

1. Align configuration groundwork (separate PR). Fix the `env` key case bug. Let size settings (`gateway.maxRequestBodySize`, `fileFetch.maxSize`) accept the Kubernetes resource format (`10Mi`, ...) in addition to integer bytes.
2. The runner (`manifold runner`), routing from the gateway, and the catalog. Workspaces are still temporary.
3. Workspace restore, commit and leases.
4. Autoscaling (load aggregation, the KEDA external scaler, HTTP), metrics, documentation and samples.

Step 1 also affects existing configurations and ships first. Rolling back to an older version cannot read sizes such as `10Mi`, so this goes into `docs/upgrading`. Steps 2–4 are not released until all are in (so `scope: agent` never ships without meeting R2).

## Handling of PR #530

The PR is reworked to match this design.

- **Kept**: agent identification (reusing identity profiles), process limits and idle reaping, stopping whole process trees, metrics, compatibility of the `shared` scope.
- **Removed**: pod-to-pod forwarding and the owner registry (`gateway.stdio.advertiseURL`, `PeerTransport`, store `SetNX` / `CompareAndDelete`), `notifyRestart` and agent history, and isolation by temporary directory alone (replaced by workspaces).
