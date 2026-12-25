# Downstream client registration

[← Documentation](../README.md#documentation) · [日本語](oauth-clients_ja.md)

Manifold acts as an OAuth 2.1 authorization server for the MCP clients in front of it, and as an OAuth client towards the backend it proxies. A downstream client becomes known to Manifold in one of two ways:

- **Dynamic client registration (RFC 7591)** — the client posts its metadata to `/{server_name}/auth/clients` and receives a generated `client_id`. Always available.
- **Client ID metadata document (CIMD)** — the client presents an HTTPS URL as its `client_id`, and Manifold fetches the metadata document from that URL. Enabled with `oauth.cimd.enabled`.

```mermaid
flowchart LR
  C[MCP client] -->|client_id| L[Authorization endpoint]
  L --> R{Resolve client}
  R -->|registered via DCR| OK[Client registration]
  R -->|HTTPS URL and CIMD enabled| D[Fetch metadata document]
  D --> OK
  R -->|otherwise| E[401 invalid_client]
  OK --> U{Resolve upstream client}
  U -->|mapped in clients| A[Redirect to upstream authorization endpoint]
  U -->|unmapped and unknownClient is default| A
  U -->|unmapped and unknownClient is reject| E
```

## Public URL (`gateway.publicURL`)

```yaml
gateway:
  publicURL: https://gateway.example.com
```

The URL used in the OAuth metadata and in the callback URL given to the upstream authorization server (`<publicURL>/{server_name}/auth/callback`). When unset, it is built from the request's `Host` and `X-Forwarded-Proto`. Write the host name in ASCII (use Punycode for internationalized names).

Set it if you use OAuth where untrusted parties can reach the gateway. A caller can send any `Host`. A server whose upstream OAuth is auto-discovered takes the callback URL from the `Host` of the first login, registers a client with the upstream using it, and uses that client for everyone's logins until the process exits. If that first request carried a forged `Host`, other users cannot log in, and an authorization code could reach the forged host. Manifold logs a warning when it registers a client with a non-loopback `Host` and this setting is unset.

Once it is set, `resource` in the metadata is always this URL as well. Many clients check that `resource` matches the URL they connect to. Point clients that connect through an internal URL or an alias to `<publicURL>/mcp/{server_name}`.

## Redirect URIs (`redirect_uri`)

`redirect_uri` must match a registered value exactly. The exception is `http` with a loopback host (`localhost`, `127.0.0.1` or `[::1]`), where the port may differ (RFC 8252), because native apps listen on whatever port is free at each login. The host, path, and query must still match.

When the upstream authorization server returns an error (for example, the user declined consent), the gateway redirects to `redirect_uri` with `error` and `state`. The upstream's error description is not passed on.

## Dynamic client registration (DCR)

`POST /{server_name}/auth/clients` and `POST /register` accept registrations without authentication and keep them for up to 90 days. With the in-memory store (the default), a restart also loses them; use SQLite or Redis to keep them (see [Session and token store](configuration.md#session-and-token-store)). The body is limited to 64 KiB. The number of registrations is not limited, so where untrusted parties can reach the gateway, rate-limit these two paths in the proxy in front of it.

## Client ID metadata documents

```yaml
oauth:
  cimd:
    enabled: true
    allowedOrigins:
      - https://client-a.example.com
      - https://client-b.example.com
    cacheTTL: 1h
    maxDocumentSize: 65536
```

When enabled, `/.well-known/oauth-authorization-server/mcp/{server_name}` advertises `client_id_metadata_document_supported: true`, and a `client_id` that is not a registered DCR client is treated as a document URL. It is accepted only when all of the following hold:

- `https` scheme, a host name that is neither an IP literal nor `localhost`, a path other than `/`, and no fragment or userinfo
- its origin is in `allowedOrigins` (when that list is non-empty)
- the connection made to fetch it is not refused by the address filter (see below)
- the response is `200` with `Content-Type: application/json`, no larger than `maxDocumentSize`, and reached without following a redirect
- the document's `client_id` equals the requested `client_id` byte for byte (no normalization)
- `redirect_uris` is non-empty and every entry either uses `https`, or uses `http` with a loopback host (`localhost`, `127.0.0.1` or `[::1]`; any port)
- `token_endpoint_auth_method` is absent or `none` (CIMD clients are public clients)
- `grant_types`, when present, includes `authorization_code`

The address filter refuses to connect to loopback, link-local (which includes the `169.254.169.254` metadata address), unspecified, `0.0.0.0/8`, multicast and limited-broadcast (`255.255.255.255`) addresses, and to private ranges (RFC 1918, `100.64.0.0/10`, `fc00::/7`). `SKIP_SECURE_CLIENT` does not lift it. Its limits:

- It is a deny-list, not a guarantee that the address is public: other special-purpose ranges such as `198.18.0.0/15` are not refused, and a directed broadcast address is not refused for being one (it is refused only when it falls in a range listed above).
- It checks an address when the gateway opens a connection to it. A client that is already cached is not checked again until its cache entry expires, even if the host's DNS has changed since. A fetch that reuses a connection kept open from an earlier fetch (an idle connection is kept for up to 45 seconds) is sent to the address checked back then, without a new DNS lookup or check.
- When `HTTPS_PROXY` applies to the host, the gateway checks the host before handing it to the proxy. A host name is resolved with the gateway's DNS and checked; a name the gateway cannot resolve (including no answer within 2 seconds) is let through. The proxy resolves the address it actually connects to, so have the proxy refuse internal addresses as well. The proxy's own address is not checked.

A resolved client is cached for the shorter of `cacheTTL` and the response's `Cache-Control: max-age`; `no-store` / `no-cache` disables caching wherever it appears in the header. Anything else is rejected as `invalid_client`, with the reason recorded in the log only. A CIMD client is not bound to a single MCP server, so it must reach the authorization endpoint that carries a server name (`/{server_name}/auth/login`) rather than the `/authorize` alias.

`private_key_jwt` and `jwks_uri` are not supported.

### `oauth.cimd` reference

Accepts downstream clients that present an HTTPS `client_id` resolving to a client ID metadata document, instead of registering through DCR (see [Downstream client registration](#downstream-client-registration)). Disabled by default.

| Field             | Type     | Description                                                                                          |
| ----------------- | -------- | ---------------------------------------------------------------------------------------------------- |
| `enabled`         | bool     | Enable CIMD client registration (default: `false`)                                                   |
| `allowedOrigins`  | []string | When non-empty, only `client_id` URLs on these origins are accepted. Applied before the document is fetched |
| `cacheTTL`        | duration | Upper bound on how long a resolved client is cached (default: `1h`). A shorter `Cache-Control: max-age` wins |
| `maxDocumentSize` | int      | Maximum number of bytes read from the document (default: `65536`)                                    |

## Mapping downstream clients to upstream clients

Without a mapping, every downstream client shares one upstream client, so the upstream consent screen always shows Manifold. If the user already has an upstream session for that client, another downstream client can obtain an authorization code without the user consenting to it (confused deputy). Manifold has no consent page of its own; instead, each downstream `client_id` can be mapped to its own upstream client, so the upstream authorization server renders the consent screen under that client's registered name and tracks consent per client.

```yaml
mcpServers:
  my-api:
    spec: https://example.com/api/openapi.json
    baseURL: https://example.com
    oauth2:
      authURL: https://example.com/oauth/authorize
      tokenURL: https://example.com/oauth/token
      scopes: [read, write]

      clients:
        - downstreamClientID: "https://client-a.example.com/oauth-client.json"
          clientID: client-a
          clientSecret: ${CLIENT_A_SECRET}
        - downstreamClientID: "https://client-b.example.com/.well-known/oauth-client"
          clientID: client-b
          clientSecret: ${CLIENT_B_SECRET}

      unknownClient: reject
```

`clients` is a list rather than a map keyed by the downstream `client_id`, because the configuration loader lower-cases map keys and splits them on `.` — neither of which a CIMD URL or a DCR-issued `client_id` survives. Keeping the value in `downstreamClientID` preserves it byte for byte.

The mapping doubles as a whitelist: with `unknownClient: reject` (the default once `clients` has at least one entry; with an empty `clients` the default is `default`, so set `unknownClient: reject` explicitly to refuse every client), a downstream client without a mapping is refused with `invalid_client`, and the rejected `client_id`, client name, and server name are logged for auditing. Manifold never skips the upstream redirect, so consent is always decided upstream.

Independently of `clients` and `unknownClient`, a client registered through DCR may only use the MCP server it registered with, while a CIMD client stays usable across servers (see the [design document](design/dcr-client-server-binding.md)).

`unknownClient: default` keeps the previous behavior for unmapped clients, falling back to the shared `clientID` / `clientSecret`:

```yaml
      unknownClient: default
      clientID: manifold
      clientSecret: ${MANIFOLD_SECRET}
      authParams:
        prompt: consent
```

Note that `default` cannot fully prevent the confused deputy problem — unmapped clients still appear upstream as Manifold. Adding `prompt: consent` through `authParams` mitigates it, but `prompt` is an OpenID Connect parameter and plain OAuth 2.0 authorization servers may ignore it. For production, prefer `reject` with an explicit `clients` whitelist.

Automatic OAuth 2.1 discovery (used for MCP backends without an `oauth2` block) uses the configured `cimdClientID` through CIMD when the upstream supports it; otherwise, it registers Manifold through DCR. Set `clientRegistration: cimd` or `dcr` to use only that method (no fallback; a mismatch with the upstream fails discovery). `clients` does not apply to either flow.
