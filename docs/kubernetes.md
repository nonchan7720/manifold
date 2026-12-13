# Running on Kubernetes / multiple replicas

[← Documentation](../README.md#documentation) · [日本語](kubernetes_ja.md)

Checklist for running more than one replica (or rolling updates without dropped requests):

- **Use Redis.** The `memory` and `sqlite` stores are per-process, so sessions, OAuth state and tokens are not shared between pods. They are for a single pod only. The gateway logs a warning at startup when it runs on the in-memory store.
- **Set `gateway.encryptKey` and share it across all pods** (e.g. from a Secret). If it is unset, each pod with the in-memory store generates its own random key, and tokens issued by one pod cannot be read by another. With `redis` it is required.
- **WebMCP reverse gateway (`transport: reverse`) is single-replica only.** The browser extension's WebSocket and the `/mcp` calls routed to it must land on the same process; run it as its own single-replica Deployment. Graceful shutdown waits for in-flight HTTP requests only, not for that WebSocket: it is cut when the process exits, and the tabs are unreachable until the extension reconnects.
- **With per-agent stdio sessions (`session.scope: agent`), set `gateway.stdio.advertiseURL`.** An agent's process runs in one pod, its owner. With `advertiseURL`, a request that lands on another pod is forwarded to the owner, so any load balancer works. Without it, each pod starts its own process for the agent, and the state depends on which pod the request lands on ([details below](#routing-stdio-agents-to-the-owner-pod)).
- **With stdio backends, reap zombie processes**: set `shareProcessNamespace: true` on the pod (the pause container becomes PID 1 and reaps them). The gateway is PID 1 otherwise, and the children of stopped stdio processes stay as zombies (see [Isolation and resources](mcp-backends.md#isolation-and-resources)). Stopping the stdio processes at shutdown comes after in-flight requests and can take up to about 20 seconds (all processes in parallel); leave room for it in `terminationGracePeriodSeconds`.
- **Probes**: use `/healthz` for liveness and `/readyz` for readiness. `/readyz` returns `503` as soon as shutdown starts.
- **Graceful shutdown**: use a native `lifecycle.preStop.sleep` hook (the image is distroless, so an `exec` hook running `sleep` does not work). Kubernetes removes a terminating pod from the Service endpoints regardless of readiness, and sends SIGTERM only after `preStop` returns, so the sleep gives the endpoints a chance to stop routing to the pod. Then disable the gateway's own wait with `gateway.shutdown.drainDelay: -1s`; on SIGTERM the gateway waits up to `gateway.shutdown.timeout` (default `30s`) for in-flight requests. Set `terminationGracePeriodSeconds` to at least the `preStop` sleep + `timeout` plus a margin (e.g. `60`). Without a `preStop` hook, leave `drainDelay` at its default (`5s`): the gateway fails `/readyz` and keeps serving for that long before it stops accepting connections.
- **Timeouts**: `gateway.timeouts.readHeader` (`10s`) and `idle` (`120s`) have defaults. `read` / `write` are unlimited by default because MCP Streamable HTTP / SSE and the edge WebSocket are long-lived; setting them also cuts those connections. `gateway.maxRequestBodySize` is off by default; if you set it, keep it above `fileFetch.maxSize` × 4/3 when callers pass base64 file content in tool arguments.
- **Memory**: set `GOMEMLIMIT` to about 80-90% of the container memory limit so the Go GC works harder before the pod is OOM-killed.
- **Autoscaling**: scale on in-flight requests or request rate, not CPU (see [Metrics for autoscaling](observability.md#metrics-for-autoscaling)). With stdio processes, also scale on the number of processes (see [Scaling on stdio processes](observability.md#scaling-on-stdio-processes)).

```yaml
spec:
  terminationGracePeriodSeconds: 60
  shareProcessNamespace: true # with stdio backends: reap zombie processes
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

## Routing stdio agents to the owner pod

With `session.scope: agent`, each agent's process runs in one pod: the pod that received the agent's first request becomes its owner, and records that in Redis. Set `gateway.stdio.advertiseURL` to the address other pods reach this pod at, and every pod forwards that agent's requests to the owner. The agent keeps one process, wherever the load balancer sends its requests.

```yaml
# config
gateway:
  encryptKey: ${ENCRYPT_KEY}
  stdio:
    advertiseURL: http://${POD_IP}:8081 # IPv6: http://[${POD_IP}]:8081
redis:
  addrs: ["redis:6379"]
```

```yaml
# Deployment: pass the pod IP through the downward API
      env:
        - name: POD_IP
          valueFrom:
            fieldRef: { fieldPath: status.podIP }
```

- `advertiseURL` requires the `redis` store. It is `http` / `https` with a host and port only (no path).
- Pods reach each other at their pod IP on the gateway port. If a NetworkPolicy restricts ingress, allow it between the gateway pods. Loopback and link-local addresses are never used as a forward target. Connecting gives up after 5 seconds, so a pod IP that no longer answers (its node went down) does not hold requests for minutes.
- A forwarded request carries the caller's headers, `Authorization` included. With `http://` it crosses the pod network unencrypted, like traffic from an ingress that terminates TLS. Restrict who can reach the gateway port with a NetworkPolicy, or use a service mesh with mTLS. With `https://`, the gateway's certificate must be valid for the pod IP.
- Forwarding streams the response (Streamable HTTP / SSE). A forwarded request carries a header signed with `gateway.encryptKey`, and the owner serves it itself, so a request is forwarded at most once. A client cannot forge that header.
- Ownership lasts while the agent keeps calling. It expires `idleTimeout` + 1 minute after the last request, after the process has stopped.
- When the owner pod starts shutting down, it gives up its agents right away; a crashed pod's agents are released within 15 seconds. The next request starts a new process on another pod. The state in the old process is lost.
- If the owner cannot be reached, the call gets `502` (`{"error":"owner_unavailable"}`). If Redis cannot be reached, the pod serves the request itself, so the agent can briefly have a second process.
- A pod that cannot start an agent's process because it is at its process limit fails that call and gives up being the agent's owner, so the retry can be taken by a pod with room. It does not pick another pod by itself: add pods before the limit is reached (see [Scaling on stdio processes](observability.md#scaling-on-stdio-processes)).
- Store load: the owner checks the store about once every 5 seconds per agent, not on every request. A pod that forwards reads two keys per request, so the less traffic lands on the owner directly, the more reads there are (see [stickiness](#fewer-hops-with-load-balancer-stickiness-optional)). Each process start and stop also writes the agent's history (see [When an agent comes back](mcp-backends.md#when-an-agent-comes-back)).
- During a rolling update from a version without forwarding (or while turning `advertiseURL` on), pods that do not forward start their own process for an agent. Once every pod forwards, each agent has one owner again.

The `manifold_stdio_forwards_total` metric counts forwarded requests (see [Observability](observability.md#scaling-on-stdio-processes)).

### Fewer hops with load balancer stickiness (optional)

Forwarding adds one hop inside the cluster. Stickiness at the load balancer keeps more of an agent's requests on its owner pod and saves that hop. It is optional: forwarding keeps the agent on one process either way.

- **Cookie stickiness (Traefik, AWS ALB)** only works for clients that keep cookies between requests. Many MCP clients do not; for them it has no effect.
- **Header hashing (Envoy Gateway, Istio)** works for any client that sends a header that stays the same per agent, such as an `X-Agent-Id` set by the agent platform. Do not hash on `Authorization`: it changes whenever the token is refreshed. When the replica count changes, some agents hash to another pod; their owner stays the same and those requests are forwarded.

```yaml
# Traefik (IngressRoute): cookie stickiness
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata:
  name: manifold
spec:
  entryPoints: [websecure]
  routes:
    - match: Host(`mcp.example.com`)
      kind: Rule
      services:
        - name: manifold
          port: 8081
          sticky:
            cookie:
              name: manifold_affinity
              httpOnly: true
              secure: true
```

```yaml
# AWS Load Balancer Controller (Ingress): ALB cookie stickiness
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: manifold
  annotations:
    alb.ingress.kubernetes.io/target-type: ip # route to pods, not to node ports
    alb.ingress.kubernetes.io/target-group-attributes: stickiness.enabled=true,stickiness.lb_cookie.duration_seconds=3600
spec:
  ingressClassName: alb
  rules:
    - host: mcp.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: manifold
                port: { number: 8081 }
```

With the controller's Gateway API support, set the same `stickiness.enabled` attribute in the `targetGroupAttributes` of a `TargetGroupConfiguration`. With `target-type: instance`, the ALB sticks to a node and kube-proxy picks the pod, so stickiness does not reach the pod.

```yaml
# Envoy Gateway (Gateway API): header hashing on the HTTPRoute
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: manifold
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: manifold
  loadBalancer:
    type: ConsistentHash
    consistentHash:
      type: Headers
      headers:
        - name: x-agent-id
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

### When the state is lost

An agent's process state is lost when its owner pod terminates (scale-in, a rolling update, an eviction) or when the process stops after `idleTimeout`. Scaling out, or scaling in other pods, does not move an agent. To lose less state on scale-in, scale in slowly (see `scaleDown` in [Scaling on stdio processes](observability.md#scaling-on-stdio-processes)).

Before a rolling update or a rollback, check the [upgrade notes](upgrading.md): each section says what to watch for while old and new Pods run side by side.
