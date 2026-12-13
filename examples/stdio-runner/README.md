[日本語](README_ja.md)

# stdio Runner (Per-Agent Sessions) Sample

> **This sample is at the design stage and does not run yet.** `manifold runner`, `gateway.stdio.runners` and `session.workspace` / `catalog` / `runner` are proposals in the [design document](../../docs/design/stdio-agent-sessions.md) and are not implemented. Once they are, this sample will be made runnable as is.

A setup that runs stdio MCP servers as one process per agent. Agents' files are saved to S3-compatible object storage, so any pod in any cluster can continue an agent's work.

## Components

| Component | Image | Role |
| --------- | ----- | ---- |
| Gateway | The official distroless image | Authentication, agent identification, OPA, tool lists (catalog), routing to runners |
| Runner (Node.js) | [`runner-node.Dockerfile`](runner-node.Dockerfile) | Processes for `files` (`@modelcontextprotocol/server-filesystem`) |
| Runner (Python) | [`runner-python.Dockerfile`](runner-python.Dockerfile) | Processes for `git` (`mcp-server-git`) |
| Object storage | RustFS (compose only) | The authoritative copy of workspaces, and per-agent leases |

Runtimes (Node.js, Python) only go into runner images. The gateway image stays distroless, and runners never get `ENCRYPT_KEY` or Redis credentials.

## Files

| File | Contents |
| ---- | -------- |
| [`config.yaml`](config.yaml) | Configuration read by both the gateway and runners (for compose; agents are identified by a header) |
| [`git-tools.json`](git-tools.json) | Tool list of the `git` server (an example of `catalog.source: static`). It is the `tools/list` result of `mcp-server-git` 2026.12.11, unchanged |
| [`runner-node.Dockerfile`](runner-node.Dockerfile) / [`runner-python.Dockerfile`](runner-python.Dockerfile) | Runner images. They copy the `manifold` binary from the official image and install the MCP servers at build time |
| [`compose.yaml`](compose.yaml) | Runs everything locally (gateway, two runners, RustFS, bucket creation) |
| [`k8s/`](k8s/) | Kubernetes manifests (kustomize): gateway, two runner pools (headless Services, per-pod volumes), NetworkPolicy, KEDA (with or without Prometheus) |

## Building a runner image

```dockerfile
ARG MANIFOLD_VERSION=v1.28.1
FROM ghcr.io/nonchan7720/manifold:${MANIFOLD_VERSION} AS manifold

FROM node:24-trixie-slim
RUN npm install --global --omit=dev @modelcontextprotocol/server-filesystem@2.4.3
COPY --from=manifold /usr/local/bin/manifold /usr/local/bin/manifold
USER node
CMD ["manifold", "runner", "--config", "/etc/manifold/config.yaml"]
```

- `manifold` is a statically linked binary, so it runs on any base image.
- Install MCP servers at build time and pin their versions. Fetching them with `npx -y` or `uvx` on every start makes starts slow and turns a registry outage into failed starts.
- Run as a non-root user that can write `runner.workspace.root`.

## Local (Docker Compose)

```bash
export ENCRYPT_KEY=$(openssl rand -base64 32) RUNNER_KEY=$(openssl rand -base64 32)
mkdir -p tmp
docker compose up --build
```

Agents are identified by the `X-Agent-ID` header (for local use; use `source: jwt` in production).

```bash
claude mcp add --transport http files http://localhost:9999/mcp/files \
  --header "Authorization: Bearer dummy" --header "X-Agent-ID: alice"
```

- `tools/list` is served from the catalog, so connecting starts no process. `files` gets its list from the runner's catalog process, and `git` from `git-tools.json`.
- On the first `tools/call`, a runner restores `alice`'s workspace and starts the process. Before returning the result, it saves the changed files to RustFS.
- Files already saved are still there after the runner restarts (`docker compose restart runner-node`).

## Kubernetes

```bash
kubectl create namespace manifold
kubectl -n manifold create secret generic manifold-gateway \
  --from-literal=ENCRYPT_KEY="$(openssl rand -base64 32)" \
  --from-literal=RUNNER_KEY="$RUNNER_KEY" \
  --from-literal=REDIS_PASSWORD="$REDIS_PASSWORD"
kubectl -n manifold create secret generic manifold-runner \
  --from-literal=RUNNER_KEY="$RUNNER_KEY"
kubectl apply -k k8s/
```

- **Gateways** are a multi-replica Deployment. They share auth sessions through Redis (see [Kubernetes](../../docs/kubernetes.md)).
- **Runners** are a Deployment plus a headless Service per pool. The gateway lists runner pods from the headless Service name and picks one per agent.
- **The workspace volume** is a per-pod ephemeral volume. Its contents are only a copy of object storage, so nothing is lost when a pod goes away. Size it to match `runner.workspace.maxDiskSize`.
- **Object storage credentials** come from IRSA / EKS Pod Identity / GKE Workload Identity or similar. For an S3-compatible store, add `AWS_ENDPOINT_URL_S3`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` to the `manifold-runner` Secret and set `forcePathStyle: true`.
- **Multi-cluster** setups use the same bucket from every cluster (cross-region replicas cannot be used).
- **Autoscaling** works per runner pool, without Prometheus.
  - [`k8s/keda.yaml`](k8s/keda.yaml): runners implement KEDA's external scaler API (gRPC, port 8092), so a `type: external` trigger connects to them directly. Manifold computes the number of runners needed from running processes and reserved disk (`runner.autoscaling.targetUtilization`). A `fallback` covers the case where every runner is down.
  - [`k8s/keda-prometheus.yaml`](k8s/keda-prometheus.yaml): an alternative for clusters with Prometheus, scaling on `manifold_stdio_processes` and `manifold_stdio_workspace_disk_bytes`. Use it in place of `keda.yaml` in `kustomization.yaml`.
  - For clusters without KEDA and for other environments, see the [design document](../../docs/design/stdio-agent-sessions.md#autoscaling).

## Object storage requirements

Leases and versions rely on conditional writes on `PutObject` (`If-None-Match: *` and `If-Match`). Runners refuse to start on a store that does not support them.

| Store | Status |
| ----- | ------ |
| AWS S3 | Supported |
| RustFS 1.0.7 | Checked (single node; with 30 concurrent conditional writes, exactly one always succeeded) |
| Other S3-compatible stores | To be checked during implementation |
