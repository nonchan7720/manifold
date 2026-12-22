# HTTP endpoints

[← Documentation](../README.md#documentation) · [日本語](http-endpoints_ja.md)

The HTTP endpoints exposed by Manifold.

## MCP

| Method | Path                 | Description                                      |
| ------ | -------------------- | ------------------------------------------------ |
| `POST` | `/mcp/{server_name}` | MCP requests (Streamable HTTP). `{server_name}` is an `mcpServers` or `agents` entry |
| `GET`  | `/mcp/list`          | List registered servers (names, descriptions and services). Add `?tools=true` for the tool catalog (see [Tool catalog for policy authoring](authorization.md#tool-catalog-for-policy-authoring)); servers that need the caller's own token are returned as `authRequired: true` (with `error` and `errorDetails`) without being queried. Add `&server=<name>` to return only that server's entry; with `tools=true`, the caller's `Authorization: Bearer` is then used for that server's catalog request only, and how it reaches the upstream follows the server's authentication method (forwarded for `forwardCallerToken` / `oauth2`, the exchange source for `tokenExchange`, not sent otherwise). Without `tools=true`, nothing is verified and only the name, description and service are returned (`404` for an unknown name, `401` when `tools=true` and the server has `auth.jwt` and the token is missing or invalid) |

## OAuth 2.1

| Method | Path                                                        | Description                            |
| ------ | ----------------------------------------------------------- | -------------------------------------- |
| `GET`  | `/.well-known/oauth-authorization-server/mcp/{server_name}` | Authorization Server metadata          |
| `GET`  | `/.well-known/oauth-protected-resource/mcp/{server_name}`   | Protected Resource metadata            |
| `GET`  | `/{server_name}/auth/login`                                 | Redirect to the login page             |
| `GET`  | `/{server_name}/auth/callback`                              | OAuth callback                         |
| `POST` | `/{server_name}/auth/token`                                 | Token issuance                         |
| `POST` | `/{server_name}/auth/clients`                               | Dynamic client registration (RFC 7591) |
| `GET`  | `/authorize`, `/callback`                                   | Aliases without a server name          |
| `POST` | `/token`, `/register`                                       | Aliases without a server name          |

## Other

| Method | Path                   | Description                                                           |
| ------ | ---------------------- | --------------------------------------------------------------------- |
| `GET`  | `/media/download/{id}` | Download stored content (only when `storage.type: s3`) |
| `GET`  | `/healthz`             | Liveness probe. Always `200` |
| `GET`  | `/readyz`              | Readiness probe. `200`, or `503` once graceful shutdown has started |
| `GET`  | `/metrics`             | Prometheus metrics (only when `telemetry.metrics.exporterType: pull`) |
