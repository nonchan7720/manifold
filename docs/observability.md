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

## URLs recorded in traces and logs

HTTP spans carry the request URL as an attribute (`url.query` for requests the gateway receives, `url.full` for requests to backends and authorization servers). Before export, Manifold replaces the value of these query parameters with `REDACTED`, following the same rule as the access log:

`code`, `state`, `code_challenge`, `code_verifier`, `client_secret`, `client_assertion`, `access_token`, `refresh_token`, `id_token`, `id_token_hint`, `token`, `device_code`, `user_code`, `password`, `key`, names ending in `api_key` (`apikey`, `X-Api-Key`, and so on), `X-Amz-Signature`, `X-Amz-Credential`, `X-Amz-Security-Token`, `X-Goog-Signature`, `X-Goog-Credential`, `Signature`, `sig`

The URL's userinfo (`user:password@`) is replaced too, user name included. URLs inside error messages (the span status and exception events) follow the same rule. So do URLs in log messages and logged errors.

Some backends take an API key in the path, so for the URLs written in the configuration (`url`, `baseURL`, `spec`, `prompts.url`, and `tokenExchange.url` of `mcpServers`, `url` and `tokenExchange.url` of `agents`, `guardrail.url`, `authz.opaURL`, and `url` of `identities`), every path segment of five or more characters and every query parameter value are replaced as well: `https://host.example.com/s/<key>/mcp` becomes `https://host.example.com/s/REDACTED/mcp`. The same segments are also replaced in other URLs on the same host, such as the `/.well-known/...` URLs the gateway builds. The same applies when a configured URL is carried in the query or path of another URL (the OAuth `resource` parameter, for example), and when other parameters are added to a configured query. Anything that is not in the configured URL, such as an OpenAPI operation's path, is recorded as is, and so are the paths of the OAuth `authURL` and `tokenURL` and of `jwksURL`.

Download URLs of files saved to [`storage`](files.md#storing-binary-responses-storage) are recorded as `/media/download/REDACTED`, without the file ID, because anyone who knows the ID can download the file without authenticating. This covers `path` and `request-uri` in the access log, `url.path` on spans, and download URLs carried in the parameters of another URL. For the same reason, the ID is replaced with `REDACTED` in the S3 pre-signed URLs returned when `hostURL` is not set, in `url.full` and `resource-uri` on spans and in logs, when such a URL is passed as a tool argument, for example. A pre-signed URL is recognized by a query that starts with `X-Amz-`, so the ID remains if the query was removed or reordered. The ID is also removed from the error message when an S3 operation fails. The replacement applies to URLs on any host, so requests to a backend whose paths have the same form (`/media/download/...`) are covered too, as are other pre-signed URLs whose path ends in a UUID (with or without an extension) and whose query starts with `X-Amz-`. Once an ID is found in a URL, the same UUID is replaced anywhere else in the same string. An ID that comes without a URL, such as one passed as a file name, is not replaced.

Query parameters with any other name (the arguments of an OpenAPI tool, for example) are recorded as is. For an API that takes a credential in the query, use one of the names above, or send it in a header instead ([`authValue`](authentication.md#static-header-authvalue)).

## Metrics for autoscaling

On top of the Go runtime metrics and the `otelhttp` request metrics (`http_server_request_duration_seconds_*`), the gateway emits (names as seen on the Prometheus `/metrics` endpoint; OTLP uses the dotted names):

| Metric | Type | Description |
| ------ | ---- | ----------- |
| `http_server_active_requests` | UpDownCounter | In-flight HTTP requests (`http.server.active_requests`). Long-lived SSE / WebSocket connections are counted while open; `/healthz`, `/readyz` and `/metrics` are not |
| `manifold_tool_calls_total` | counter | `tools/call` requests, labelled `server`, `tool`, `status` (`ok` / `error`) |
| `manifold_tool_call_duration_seconds` | histogram | `tools/call` duration, same labels |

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
