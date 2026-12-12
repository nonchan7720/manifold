# Running on Kubernetes / multiple replicas

[← Documentation](../README.md#documentation) · [日本語](kubernetes_ja.md)

Checklist for running more than one replica (or rolling updates without dropped requests):

- **Use Redis.** The `memory` and `sqlite` stores are per-process, so sessions, OAuth state and tokens are not shared between pods. They are for a single pod only. The gateway logs a warning at startup when it runs on the in-memory store.
- **Set `gateway.encryptKey` and share it across all pods** (e.g. from a Secret). If it is unset, each pod with the in-memory store generates its own random key, and tokens issued by one pod cannot be read by another. With `redis` it is required.
- **WebMCP reverse gateway (`transport: reverse`) is single-replica only.** The browser extension's WebSocket and the `/mcp` calls routed to it must land on the same process; run it as its own single-replica Deployment. Graceful shutdown waits for in-flight HTTP requests only, not for that WebSocket: it is cut when the process exits, and the tabs are unreachable until the extension reconnects.
- **With per-agent stdio sessions (`session.scope: agent`), route each agent to the same pod.** An agent's process runs in the pod that received its request. A request that lands on another pod starts a new process there, without the state. Route with consistent hashing on a value that stays the same per agent, at the ingress or service mesh ([example below](#routing-stdio-agents-to-the-same-pod)).
- **Probes**: use `/healthz` for liveness and `/readyz` for readiness. `/readyz` returns `503` as soon as shutdown starts.
- **Graceful shutdown**: use a native `lifecycle.preStop.sleep` hook (the image is distroless, so an `exec` hook running `sleep` does not work). Kubernetes removes a terminating pod from the Service endpoints regardless of readiness, and sends SIGTERM only after `preStop` returns, so the sleep gives the endpoints a chance to stop routing to the pod. Then disable the gateway's own wait with `gateway.shutdown.drainDelay: -1s`; on SIGTERM the gateway waits up to `gateway.shutdown.timeout` (default `30s`) for in-flight requests. Set `terminationGracePeriodSeconds` to at least the `preStop` sleep + `timeout` plus a margin (e.g. `60`). Without a `preStop` hook, leave `drainDelay` at its default (`5s`): the gateway fails `/readyz` and keeps serving for that long before it stops accepting connections.
- **Timeouts**: `gateway.timeouts.readHeader` (`10s`) and `idle` (`120s`) have defaults. `read` / `write` are unlimited by default because MCP Streamable HTTP / SSE and the edge WebSocket are long-lived; setting them also cuts those connections. `gateway.maxRequestBodySize` is off by default; if you set it, keep it above `fileFetch.maxSize` × 4/3 when callers pass base64 file content in tool arguments.
- **Memory**: set `GOMEMLIMIT` to about 80-90% of the container memory limit so the Go GC works harder before the pod is OOM-killed.
- **Autoscaling**: scale on in-flight requests or request rate, not CPU (see [Metrics for autoscaling](observability.md#metrics-for-autoscaling)). With stdio processes, also scale on the number of processes (see [Scaling on stdio processes](observability.md#scaling-on-stdio-processes)).

```yaml
spec:
  terminationGracePeriodSeconds: 60
  containers:
    - name: manifold
      lifecycle:
        preStop:
          sleep: { seconds: 10 } # with gateway.shutdown.drainDelay: -1s
      env:
        - name: GOMEMLIMIT
          value: 900MiB # container limit: 1Gi
      readinessProbe:
        httpGet: { path: /readyz, port: 8081 }
      livenessProbe:
        httpGet: { path: /healthz, port: 8081 }
      resources:
        limits:
          memory: 1Gi
```

## Routing stdio agents to the same pod

Hash on a header that stays the same per agent (for example an `X-Agent-Id` set by the agent platform). Hashing on `Authorization` moves the agent to another pod every time its token is refreshed. Even when the identity profile is `jwt`, having agents also send a stable header for routing is the reliable choice.

```yaml
# ingress-nginx
metadata:
  annotations:
    nginx.ingress.kubernetes.io/upstream-hash-by: "$http_x_agent_id"
---
# Istio
apiVersion: networking.istio.io/v1
kind: DestinationRule
metadata:
  name: manifold
spec:
  host: manifold
  trafficPolicy:
    loadBalancer:
      consistentHash:
        httpHeaderName: x-agent-id
```

Even with consistent hashing, an agent moves to another pod, and its process state is lost, when:

- **The replica count changes**: some agents are assigned to a different pod. A new process starts there, and the old pod's process is stopped after `idleTimeout`.
- **A pod terminates**: when a pod goes away on scale-in, a rolling update or an eviction, its processes are stopped too.

To lose less state on scale-in, scale in slowly (see `scaleDown` in [Scaling on stdio processes](observability.md#scaling-on-stdio-processes)).

Before a rolling update or a rollback, check the [upgrade notes](upgrading.md): each section says what to watch for while old and new Pods run side by side.
