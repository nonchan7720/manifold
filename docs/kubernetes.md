# Running on Kubernetes / multiple replicas

[← Documentation](../README.md#documentation) · [日本語](kubernetes_ja.md)

Checklist for running more than one replica (or rolling updates without dropped requests):

- **Use Redis.** The `memory` and `sqlite` stores are per-process, so sessions, OAuth state and tokens are not shared between pods. They are for a single pod only. The gateway logs a warning at startup when it runs on the in-memory store.
- **Set `gateway.encryptKey` and share it across all pods** (e.g. from a Secret). If it is unset, each pod with the in-memory store generates its own random key, and tokens issued by one pod cannot be read by another. With `redis` it is required.
- **WebMCP reverse gateway (`transport: reverse`) is single-replica only.** The browser extension's WebSocket and the `/mcp` calls routed to it must land on the same process; run it as its own single-replica Deployment. Graceful shutdown waits for in-flight HTTP requests only, not for that WebSocket: it is cut when the process exits, and the tabs are unreachable until the extension reconnects.
- **Set `gateway.publicURL` if you use OAuth.** When unset, the callback URL is built from the request's `Host` (see [Public URL](oauth-clients.md#public-url-gatewaypublicurl)).
- **Probes**: use `/healthz` for liveness and `/readyz` for readiness. `/readyz` returns `503` as soon as shutdown starts.
- **Graceful shutdown**: use a native `lifecycle.preStop.sleep` hook (the image is distroless, so an `exec` hook running `sleep` does not work). Kubernetes removes a terminating pod from the Service endpoints regardless of readiness, and sends SIGTERM only after `preStop` returns, so the sleep gives the endpoints a chance to stop routing to the pod. Then disable the gateway's own wait with `gateway.shutdown.drainDelay: -1s`; on SIGTERM the gateway waits up to `gateway.shutdown.timeout` (default `30s`) for in-flight requests. Set `terminationGracePeriodSeconds` to at least the `preStop` sleep + `timeout` (+ `toolMetrics.shutdownTimeout` when [`toolMetrics`](tool-metrics.md#shutdown-grace-period-on-kubernetes) is enabled, + 6 seconds when [device events](device-tools.md#events) are written to the audit log) plus a margin (e.g. `60`). Without a `preStop` hook, leave `drainDelay` at its default (`5s`): the gateway fails `/readyz` and keeps serving for that long before it stops accepting connections.
- **Timeouts**: `gateway.timeouts.readHeader` (`10s`) and `idle` (`120s`) have defaults. `read` / `write` are unlimited by default because MCP Streamable HTTP / SSE and the edge WebSocket are long-lived; setting them also cuts those connections. `gateway.maxRequestBodySize` is off by default; if you set it, keep it above `fileFetch.maxSize` × 4/3 when callers pass base64 file content in tool arguments.
- **Memory**: set `GOMEMLIMIT` to about 80-90% of the container memory limit so the Go GC works harder before the pod is OOM-killed.
- **Autoscaling**: scale on in-flight requests or request rate, not CPU (see [Metrics for autoscaling](observability.md#metrics-for-autoscaling)).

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

Before a rolling update or a rollback, check the [upgrade notes](upgrading.md): each section says what to watch for while old and new Pods run side by side.
