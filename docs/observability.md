# Observability (`telemetry`)

[← Documentation](../README.md#documentation) · [日本語](observability_ja.md)

Output settings for traces, metrics, and logs via OpenTelemetry.

| Field             | Type   | Description                                                                   |
| ----------------- | ------ | ----------------------------------------------------------------------------- |
| `serviceName`     | string | Service name                                                                  |
| `environment`     | string | Environment name (`deployment.environment` attribute)                         |
| `gzipCompression` | bool   | Gzip compression for OTLP export                                              |
| `trace`           | object | Trace settings (`enabled`, `http`, `grpc`)                                    |
| `metrics`         | object | Metrics settings (`enabled`, `exporterType`: `push` / `pull`, `http`, `grpc`) |
| `logs`            | object | Log settings (`enabled`, `http`, `grpc`)                                      |

For the `http` / `grpc` exporters, specify `addr` (host:port) or `url`, plus an optional `headers` map of extra request headers (e.g. for a SaaS OTLP endpoint that requires an `Authorization` header). `grpc` also accepts `insecure`. With `metrics.exporterType: pull`, Prometheus-format metrics are exposed at the `/metrics` endpoint instead of OTLP push.

`headers` can also be supplied as a single environment variable holding a JSON object, instead of a nested YAML map — useful when the value (e.g. a bearer token) is injected at deploy time rather than checked into `config.yaml`:

```yaml
telemetry:
  trace:
    enabled: true
    http:
      url: ${OTEL_EXPORTER_OTLP_TRACES_ENDPOINT}
      headers: ${OTEL_EXPORTER_OTLP_HEADERS_JSON}
```

```sh
export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT='https://otlp.example.com/v1/traces'
export OTEL_EXPORTER_OTLP_HEADERS_JSON='{"Authorization":"Basic xxxxx"}'
```

```yaml
telemetry:
  serviceName: manifold
  trace:
    enabled: true
    grpc:
      addr: localhost:4317
      insecure: true
  metrics:
    enabled: true
    exporterType: push
    grpc:
      addr: localhost:4317
      insecure: true
  logs:
    enabled: true
    grpc:
      addr: localhost:4317
      insecure: true
```

## Metrics for autoscaling

On top of the Go runtime metrics and the `otelhttp` request metrics (`http_server_request_duration_seconds_*`), the gateway emits (names as seen on the Prometheus `/metrics` endpoint; OTLP uses the dotted names):

| Metric | Type | Description |
| ------ | ---- | ----------- |
| `http_server_active_requests` | UpDownCounter | In-flight HTTP requests (`http.server.active_requests`). Long-lived SSE / WebSocket connections are counted while open; `/healthz`, `/readyz` and `/metrics` are not |
| `manifold_tool_calls_total` | counter | `tools/call` requests, labelled `server`, `tool`, `status` (`ok` / `error`) |
| `manifold_tool_call_duration_seconds` | histogram | `tools/call` duration, same labels |
| `manifold_stdio_processes` | gauge | Running (or starting) stdio backend processes, labelled `server` |
| `manifold_stdio_process_starts_total` | counter | stdio backend process starts (launch and `initialize`), labelled `server` and `result` (`ok` / `error`) |
| `manifold_stdio_process_start_duration_seconds` | histogram | Time to launch and initialize a stdio backend process, labelled `server` and `result` |
| `manifold_stdio_process_stops_total` | counter | stdio backend processes stopped, labelled `server` and `reason` (`idle`: `idleTimeout` / `exited`: exited on its own / `shutdown`: the gateway stopped) |
| `manifold_stdio_forwards_total` | counter | Requests forwarded to the pod that runs the agent's stdio process, labelled `server` and `result` (`ok` / `error`) (see [Routing stdio agents to the owner pod](kubernetes.md#routing-stdio-agents-to-the-owner-pod)) |
| `manifold_stdio_process_rejections_total` | counter | Process starts refused by a process limit, labelled `server` and `limit` (`server`: `session.maxProcesses` / `gateway`: `gateway.stdio.maxProcesses`) |

The gateway is I/O-bound: most of its time is spent waiting on backends, so CPU and memory stay low while concurrency climbs, and CPU/memory-based HPA scaling lags behind real load. Scale on request rate or in-flight requests instead. For example, with [KEDA](https://keda.sh) and its Prometheus trigger:

```yaml
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: manifold
spec:
  scaleTargetRef:
    name: manifold
  minReplicaCount: 2
  maxReplicaCount: 20
  triggers:
    - type: prometheus
      metadata:
        serverAddress: http://prometheus.monitoring.svc:9090
        # average in-flight requests per pod
        query: sum(http_server_active_requests{job="manifold"})
        threshold: "50"
    - type: prometheus
      metadata:
        serverAddress: http://prometheus.monitoring.svc:9090
        # request rate across all pods
        query: sum(rate(http_server_request_duration_seconds_count{job="manifold"}[2m]))
        threshold: "100"
```

KEDA treats `threshold` as a per-replica target, so the desired replica count is the query value divided by it. Adjust the label selector (`job`) to your scrape config, and see [Running on Kubernetes / multiple replicas](kubernetes.md) for what multiple replicas require.

### Scaling on stdio processes

With stdio backends on `session.scope: agent` ([Per-agent sessions](mcp-backends.md#per-agent-sessions-session)), what limits a pod is the number of processes it can run at once rather than the request count. Set the target below `gateway.stdio.maxProcesses` (for example 80%) so that pods are added before they reach the limit.

```yaml
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: manifold
spec:
  scaleTargetRef:
    name: manifold
  minReplicaCount: 2
  maxReplicaCount: 20
  advanced:
    horizontalPodAutoscalerConfig:
      behavior:
        scaleDown:
          # a terminating pod loses its agents' state, so scale in slowly
          stabilizationWindowSeconds: 1800
          policies:
            - type: Pods
              value: 1
              periodSeconds: 600
  triggers:
    - type: prometheus
      metadata:
        serverAddress: http://prometheus.monitoring.svc:9090
        # stdio processes across all pods; target 80% of gateway.stdio.maxProcesses: 50 per pod
        query: sum(manifold_stdio_processes{job="manifold"})
        threshold: "40"
```

For an HPA through the [Prometheus Adapter](https://github.com/kubernetes-sigs/prometheus-adapter), expose `manifold_stdio_processes` summed per pod (`sum by (pod)`) and target its `AverageValue` as a `Pods` metric.

```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: manifold
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: manifold
  minReplicas: 2
  maxReplicas: 20
  metrics:
    - type: Pods
      pods:
        metric:
          name: manifold_stdio_processes
        target:
          type: AverageValue
          averageValue: "40"
  behavior:
    scaleDown:
      stabilizationWindowSeconds: 1800
```

Notes:

- Scaling out does not move existing agents' processes. A new pod starts processes for new agents whose first request lands on it.
- A rising `manifold_stdio_process_rejections_total` means scale-out is not keeping up: lower the target or raise `maxReplicaCount`. Example alert: `sum(rate(manifold_stdio_process_rejections_total[5m])) > 0`.
- Watch for processes that crash and for slow starts: `sum by (server) (rate(manifold_stdio_process_stops_total{reason="exited"}[5m])) > 0` (each crash loses an agent's state), and `histogram_quantile(0.95, sum by (le, server) (rate(manifold_stdio_process_start_duration_seconds_bucket[5m])))` (a first call waits for the start; a `npx` server that downloads its package on every start shows up here).
- With multiple replicas, set `gateway.stdio.advertiseURL` so each agent's requests reach its owner pod (see [Routing stdio agents to the owner pod](kubernetes.md#routing-stdio-agents-to-the-owner-pod)).
