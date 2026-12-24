# Authentication

[← Documentation](../README.md#documentation) · [日本語](authentication_ja.md)

Authentication in Manifold has two sides, and they are configured independently.

| Side | Default | Settings |
| ---- | ------- | -------- |
| MCP client → Manifold | Manifold only checks that a request to `/mcp/<name>` carries a Bearer token (a request without one gets `401`); the value is not verified. `transport: reverse` servers skip this check and identify the caller by pairing or by their `identity` profile instead: with static pairing no token is needed, while an `identity` profile requires the credential it reads (a Bearer JWT for `source: jwt`) and answers `401` without it (see the [design document](design/webmcp-reverse-gateway.md)) | [`auth.jwt`](#verifying-client-jwts-at-the-gateway-authjwt) to verify the token at the gateway. The built-in OAuth 2.1 server issues tokens to downstream clients (see [Downstream client registration](oauth-clients.md)) |
| Manifold → backend | Depends on the kind of backend: see [What the backend receives](#what-the-backend-receives) | One of [`authValue`](#static-header-authvalue), [`oauth2`](#oauth-20-oauth2), [`tokenExchange`](#api-key-token-exchange-tokenexchange), [`googleServiceAccount`](#google-service-account-googleserviceaccount) |

To decide which tools an authenticated caller may use, see [Tool authorization](authorization.md).

## What the backend receives

With none of the [backend authentication](#backend-authentication) settings:

| Backend | `Authorization` header sent to it |
| ------- | --------------------------------- |
| OpenAPI / Swagger | The caller's token, as `Authorization: Bearer` |
| MCP `http` | The caller's token, but only once Manifold has discovered that the backend advertises OAuth 2.1 (see below), or always when [`forwardCallerToken`](#forwarding-the-callers-token-forwardcallertoken) is set. Otherwise none |
| A2A agent | None |
| MCP `stdio` | None (there is no HTTP request) |

Discovery does not run on `tools/list` or `tools/call`. It runs when a client logs in through the gateway (`/{server_name}/auth/login`), and the gateway process that handled the login keeps the result in memory. Until then, and again after that process restarts, a Bearer token sent to `/mcp/<name>` is not forwarded to the backend.

With `forwardCallerToken: true`, the caller's token is sent to an MCP `http` backend on every request, with no discovery. This is for a backend that uses plain Bearer authentication and does not advertise OAuth.

With `oauth2` set, the caller's token is also sent to an MCP `http` backend (the configured endpoints are used and nothing is auto-discovered) and to a top-level `agents` entry (on `message/send` only, not when fetching the Agent Card).

A header written under `headers` is a configured value, not the caller's token, and it has the lowest precedence: whenever the forwarding described above, or a backend authentication setting, puts its own `Authorization` header on the request, the backend does not receive the one from `headers`. An `Authorization` header written under `headers` therefore reaches the backend as is only where nothing else sets one:

- an MCP `http` backend without OAuth (neither discovered nor configured with `oauth2`, and without `forwardCallerToken`); with `forwardCallerToken` it also reaches the backend when the caller's token is empty. An `http` backend with `Authorization` under `headers` is never auto-discovered for OAuth 2.1 (the same as `authValue`), unless the value carries no credentials (empty, or just `Bearer` because an environment variable is unset): once discovered, the caller's token would replace that `Authorization`. The discovery probe is sent with `headers`, so a backend that a header such as `X-Api-Key` already authenticates is not detected as requiring OAuth either
- an A2A agent without `oauth2`
- the Agent Card fetch of any A2A agent, unless `authValue` sets `Authorization`: only `authValue` and `headers` apply to that request, so an agent with `oauth2` receives the `headers` value when its card is fetched and the caller's token on `message/send`

On an OpenAPI / Swagger backend it never does: the caller's token replaces it, and so does a backend authentication setting that sets `Authorization`. To send a fixed credential, use [`authValue`](#static-header-authvalue).

## Backend authentication

`authValue`, `oauth2`, `tokenExchange`, `googleServiceAccount`, and `forwardCallerToken` are mutually exclusive: set at most one per server.

| Setting | Use it when |
| ------- | ----------- |
| `authValue` | Every caller shares one fixed credential, such as an API key |
| `oauth2` | Each user logs in to the upstream OAuth 2.0 authorization server |
| `tokenExchange` | The client sends an API key that has to be exchanged for an OAuth token |
| `googleServiceAccount` | The backend is a Google API called with a service account (or Application Default Credentials) |
| `forwardCallerToken` | An MCP `http` backend uses plain Bearer authentication, does not advertise OAuth, and should receive the caller's own token |

Whichever you set, credentials are sent only to the configured backend host (and port): `baseURL` for OpenAPI / Swagger, `url` for the MCP `http` transport, `prompts.url`, the host an A2A agent's Agent Card is fetched from (`url`), and the endpoint the Agent Card declares for `message/send`. When the backend redirects to another host, `Authorization`, the `authValue` header, and the `headers` headers are removed from that request. When the configured URL is `https`, they are not sent over plain `http` to the same host either. Where an A2A agent's `message/send` goes is decided by its Agent Card, so configure only agents whose card host you trust.

### Static header (`authValue`)

Adds a fixed header to every request to the backend.

```yaml
mcpServers:
  my-api:
    description: API authenticated with a static token
    spec: https://example.com/api/openapi.json
    authValue:
      header: Authorization
      prefix: Bearer
      value: ${MY_API_TOKEN}
```

| Field | Type | Description |
| ----- | ---- | ----------- |
| `header` | string | Name of the header to set |
| `prefix` | string | Optional. When set, the header value is `<prefix> <value>` |
| `value` | string | The header value |

### OAuth 2.0 (`oauth2`)

Users log in to the upstream OAuth 2.0 authorization server, and Manifold calls the backend with the token it obtains. Toward the MCP client, Manifold itself acts as an OAuth 2.1 authorization server (see [Downstream client registration](oauth-clients.md)). Configure `redis` or `sqlite` to keep the tokens across restarts.

```yaml
gateway:
  port: 9999
  encryptKey: ${ENCRYPT_KEY}

mcpServers:
  my-api:
    description: OAuth-protected API
    spec: https://example.com/api/openapi.json
    baseURL: https://example.com
    oauth2:
      clientID: YOUR_CLIENT_ID
      clientSecret: YOUR_CLIENT_SECRET
      authURL: https://example.com/oauth/authorize
      tokenURL: https://example.com/oauth/token
      scopes:
        - read
        - write

redis:
  addrs:
    - "${REDIS_ADDRS:-localhost:6379}"
  db: ${REDIS_DB:-0}
```

| Field           | Type              | Description                                                                                     |
| --------------- | ----------------- | ----------------------------------------------------------------------------------------------- |
| `clientID`      | string            | Client ID of the shared upstream client (**required** whenever the effective `unknownClient` is `default`, see below) |
| `clientSecret`  | string            | Client secret of the shared upstream client (same requirement as `clientID`, except that it may be omitted when `clientID` is a CIMD URL) |
| `authURL`       | string            | Authorization endpoint (**required**; absolute URL)                                             |
| `tokenURL`      | string            | Token endpoint (**required**; absolute URL)                                                     |
| `scopes`        | []string          | Scopes to request                                                                               |
| `clients`       | []object          | Maps a downstream `client_id` to the upstream client used for it (see [Downstream client registration](oauth-clients.md)) |
| `unknownClient` | string            | How to treat a downstream client absent from `clients`: `reject` or `default`                   |
| `authParams`    | map[string]string | Extra query parameters added to the upstream authorization request                              |

Each `clients` entry takes `downstreamClientID`, `clientID` and `clientSecret`. `downstreamClientID` is compared against the downstream `client_id` exactly, with no normalization, and must not be repeated. `authParams` may not set the parameters Manifold builds itself (`client_id`, `redirect_uri`, `response_type`, `scope`, `state`, `code_challenge`, `code_challenge_method`).

When `unknownClient` is omitted it is `reject` if `clients` is non-empty and `default` if `clients` is empty, so a configuration without `clients` keeps behaving as before. The shared `clientID` / `clientSecret` are required exactly when the effective value is `default` — including when you write `unknownClient: default` explicitly while mapping every client in `clients`. A missing shared client in that case fails at startup. The one exception is `clientSecret` when `clientID` is a CIMD client ID: an `https` URL that has a host and a path other than `/`, and no userinfo, fragment, or `.` / `..` path segment (`https://example.com/` does not qualify). Such a client is public, so only `clientID` is required.

| `unknownClient` | `clients` | Shared `clientID` / `clientSecret` |
| --------------- | --------- | ---------------------------------- |
| `default` (explicit) | any       | required                      |
| `reject` (explicit)  | any       | not required                  |
| omitted         | non-empty | not required (effective `reject`)  |
| omitted         | empty     | required (effective `default`)     |

`clients` can also be supplied whole as a JSON array through a single environment variable, and `authParams` as a JSON object:

```yaml
mcpServers:
  my-api:
    oauth2:
      clients: ${UPSTREAM_CLIENTS_JSON}
```

> **Note**
> Parameter names in `authParams` written in the configuration file are lower-cased by the config loader, so use lower-case names (which is what OAuth 2.0 and OpenID Connect define). To keep a name's casing exactly, supply the whole map as JSON through an environment variable.

### API key token exchange (`tokenExchange`)

Exchanges the API key received from the client for an OAuth token at the specified token exchange endpoint, and uses it for backend requests. Exchange results are cached, and rate limits (429) are respected.

| Field | Type   | Description                                                |
| ----- | ------ | ---------------------------------------------------------- |
| `url` | string | Absolute URL of the token exchange endpoint (**required**) |

### Forwarding the caller's token (`forwardCallerToken`)

Sends the `Authorization: Bearer` token of the caller of `/mcp/<name>` to the backend as is. For an MCP `http` backend only (`stdio`, `reverse` and OpenAPI servers are rejected at load; an OpenAPI backend already receives the caller's token). The default is `false`, so existing servers are unchanged.

```yaml
mcpServers:
  internal-tools:
    transport: http
    url: https://tools.example.com/mcp
    forwardCallerToken: true
```

- The token is sent only to the host (and port) of `url`. A redirect to another host does not receive it, and any `Authorization` is removed from that request.
- When `url` is `https`, the token is never sent over plain `http`, even to the same host and port (for example, after a redirect from `https` to `http`); `Authorization` is removed from that request as well. Only when `url` itself is `http://` is the token sent in cleartext, so use `http://` only on a trusted network.
- `GET /mcp/list?tools=true` does not query this server (it reports `authRequired: true`, with `error` and `errorDetails` explaining why), because the caller's token is for this server only and cannot be sent to other backends. Get its tools with `GET /mcp/list?tools=true&server=<name>` and `Authorization: Bearer <this server's token>`: the token is used for this server only (verified first when `auth.jwt` is set), or with `tools/list` on `/mcp/<name>`.
- Unlike `oauth2`, an empty token does not produce a `401` from the gateway: the request goes out without `Authorization` (or with the one from `headers`) and the backend decides.
- It cannot be combined with `authValue`, `oauth2`, `tokenExchange`, or `googleServiceAccount`. Because the caller brings its own token, upstream OAuth auto-discovery is not run for the server.
- Manifold does not act as an authorization server for this server. `/.well-known/oauth-protected-resource/mcp/<name>` omits `authorization_servers` (or lists the `issuer` of `auth.jwt` when it is set), and `/.well-known/oauth-authorization-server/mcp/<name>` and the `/<name>/auth/login`, `/<name>/auth/token`, `/<name>/auth/clients` and `/<name>/auth/callback` endpoints return `404`. Clients must obtain the token from the backend's own authorization server.
- If you switch an existing OAuth server to `forwardCallerToken` under the same name, logins started before the switch cannot complete, and authorization codes and refresh tokens issued before it are rejected at `/token` with `invalid_grant` (`400`); `/callback` is rejected as well, without any exchange with the upstream. Revoke the old grants on the upstream side yourself if you need to.
- The `resource_metadata` URL in the `401` `WWW-Authenticate` challenge is per server (`/.well-known/oauth-protected-resource/mcp/<name>`) for requests to `/mcp/<name>`.
- At startup, a warning is logged when `url` is a non-loopback `http://` URL, because the caller's token is sent in cleartext. Startup is not blocked.

### Google service account (`googleServiceAccount`)

Authenticates backend requests with a Google access token: either from a service account key (the gateway signs a JWT with the key and exchanges it at the key's `token_uri`) or, when no key is configured, from Application Default Credentials (ADC). The token is cached until it expires and sent as `Authorization: Bearer <token>`. The caller's own token is not forwarded. Available for OpenAPI mode and the `http` transport (not `stdio`, `reverse` or A2A agents). It is the first of the cloud-provider options; others would be added as sibling keys.

```yaml
mcpServers:
  ga4:
    description: Google Analytics Data API
    spec: ./specs/analyticsdata-v1beta.openapi.yaml   # an OpenAPI 3 / Swagger 2 document (see below)
    baseURL: https://analyticsdata.googleapis.com
    googleServiceAccount:
      credentialsJSON: ${GA4_SERVICE_ACCOUNT_JSON}   # or credentialsFile: /path/to/key.json
      scopes:
        - https://www.googleapis.com/auth/analytics.readonly
```

`spec` must be an OpenAPI 3 or Swagger 2 document. Google APIs publish [Google API Discovery](https://developers.google.com/discovery) documents (such as `analyticsdata/v1beta/analyticsdata-api.json` or `https://<service>.googleapis.com/$discovery/rest`) instead. Those are a different format, and pointing `spec` at one starts the server with no tools, so convert it to OpenAPI first or write a spec covering the operations you need.

| Field             | Type     | Description                                                                 |
| ----------------- | -------- | --------------------------------------------------------------------------- |
| `credentialsJSON` | string   | The service account key (JSON) itself, e.g. from an environment variable. Mutually exclusive with `credentialsFile`; if neither is set, ADC is used |
| `credentialsFile` | string   | Path to the service account key (JSON file)                                 |
| `scopes`          | []string | OAuth 2.0 scopes to request (**required**)                                  |

An explicit key is parsed when the configuration is loaded, so a malformed key or an unreadable `credentialsFile` fails startup instead of the first request.

**Application Default Credentials (recommended on GKE / GCE / Cloud Run).** Leave out both `credentialsJSON` and `credentialsFile` and only set `scopes`; the gateway resolves credentials the way Google client libraries do: `GOOGLE_APPLICATION_CREDENTIALS` (a service account key or a workload identity federation config file), gcloud user credentials, then the GCE/GKE metadata server (including GKE Workload Identity). Prefer this over long-lived keys wherever the runtime can provide an identity: there is no key to store or rotate.

```yaml
mcpServers:
  ga4:
    baseURL: https://analyticsdata.googleapis.com
    spec: ./specs/analyticsdata-v1beta.openapi.yaml
    googleServiceAccount:
      scopes:
        - https://www.googleapis.com/auth/analytics.readonly   # credentials come from ADC / Workload Identity
```

ADC is resolved lazily on the first request, not at configuration load (no metadata-server or network access at startup), so missing credentials show up as request errors.

The token is only sent to the configured backend host (`baseURL`, or `url` for the `http` transport; `prompts.url` is also allowed) and only over `https` (plain `http` is accepted for loopback addresses only; configuration with a non-loopback `http://` URL is rejected). A request to any other host, such as a redirect target, is forwarded without an `Authorization` header.

## Fixing the external URL (`gateway.publicURL`)

Manifold builds its own external URL for the OAuth callback URI (`<base>/<name>/auth/callback`), the authorization server metadata (`issuer` and endpoints), the protected resource metadata, and the `resource_metadata` of a `401`. Without `gateway.publicURL`, it takes that URL from the request's `Host` and `X-Forwarded-Proto` headers. The first login that completes OAuth 2.1 auto-discovery registers its callback URI with the upstream, and the result is cached until the process restarts. A request with a different `Host` (a client can send any value) can therefore pin the callback URI to another host, after which logins from the real host are rejected upstream as a `redirect_uri` mismatch.

Set `gateway.publicURL` whenever the external URL is fixed, such as behind a reverse proxy or load balancer:

```yaml
gateway:
  publicURL: https://mcp.example.com
```

It takes an `http` or `https` origin with no path, query, or fragment. See [Configuration](configuration.md).

## Requests from web pages

By default `/mcp/<name>` only checks that a Bearer token is present. On a server where nobody verifies that token, any site open in a user's browser could attach an arbitrary token and call tools that run with the operator's credentials. The following servers therefore answer `403 forbidden_origin` to a request carrying a web page's `Origin` (`http` / `https`, `null`, and so on):

- MCP `stdio` backends
- MCP `http` backends and A2A agents with none of `oauth2` (including one that was auto-discovered for MCP), `tokenExchange`, and `forwardCallerToken`
- OpenAPI / Swagger servers with `authValue`, `googleServiceAccount`, or `headers`
- Servers with an A2A agent attached under `agents` that has neither `oauth2` nor `tokenExchange`
- `reverse` servers with static pairing, and `reverse` servers whose identity is `source: header` without `hash` (a page can guess the header value and send it)

`GET /mcp/list?tools=true` is rejected in the same way, because it queries the backends with the operator's credentials (unless `server` names a server not listed above). A `GET` from a page that uses DNS rebinding carries no `Origin`, so a request received on a loopback address also gets `403` unless its `Host` is `localhost` or a loopback address. On a gateway listening on an internal network address, this does not stop such a page from reading the list (names and descriptions). Restrict `Host` at a reverse proxy in front of the gateway, or enable `authz`.

A server that verifies the token with `auth.jwt` is not affected. Neither are clients that send no `Origin` (MCP clients such as Claude Code, CLIs) and browser extensions.

An MCP `http` backend whose OAuth 2.1 is auto-discovered counts as one of these servers until discovery has run (including on a pod that has not handled a login, and after a restart). A request without a token still gets `401`, so a browser-based client can start the login. To keep it from getting `403` after logging in, allow the origin of the page.

A server that puts a fixed API key in `headers` alongside `forwardCallerToken`, `oauth2`, or `tokenExchange` is not rejected either, on the assumption that the upstream verifies the caller's token. If the upstream accepts a request on the API key alone, web pages can call its tools too. Verify the token with `auth.jwt`.

An OpenAPI / Swagger server with no authentication settings forwards the caller's token upstream, so it is not rejected. If its upstream requires no authentication (an API that only the internal network can reach, for example), web pages can call its tools too. Verify the token with `auth.jwt`.

To call such a server from your own browser-based client, set `auth.jwt`, or allow the origin of the page:

```yaml
gateway:
  allowedOrigins:
    - https://chat.example.com
```

`"*"` allows every origin. Any site opened in a browser that can reach the gateway can then call the tools, so avoid it.

## Verifying client JWTs at the gateway (`auth.jwt`)

By default the gateway only checks that `/mcp/<name>` requests carry a Bearer token; it does not verify the token and leaves that to the backend that receives it (see [What the backend receives](#what-the-backend-receives)). With `auth.jwt` the gateway verifies the token before forwarding, with the same verifier as `identities` (`source: jwt`): signature against the JWKS, `iss`, `aud` and `exp` (a token without `exp` is rejected). A token that fails verification gets `401` with the usual `WWW-Authenticate: Bearer resource_metadata=...` challenge. Servers without `auth.jwt` keep the pass-through behavior. The JWKS is fetched at startup (an unreachable `jwksURL` fails startup) and cached and refreshed by the verifier. `transport: reverse` servers authenticate through `identity` instead and reject `auth`. A top-level [`agents`](a2a-agents.md) entry has no `auth` field, so the gateway never verifies the token sent to it; attach the agent under `mcpServers.<name>.agents` to have that server's `auth.jwt` cover it.

```yaml
mcpServers:
  ga4:
    auth:
      jwt:
        issuer: https://issuer.example.com
        jwksURL: https://issuer.example.com/keys
        audience: manifold
```

| Field      | Type   | Description                                                                          |
| ---------- | ------ | ------------------------------------------------------------------------------------ |
| `issuer`   | string | Expected `iss` (absolute URL, **required**)                                          |
| `jwksURL`  | string | JWKS URL used to verify the signature (absolute URL, **required**)                   |
| `audience` | string | Expected `aud` (**required**, so a token minted for another resource is not accepted) |
