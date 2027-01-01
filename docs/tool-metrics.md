# Tool-call metrics (`toolMetrics`)

[← Documentation](../README.md#documentation) · [日本語](tool-metrics_ja.md)

Sends one event per `tools/call` (call count, status, error message, latency) to a queue service asynchronously. Events are buffered in memory and published in batches by a background worker. Disabled by default. Unlike [`audit`](audit-log.md), which writes JSON lines to stdout or a file, this delivers the events to a queue for another service to consume.

```yaml
toolMetrics:
  enabled: true
  type: sqs
  sqs:
    queueURL: https://sqs.ap-northeast-1.amazonaws.com/123456789012/manifold-tool-metrics
```

```yaml
toolMetrics:
  enabled: true
  type: redis
  redis:
    stream: manifold:tool-metrics
    maxLen: 100000
    client:                       # omit to use the top-level `redis`
      url: redis://redis:6379/0
```

Manifold does not drop events on its own while it is running or shutting down normally:

- A failed batch is retried with exponential backoff (0.5s doubling up to 30s) until it succeeds. Retries can deliver an event the queue already accepted (when the response was lost), so delivery to the queue is at-least-once; consumers should dedupe by the event `messageId` (a UUID v7 issued once per event and kept across retries).
- While the queue is slow or down and the buffer (`bufferSize`) is full, tool calls wait until there is room. If the caller's request ends while it waits (e.g. the client disconnects), the event is written to the error log instead.
- On shutdown, Manifold waits up to `shutdownTimeout` for the remaining events to be delivered. Any event still undelivered after that is written in full to the error log (`tool metrics: event could not be delivered to the queue`).

Undelivered events live only in memory. If the process ends abnormally (SIGKILL, including a `terminationGracePeriodSeconds` that is too short, an OOM kill, or a crash), they are lost without reaching the queue or the log. Do not treat these events as a guaranteed audit trail; use [`audit`](audit-log.md) for that.

| Field                  | Type     | Description                                                                                                       |
| ---------------------- | -------- | ----------------------------------------------------------------------------------------------------------------- |
| `enabled`              | bool     | Enable tool metrics (default: `false`)                                                                            |
| `type`                 | string   | Queue service: `sqs` (Amazon SQS) or `redis` (Redis Streams)                                                      |
| `bufferSize`           | int      | In-memory buffer length; tool calls wait while it is full (default: `1024`)                                        |
| `batchSize`            | int      | Max events per publish (default: `10`; SQS is split into chunks of 10 regardless)                                  |
| `flushInterval`        | duration | Publish buffered events at least this often (default: `1s`)                                                       |
| `publishTimeout`       | duration | Timeout of one publish (default: `5s`)                                                                            |
| `shutdownTimeout`      | duration | How long shutdown waits for undelivered events (default: `10s`); the rest is written to the error log            |
| `sqs.queueURL`         | string   | SQS queue URL (required for `type: sqs`). Credentials and region follow the AWS SDK default chain, like `storage.s3` |
| `sqs.messageGroupID`   | string   | Set for a FIFO queue; the event `messageId` is used as the `MessageDeduplicationId`                                |
| `redis.stream`         | string   | Stream key, used as-is: the top-level `redis.key_prefix` is not applied (default: `manifold:tool-metrics`)        |
| `redis.maxLen`         | int      | When positive, trims the stream to approximately this length (`XADD MAXLEN ~`)                                     |
| `redis.client`         | object   | Connection, same fields as [`redis`](configuration.md#redis). Defaults to the top-level `redis`                                   |

Events are recorded outside authz (and the guardrail), so calls denied by policy are recorded too.

## Message schema

The message schema is managed as Protocol Buffers in [`proto/manifold/toolmetrics/v1/tool_metrics.proto`](../proto/manifold/toolmetrics/v1/tool_metrics.proto) (`manifold.toolmetrics.v1.ToolCallEvent`). Each SQS message body / the `event` field of each stream entry is its [canonical Protocol Buffers JSON](https://protobuf.dev/programming-guides/json/). Consumers generate code for their language from the `.proto` (e.g. `buf generate`) and parse the body with the generated JSON parser.

```json
{
  "messageId": "0199a1b2-3c4d-7e5f-8a9b-0c1d2e3f4a5b",
  "timestamp": "2026-10-01T02:11:25.123Z",
  "server": "billing-svc",
  "service": "billing",
  "tool": "create_invoice",
  "user": "user-042",
  "status": "TOOL_CALL_STATUS_ERROR",
  "duration": "0.012s",
  "errorCode": -32603,
  "errorMessage": "tool not allowed by policy",
  "traceId": "0af7651916cd43dd8448eb211c80319c"
}
```

- `status`: `TOOL_CALL_STATUS_SUCCESS`, `TOOL_CALL_STATUS_TOOL_ERROR` (the tool returned `isError: true`; `errorMessage` is its text content), or `TOOL_CALL_STATUS_ERROR` (a JSON-RPC error; `errorCode` / `errorMessage` are its code and message)
- `messageId`: a UUID v7 issued once per event; retries resend the same value. It starts with the creation time in milliseconds, so it sorts in creation order and works as-is as the index for duplicate detection
- `user`: the value of the `authz.headers.userID` header (default `x-user-id`), when present
- `errorMessage`, `server`, `service`, `tool` and `user` are truncated to 1024 bytes each, so every event fits the queue's message size limit (a client can send a tool name or header of any length)
- Invalid UTF-8 in `tool`, `user` and `errorMessage` (a header or an upstream error may carry arbitrary bytes) is replaced with U+FFFD, since a proto3 string must be valid UTF-8
- Fields holding a zero value (empty string, 0) are omitted, per proto3 JSON

On SQS, U+FFFE and U+FFFF (which SQS does not accept in a message body) are written as the JSON escapes `\ufffe` / `\uffff`; the decoded value is unchanged. Batches are split at 10 entries or 256KiB in total, whichever comes first. A single message is at most 32KiB, so set the queue's `MaximumMessageSize` to 32KiB or more (the default is fine); a smaller limit rejects such messages, and since rejected batches are retried, delivery stops.

The schema name and format of the body are also attached to each message:

| Destination | Schema name (`manifold.toolmetrics.v1.ToolCallEvent`) | Format (`application/json`) | Message ID (the body's `messageId`) |
| ----------- | ----------------------------------------------------- | --------------------------- | ----------------------------------- |
| SQS         | message attribute `schema`                            | message attribute `contentType` | message attribute `messageId`   |
| Redis       | entry field `schema`                                  | entry field `contentType`   | entry field `messageId`             |

When changing the schema, never renumber or reuse a field number (mark removed fields `reserved`); add incompatible changes as a `v2` package. CI runs `buf lint`, checks that the generated code (`pkg/proto`) is up to date, and checks for breaking changes with `buf breaking`. Regenerate the code with `make proto`.

## Handling duplicate deliveries

A consumer may receive the same event more than once:

- Resent by Manifold: a retried publish delivers the same event as a new message (the SQS `MessageId` or Redis entry ID differs)
- Redelivered by the queue: when a consumer dies mid-processing, the same message is delivered again (SQS visibility timeout expiry, Redis Streams pending entries reclaimed with `XCLAIM` / `XAUTOCLAIM`)

`messageId` is the same in both cases. Record the processed `messageId` values and skip any message whose `messageId` is already recorded. Keep two things in mind:

- Record the `messageId` in the same transaction that commits the result of processing (e.g. insert into a table with a unique constraint on `messageId` together with the result), or make the processing itself idempotent (e.g. an upsert keyed by `messageId`). If you record the ID first (e.g. Redis `SET NX`) and the consumer dies before processing, the redelivered message is skipped and the event is lost.
- Retries have no time limit, so a duplicate can arrive long after the first delivery. If the record expires (e.g. a TTL), a duplicate arriving after that is processed again. Keep the records at least as long as an outage of the queue may last, or accept occasional reprocessing.

## Shutdown grace period on Kubernetes

On SIGTERM, Manifold shuts down in this order:

1. Drain delay: `/readyz` turns `503` and the gateway keeps serving for `gateway.shutdown.drainDelay` (default `5s`; `-1s` with a `preStop` sleep hook, see [Running on Kubernetes](kubernetes.md))
2. Graceful shutdown of the HTTP server (waits up to `gateway.shutdown.timeout`, default `30s`, for in-flight requests)
3. Writing of device events to the audit log (with [`provider: device`](device-tools.md#events) and `audit`; up to 6 seconds if the output is stalled)
4. Delivery of undelivered tool metrics (up to `toolMetrics.shutdownTimeout`, default `10s`)

If `terminationGracePeriodSeconds` is shorter than the sum (plus any `preStop` sleep), the pod is SIGKILLed mid-delivery and the in-memory events are lost without even being logged. With the defaults the sum is 5 + 30 + 10 = 45s (51s when device events are written to the audit log), so set `terminationGracePeriodSeconds` to about 60. The Kubernetes default of 30s is not enough.

```yaml
spec:
  terminationGracePeriodSeconds: 60
```
