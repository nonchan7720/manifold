# Upgrade notes

[← Documentation](../README.md#documentation) · [日本語](upgrading_ja.md)

What to check when upgrading across versions, newest first. Every section between your current version and the target applies: when upgrading from 1.24.x to the latest release, read all of them. Each section also says what to watch for during a rolling update (while old and new Pods run side by side) and before rolling back.

The full list of changes is in the [CHANGELOG](../CHANGELOG.md).

## Upgrading from 1.29.x or earlier

**`callTimeout` now applies to OpenAPI / Swagger servers.** In 1.29.x and earlier, the HTTP request that a `tools/call` sends to the upstream API was cut off after a fixed `10s`, and `callTimeout` was accepted but ignored there. It now uses `callTimeout`. The default when unset stays `10s`, so configs without `callTimeout` behave as before. Set `callTimeout` to let slow upstream APIs finish, or take it from an environment variable with `callTimeout: ${CRM_CALL_TIMEOUT:-10s}`. Fetching the spec (including `specRefresh`) has its own timeout and is not affected.

- If an OpenAPI server already has `callTimeout` set, that value now takes effect in place of `10s`. Check it before upgrading.
- **Rolling update and rollback**: older versions accept `callTimeout` on OpenAPI servers and ignore it, so no config change is needed. Pods on 1.29.x or earlier keep the `10s` limit, so during a rolling update the limit differs from pod to pod, and after a rollback it returns to `10s`.
- When you raise `callTimeout`, an Ingress or load balancer in front of the gateway with a shorter timeout cuts the call first, and graceful shutdown cuts calls still running after `shutdown.timeout` (default `30s`). Raise those too if you rely on long calls.

## Upgrading from 1.28.x or earlier

From 1.29.0 Manifold can serve Agent Skills with the MCP Skills extension (SEP-2640; see [Skills over MCP](openapi.md#skills-over-mcp-x-mcpskills)). A spec without `x-mcp.skills` behaves exactly as before.

- **`tools.file`**: the `skills` section is new, and `version` stays `1`. Older gateways ignore unknown keys when they read the file (they do not use strict decoding), so a file that has a `skills` section still starts on 1.28.x and earlier and serves its tools; it just does not serve the skills. Rolling updates and rollbacks therefore need no special order. If you add `x-mcp.skills` to a spec that already has a `tools.file`, regenerate the file (`manifold openapi generate`) before deploying 1.29.0. With `tools.file` the gateway never reads the live spec, so it cannot notice a skill that was added only there; it keeps serving what the file has (no skills). A forgotten regeneration is caught by `manifold openapi generate --check` in CI. The startup check (`generated skills are stale`) compares the file with itself and with the current config: it fails when the `x-mcp.skills` declarations in the spec embedded in the file do not match the file's `skills` section, or when the rendered files no longer match the recorded digests (for example after `tools.overrides`, `tools.include` or `tools.exclude` changed, or the file was edited by hand).
- **After changing tool names**: with skills, `tools.overrides`, `tools.include` and `tools.exclude` also change the rendered `SKILL.md`, so regenerate `tools.file` after editing them (as already required for `tools.exclude`).
- **MCP backends**: the gateway now always declares the `io.modelcontextprotocol/skills` extension for an MCP backend server and answers `skills/list` (an empty list when the upstream has no skills) and `skills/get`. A `skill://` resource of the upstream, which used to be forwarded as-is, is now exposed under `skill://<server name>/...`. A client that read an upstream skill through the gateway by its original URI has to use the new one.

1.29.0 adds `redis.tls_ca_file`, `tls_cert_file`, `tls_key_file` and `tls_server_name`. Existing configs need no change. 1.28.x and earlier ignore these fields and verify the server certificate against the system trust store, so with a private CA an older pod fails to connect at startup. It does not fall back to an unverified connection.

- **During a rolling update**, add the `tls_*` fields only after every pod runs 1.29.0 or later.
- **Rolling back** to 1.28.x or earlier: older versions have none of the `tls_*` fields. They verify the server certificate against the system trust store and against the host they connect to, and they present no client certificate. While still on 1.29.0, make the config work under those rules, in this order.
  1. If Redis needs your private CA or a client certificate, first move Redis to a certificate the system trust store accepts and stop requiring client certificates. Removing `tls_*` without this breaks the connection on 1.29.0 as well. If you cannot, rolling back means downtime.
  2. If you set `tls_server_name` because a host is not on the certificate, make the certificate cover every host the client connects to: the hosts in `addrs` or `url`, the node addresses the cluster advertises (`cluster_mode`), and the master address Sentinel reports (`master_name`). Change those hosts or reissue the certificate. An IP address needs an IP SAN.
  3. Then remove the `tls_*` fields. TLS stays on, because the `tls_*` fields already require `tls: true` or a `rediss://` URL.

  Until step 3, 1.29.0 still verifies with `tls_ca_file` and `tls_server_name`, so each change in steps 1 and 2 must also pass those checks. Before switching the Redis certificate, list both the current and the new CA in `tls_ca_file` and restart, because `tls_ca_file` replaces the system trust store. A reissued certificate must also keep the name in the current `tls_server_name`.

  A plain `url` connection (without `cluster_mode` or `master_name`) to `rediss://...?skip_verify=true` skips certificate verification on every version, so the trust-store and host-name checks above do not apply to it. `cluster_mode` and `master_name` do not read `url`, so `skip_verify` has no effect there. When rolling back to 1.28.0 or earlier, also see [Upgrading from 1.28.0 or earlier](#upgrading-from-1280-or-earlier) for `url` with `tls: true`.

**`callTimeout` now applies to `transport: reverse`.** In 1.28.x and earlier, a `tools/call` forwarded to the tab waited until the caller gave up, although the docs said `callTimeout` applies. It now ends after `callTimeout` (default `60s`, also when unset) with a tool error saying the tab did not respond. The `tools/list` sent when a tab connects has the same limit: if the tab does not answer in time, that connection fails, as with any other `tools/list` error. If a tool on the tab can take longer than 60 seconds, set `callTimeout` on that server before upgrading. Older versions accept `callTimeout` on reverse servers and ignore it, so rolling updates and rollbacks need no config change.

**On an OpenAPI / Swagger server, an `Authorization` header under `headers` no longer reaches the backend.** In 1.28.x and earlier, when one was set, whether the backend received it or the caller's token could differ from one request to the next. The caller's token now always takes its place, as on the other kinds of backend (see [What the backend receives](authentication.md#what-the-backend-receives)). If the backend needs a fixed credential, set [`authValue`](authentication.md#static-header-authvalue) instead before upgrading; it takes precedence on every version. Until every pod runs the new version, and after a rollback, pods on 1.28.x or earlier keep sending either value.

## Upgrading from 1.28.0 or earlier

From 1.28.1 the Redis client is go-redis v9.24, and `redis.url` is handled more strictly. No config change is needed for a URL that works today.

- **`tls: true` now applies to `url`.** 1.28.0 and earlier ignored `tls` when `url` was set, so `url: redis://...` with `tls: true` connected in plain text. It now connects over TLS. If such a config points at a Redis without TLS, remove `tls: true`.
- **A `url` that cannot be parsed fails at startup with `invalid redis url: ...`** instead of a panic. go-redis v9.24 also rejects values that never worked, such as a negative database number or a negative `pool_size`, `read_buffer_size` or `write_buffer_size`. The error does not include the URL, so the password does not appear in logs.

Rolling back to 1.28.0 or earlier needs no change, except for `url: redis://...` with `tls: true`: 1.28.0 and earlier ignore `tls` there and connect in plain text (or fail to connect when Redis requires TLS). Before rolling back, change such a URL to `rediss://...`, which enables TLS on every version. Stored data is unchanged.

## Upgrading from 1.26.x or earlier

From 1.27.0 the guardrail's `post_call` also checks the text of embedded resources (`resource`) in a result. 1.26.x and earlier checked only `text` content and `structuredContent`, and let embedded resources through unchecked. No config change is needed, but where `post_call` is enabled:

- For tools that return embedded resource text, more `texts` are sent to the guardrail. A result that used to pass may now be rewritten or `BLOCKED`.
- `additional_provider_specific_params` gains `method` (`tools/call`). The existing `server`, `service` and `tool` are unchanged.

Checking `resources/read` (`resource_read` in `mode`) and checking files (`files.enabled`) are on only when configured, and 1.26.x and earlier know neither setting. A config with `resource_read` in `mode` fails validation at startup on an older version, so during a rolling update add it only after every pod runs 1.27.0 or later, and remove it before rolling back. `files` is ignored by older versions.

## Upgrading from 1.25.x or earlier

From 1.26.0, `manifold openapi generate` also writes the generated tools file for a server whose `spec` is Swagger 2.x (`format: swagger2`); 1.25.x and earlier skipped such servers. Existing `format: openapi3` files are unchanged and need no regeneration. `openapi tools`, `openapi generate --check` and `openapi diff` no longer skip Swagger 2.x servers either.

Older gateways cannot read a `format: swagger2` file: they fail at startup with `generated tools file: unsupported format "swagger2"`.

- **During a rolling update**, add `tools.file` to a Swagger 2.x server only after every pod runs 1.26.0 or later. An older pod that receives that config fails to start.
- **Rolling back** to 1.25.x or earlier: first remove `tools.file` from the Swagger 2.x servers. They then go back to reading `spec` at startup, which is how 1.25.x serves them.

1.26.0 also brings tools built from a Swagger 2.x spec in line with OpenAPI 3.x. No config change is needed, but the input schema and some behavior of Swagger 2.x tools change.

- **Names containing `[` or `]`**: parameter names and request body property names are exposed converted, e.g. `ids[]` → `ids_` (see [Parameter names and request bodies](openapi.md#parameter-names-and-request-bodies)). They used to be exposed as-is, which made clients that validate property names fail to list the tools at all. A client that called such a tool with the original names must now use the new ones. Keys inside a JSON body are still sent upstream unchanged when passed under their original name.
- **Input schema**: `in: body` properties and `in: formData` parameters are now expanded with nested objects, array `items`, `enum` and `required`. Previously only the type and description were emitted.
- **`in: formData` arrays** are sent according to `collectionFormat`. Previously the Go representation (`[a b]`) was sent as a single value.
- **Binary responses**: an operation whose 2xx response schema is `type: file` (or `format: binary`) is marked `binaryResponse: true` and handled as binary, as in OpenAPI 3.x.
- **Request bodies on GET / DELETE** are sent when the spec defines one and a value is passed. Previously the value was dropped on GET / DELETE (this changes for OpenAPI 3.x as well).
- **Responses with status 400 or above**: when the upstream API returns 400 or above, the response body (or the HTTP status text when it is empty) and its `Content-Type` are returned as the tool result as-is. Previously Swagger 2.x tools alone returned it as a tool error (`isError: true`). A client that relied on `isError` to detect failures must inspect the result content instead.

## Upgrading from 1.24.x or earlier

From 1.25.0 the gateway stores the OAuth `state`, the authorization codes it issues and upstream refresh sessions under SHA-256 keys instead of keys that contain those values, so they no longer appear in store keys, Redis commands or traces. 1.25.0 still reads entries written by older versions, so existing logins and refresh tokens keep working after the upgrade. The other direction does not work, which matters while old and new pods run side by side:

- **During a rolling update**, a login, code exchange or token refresh that a 1.25.0 pod stored and an older pod then handles fails (`invalid or expired session`, `invalid or expired code`, `invalid_grant`). The stored entry is not deleted, so a retry that reaches a new pod succeeds; whether the user has to log in again depends on the client. Keep the rollout short, or use `strategy: Recreate` (with a short outage) if mixed versions are not acceptable.
- **Rolling back** to 1.24.x after 1.25.0 has served traffic: refresh sessions issued or rotated by 1.25.0 cannot be read by the older version, so those clients have to log in again.
