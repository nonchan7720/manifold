# Upgrade notes

[← Documentation](../README.md#documentation) · [日本語](upgrading_ja.md)

What to check when upgrading across versions, newest first. Every section between your current version and the target applies: when upgrading from 1.24.x to the latest release, read all of them. Each section also says what to watch for during a rolling update (while old and new Pods run side by side) and before rolling back.

The full list of changes is in the [CHANGELOG](../CHANGELOG.md).

## Upgrading from 1.33.x or earlier

**Logs, traces, and the audit log no longer record the ID in the URLs of saved files.** Anyone who knows the ID of a file saved to `storage` can download it from `/media/download/{id}` without authenticating. 1.33.x and earlier left that ID in the access log (`path` and `request-uri`), in `url.path` on spans, and in the error message when an S3 operation failed. When an S3 pre-signed URL, which is returned if `storage.hostURL` is not set, was passed as a tool argument, the ID was also left in `url.full` on the span of the gateway's download. When the audit log records arguments (`audit.includeArguments: true`), it was left in `arguments` too. The same applied to `resource` in the audit log, `resource-uri` on spans, and the `authz` decision log when the URL was passed as the URI of `resources/read`. The ID is now replaced, as in `/media/download/REDACTED` (see [URLs recorded in traces and logs](observability.md#urls-recorded-in-traces-and-logs)).

- If you count downloads per file from logs or traces, that no longer works. Use S3 server access logs or CloudTrail data events instead.
- The `arguments` in the audit log no longer show which file was passed either. An ID that is not part of a URL, such as one passed as a file name, is still recorded.
- The ID is also removed from the error message returned to the caller when saving to S3 fails. For connection failures, the URL in it is cut down to the scheme and host.
- Logs and traces written by 1.33.x and earlier still contain the IDs. If the bucket still holds files that readers of those logs should not see, delete the files or the logs.
- No configuration change is needed, and neither stored data nor the download URLs in tool results change. **During a rolling update**, Pods still on 1.33.x keep recording the ID. **Rolling back** restores the previous behavior.

**With OpenAPI 3.x, form values are now sent when the request body also lists a media type without a schema.** This applies to operations whose `requestBody` has both `application/json` without a schema (such as `application/json: {}`) and a form with one (`application/x-www-form-urlencoded` or `multipart/form-data`), or both `application/x-www-form-urlencoded` without a schema and `multipart/form-data` with one. For these, 1.33.x and earlier listed the form fields as tool arguments but did not send the values passed for them. They are now sent as that form.

- For these operations, the request that reaches the upstream API changes. Check any setup that relied on the call having no body. Calls that passed a `body` argument, which the tool did not list, for the `application/json` without a schema are no longer sent with it.
- When a query or other parameter has the same name as a form field, the value passed goes to both. Until now it went to the parameter only. An operation that lists only the form already works this way. Headers and cookies that are already set, for example through `headers`, and headers that are never sent, such as `Authorization`, do not take the argument value, so for those it goes to the form only.
- When the form has a file field, the gateway now downloads the file from a URL passed for it and sends it upstream. The value was unused until now, so nothing was downloaded. If the download fails, a call that used to succeed now returns an error. The same limits apply as for any other file field. The official Docker image allows downloads from private addresses by default, so if you have such operations, check `allowedHosts` and `deniedCIDRs` under `fileFetch` (see [Downloading files from URLs](files.md#downloading-files-from-urls-filefetch)).
- The tool arguments (the input schema) do not change, so there is no need to regenerate `tools.file` or change the configuration, and stored data does not change either. **During a rolling update**, Pods still on 1.33.x keep dropping the values. **Rolling back** restores the previous behavior.

**GET / DELETE tools with a `multipart/form-data` body no longer send a body when there is no value to send.** This covers passing no values, and passing only empty arrays or objects with nothing in them (`{}` passed for a file field is still an error). 1.33.x and earlier sent an empty multipart body and its `Content-Type`. JSON and urlencoded bodies were already left out in this case. The same goes for `in: formData` with a file (`type: file`) in Swagger 2.x. Operations that also list `application/json` or `application/x-www-form-urlencoded` without a schema already sent no body, so nothing changes for them when there is no value. No configuration change is needed, and stored data does not change.

## Upgrading from 1.32.x or earlier

From 1.33.0 Manifold can serve Agent Skills with the MCP Skills extension (SEP-2640; see [Skills over MCP](openapi.md#skills-over-mcp-x-mcpskills)). A spec without `x-mcp.skills` behaves exactly as before.

If you use [`authz`](authorization.md), add a rule for `skill://` (such as `<server name>/resource:skill://**`) before using skills: `skills/list`, `skills/get` and `resources/*` are decided under `resource:skill://...`.

- **`tools.file`**: the `skills` section is new, and `version` stays `1`. Older gateways ignore unknown keys when they read the file (they do not use strict decoding), so a file that has a `skills` section still starts on 1.32.x and earlier and serves its tools; it just does not serve the skills. Rolling updates and rollbacks therefore need no special order. If you add `x-mcp.skills` to a spec that already has a `tools.file`, regenerate the file (`manifold openapi generate`) before deploying 1.33.0. With `tools.file` the gateway never reads the live spec, so it cannot notice a skill that was added only there; it keeps serving what the file has (no skills). A forgotten regeneration is caught by `manifold openapi generate --check` in CI. The startup check (`generated skills are stale`) compares the file with itself and with the current config: it fails when the `x-mcp.skills` declarations in the spec embedded in the file do not match the file's `skills` section, or when the rendered files no longer match the recorded digests (for example after `tools.overrides`, `tools.include` or `tools.exclude` changed, or the file was edited by hand).
- **After changing tool names**: with skills, `tools.overrides`, `tools.include` and `tools.exclude` also change the rendered `SKILL.md`, so regenerate `tools.file` after editing them (as already required for `tools.exclude`).
- **MCP backends**: the gateway now always declares the `io.modelcontextprotocol/skills` extension for an MCP backend server and answers `skills/list` (an empty list when the upstream has no skills) and `skills/get`. A `skill://` resource of the upstream, which used to be forwarded as-is, is now exposed under `skill://<server name>/...`. A client that read an upstream skill through the gateway by its original URI has to use the new one.

**OpenAPI / Swagger servers now follow the spec for path-level, header, and cookie parameters.**

- **Path-level parameters (OpenAPI 3.x)**: 1.32.x and earlier did not read `parameters` written on a path, so `/users/{id}` with `id` defined only on the path was sent with `{id}` as is. These parameters are now part of the input schema and are sent.
- **Header and cookie parameters**: they were shown in the input schema but never sent. They are now sent, without replacing the headers in your configuration or the credentials the gateway adds. Because values that used to be ignored are now sent, a cookie value with characters not allowed in a cookie (such as `;`) or a header value with a line break is now an error. Headers that are never sent, such as `Authorization` and `Accept`, are removed from the input schema (see [Parameter names and request bodies](openapi.md#parameter-names-and-request-bodies)).
- **Request bodies (OpenAPI 3.x)**: a body defined only as `application/vnd.api+json` or `application/json; charset=utf-8`, for example, is now part of the tool arguments and is sent. So are forms with a parameter (such as `multipart/form-data; charset=utf-8`), and `*/*` and `application/*` (sent as JSON). They used to be ignored, and the request was sent without a body. A body whose top level is an array, or with an argument name that collides with a parameter of the operation, is still not sent (see [Parameter names and request bodies](openapi.md#parameter-names-and-request-bodies)).
- **`Content-Type` of the request body (Swagger 2.x)**: when `consumes` has no `application/json` but has a `+json` type such as `application/vnd.api+json`, `in: body` is sent with that `Content-Type`. It used to be always `application/json`. `application/json-patch+json` is never picked; if it is the only one, `application/json` is sent. If the spec sets a `+json` type in its top-level `consumes` and an operation cancels it with an empty `consumes`, regenerate the `tools.file`: files from 1.32.x and earlier do not keep the empty `consumes`, so the `+json` type is sent.
- **Base URLs ending in `/`**: when `baseURL`, `servers` in OpenAPI 3.x, or `basePath` in Swagger 2.x ends in `/`, the request goes to `/items` instead of `//items` (this includes `basePath: /`). If routing or authorization in front of the upstream relies on paths containing `//`, update it.
- **Swagger 2.x without `host`**: when `baseURL` is not set, the API URL is still the directory of the spec. A warning is now logged when it does not match `basePath`; if you see it and the API is served elsewhere, set `baseURL`. When the spec URL does not end in `.json`, `.yaml` or `.yml`, which used to be an error without `baseURL`, the URL is now built from the host the spec was fetched from and `basePath`. Without `basePath`, and in a few other cases, `baseURL` is still required (see [OpenAPI / Swagger backends](openapi.md)).
- **`tools.file`**: a file generated by 1.32.x or earlier still loads, with a warning when it lacks path-level parameters or the request bodies above, or lists headers that are never sent. `manifold openapi generate --check` reports these as stale.
- **Values written to `tools.file`**: `manifold openapi generate` in 1.32.x and earlier wrote some values in a form that changes when read back. Round numbers of a million or more, such as `maximum: 1000000`, and small ones such as `0.0000001` became strings, which could make startup fail, and tabs inside descriptions were lost. Regenerate the file if this applies to you. Existing files are read as before, and 1.32.x can also read these values in a regenerated file.
- No configuration change is needed, and stored data is unchanged. **During a rolling update**, pods still on 1.32.x behave as before. **Rolling back** restores the previous behavior. In both cases, take care with `tools.file`: 1.32.x refuses to start with a file regenerated by the new version if the spec has path-level parameters or the request bodies above, or lists headers that are never sent. Switch to the regenerated file only after no 1.32.x pods remain, and restore the previous file together with the old version.

**An MCP `http` backend with `Authorization` under `headers` is no longer auto-discovered for OAuth 2.1.** In 1.32.x and earlier, a server that authenticates to its upstream through `headers` could still be auto-discovered by anyone calling the unauthenticated `/register` and `/authorize`. Once discovery succeeded, the caller's token replaced the `Authorization` from `headers` until that process restarted, so the configured authentication was no longer used. Such a server is now excluded from discovery, like one with `authValue`, and a login request gets `500 oauth2 not configured for this server` unless `oauth2` is set explicitly. A value without credentials (empty, or just `Bearer` because an environment variable is unset) does not exclude the server. The discovery probe is also sent with `headers`, so a backend that a header such as `X-Api-Key` already authenticates no longer answers `401` and is not detected as requiring OAuth.

- A setup that relied on both `Authorization` under `headers` and auto-discovery (the `headers` value until the first login, per-user OAuth afterwards) can no longer log in. Remove `Authorization` from `headers` to use OAuth, or keep it to use the static authentication.
- A setup that sends another credential such as `X-Api-Key` under `headers` to a backend that accepts either that key or OAuth can no longer log in through auto-discovery (`500 oauth2 discovery failed`), because the probe succeeds with the key. To keep the per-user login, do one of the following. Either set `oauth2` explicitly (`clientID`, `clientSecret`, `authURL`, and `tokenURL`; `clientSecret` may be omitted when `clientID` is a CIMD URL) and remove `clientRegistration` and `cimdClientID`, which fail validation together with `oauth2`. Or remove the key from `headers` and keep using auto-discovery; `clientRegistration` and `cimdClientID` can stay.
- Other setups need no config change, and no persisted data changes. **Rolling update**: pods still on 1.32.x keep discovering as before. **Rolling back** returns to the old behavior.

**Some spec changes get a different level in `openapi diff` and in spec refresh.** oasdiff, which compares the specs, was updated to 1.46.0. This can change the result of `openapi diff --fail-on` and which refreshed specs `rejectOn` rejects.

- **Stricter (info → error)**: a change to the root `security` is reported on each webhook operation that inherits it, and adding an operation with an invalid `x-stability-level` is reported too.
- **Looser**: editing several inline subschemas of `oneOf` / `anyOf` is reported as the changes inside them, often at a lower level, instead of as subschemas removed and added. Removing a deprecated webhook follows the deprecation process.
- **Output**: a webhook that is added or removed now has an operation such as `POST webhook:<name>`, once per operation. It is tied to no MCP tool, so `--by-tool` keeps listing it under `(spec-wide)`.
- No config change and no persisted data change. **Rolling update**: pods still on 1.32.x keep judging a refreshed spec by the old levels. **Rolling back** returns to them.

**The WebMCP reverse gateway now rejects requests from web pages.** In 1.32.x and earlier, `/edge/ws`, `/edge/pair`, and `/mcp/{name}` of a reverse server under `edge.pairing.type: static` did not check `Origin`. Any site open in the user's browser could therefore issue a pairing code on the local gateway, obtain an edge token, impersonate a tab, and call the tools of a connected tab. These endpoints now answer `403 forbidden_origin` to a request carrying a web page's `Origin` (`http` / `https`, `null`, and so on). `Access-Control-Allow-Credentials: true` is also removed from every response: combined with `Access-Control-Allow-Origin: *`, browsers never exposed a credentialed response, so it had no effect.

- Clients that send no `Origin` (MCP clients such as Claude Code, CLIs, Node's `fetch`) and the bundled browser extension (`chrome-extension://`) are not affected.
- A client that connects from a browser page straight to a static reverse server (for example MCP Inspector's direct connection) stops working. Add the page's origin to `gateway.allowedOrigins`, connect through a proxy, or use a client that sends no `Origin`.
- No config change and no persisted data change. **Rolling update**: pods still on 1.32.x keep accepting those requests. **Rolling back** returns to the old behavior.

**`/mcp/{name}` of a server that does not check its caller now rejects requests from web pages.** In 1.32.x and earlier, even a server running on a fixed credential such as `authValue`, or a `stdio` server, only checked that a Bearer token was present. Any site open in a user's browser could therefore attach an arbitrary token and call the gateway's tools. These servers now answer `403 forbidden_origin` to a request carrying a web page's `Origin`, and so does `/mcp/list?tools=true`. An `Origin` equal to the gateway's own counts too (the gateway serves no pages). See [Authentication](authentication.md#requests-from-web-pages) for which servers this covers.

- If a browser-based client (your own chat UI, a page that shows the tool list, MCP Inspector's direct connection, and so on) calls such a server or `/mcp/list?tools=true`, add the page's origin to `gateway.allowedOrigins`. 1.32.x ignores the unknown key, so you can add it **before upgrading**. Servers that verify the token with `auth.jwt`, or that use the caller's token (`oauth2` and so on), are not affected. An MCP `http` backend that relies on OAuth 2.1 auto-discovery is covered on pods where discovery has not run yet, so add the origin for it too.
- The same goes for the UI of a desktop or mobile app (Tauri, Capacitor, a VS Code webview, and so on) that calls the gateway directly: add the origin it sends, such as `tauri://localhost`. A UI whose origin is `null` or `file://` cannot be allowed individually; set `auth.jwt`, or call from the native side of the app, which sends no `Origin`.
- Clients that send no `Origin` are not affected.
- If a reverse proxy on the same host forwards to loopback while keeping the public `Host`, `/mcp/list?tools=true` answers `403`. Rewrite `Host` to `localhost` when forwarding (`/mcp/{name}` already had this restriction).
- No persisted data change. **Rolling update**: pods still on 1.32.x keep accepting those requests. **Rolling back** returns to the old behavior.

**Edge tokens and pairing codes are now stored under keys that do not contain the value.** In 1.32.x and earlier, the WebMCP reverse gateway stored edge tokens (`edge:token:<token>`) and pairing codes (`edge:pairing_code:<code>`, `edge:pair_fail:<code>`) under keys containing the value itself. Keys appear in plain text in store-layer spans, Redis commands, and persisted data. They now use SHA-256 keys (such as `sha256/edge:token:<hex>`), like the OAuth `state` and authorization codes.

- **Existing edge tokens** keep working. A token found under the old key is copied to the hashed key on its first authentication, and only the hashed key is read and written from then on. No re-pairing is needed.
- **The old key** is not deleted; it expires 30 days after it was last used. Until then, a key containing the token remains in the store. To remove it sooner, delete the keys starting with `edge:token:` once every pod runs the new version (do not delete keys starting with `sha256/`).
- **Rolling update**: pods on 1.32.x keep authenticating tokens whose old key still exists. A token paired on a new pod cannot be authenticated by a 1.32.x pod (the extension asks to pair again). Bindings a new pod adds to an existing token (pairing an additional profile) are not visible to 1.32.x pods either. Conversely, a binding a 1.32.x pod adds to a token that a new pod has already authenticated is not visible to the new pods (the same applies when you roll back and then upgrade again). Pairing reports success but the tab is not reachable, so pair again once every pod is updated. The bundled browser extension never sends an existing token, so it is not affected. A pairing code (valid for 5 minutes) fails with `invalid_code` when the pod that issued it and the pod that exchanges it run different versions; issue a new code.
- **Rolling back**: tokens issued before the upgrade keep working until their old key expires (30 days after 1.32.x last used it). Tokens issued by the new version cannot be read and need re-pairing.

**Data of an OAuth login in progress is now stored encrypted.** In 1.32.x and earlier, the upstream `client_secret`, the PKCE `code_verifier`, and the client's `state` were stored in plain text in the store (Redis / SQLite) from the start of a login until its callback (up to 10 minutes). They are now encrypted with `gateway.encryptKey`, like the upstream token. The upstream token held for an authorization code is also deleted from the store as soon as the code is exchanged.

- Data in the old format is still read, so logins in progress during the upgrade complete.
- **During a rolling update** and **right after a rollback**, a login started on a new pod fails if its callback reaches a 1.32.x pod. Log in again in that case. Clients that are already logged in are not affected.
- An authorization code can no longer be used twice at the same time. The redirect back to the client is now built correctly when its `redirect_uri` has a query or its `state` contains special characters.

**Logging out in the browser extension now revokes the edge token on the gateway too.** In 1.32.x and earlier, "Log out" only deleted the token stored in the extension. The token stayed valid on the gateway, and connected tabs could still be called. Logging out now drops the connection and revokes the token through a new endpoint, `POST /edge/unpair`. The gateway re-checks the token of a live connection every minute and closes the connection once it is revoked.

- **Update both the gateway and the extension.** An older extension does not call `/edge/unpair`, so the token remains. A new extension connected to a 1.32.x gateway can log out, but reports that the token could not be revoked.
- If a reverse proxy exposes `/edge/*` path by path, let `/edge/unpair` through as well.
- No config file or persisted data format change. **Rolling update**: a connection held by a 1.32.x pod is not dropped when its token is revoked (reconnecting is refused). **Rolling back** returns to the old behavior.

**The limit on pairing attempts now applies per address range for IPv6.** In 1.32.x and earlier, `/edge/pair` accepted 10 requests per minute from one IP address. A single IPv6 host can use a large number of addresses, so changing the address avoided the limit. Manifold now accepts 10 per minute from each IPv6 `/64` and 100 per minute from each `/48`. Requests over the limit still get `429 rate_limited`. The IPv4 limit is unchanged.

- No config change. **Rolling update**: old and new pods count attempts from IPv6 separately. **Rolling back** returns to the old counting.

**The gateway URL used for OAuth can now be fixed with `gateway.publicURL`.** In 1.32.x and earlier, the metadata and callback URLs were always built from the request's `Host` and `X-Forwarded-Proto`. Without the setting nothing changes, but set it where untrusted parties can reach the gateway (see [Public URL](oauth-clients.md#public-url-gatewaypublicurl)).

- When you set it, check that it matches the callback URL registered with the upstream authorization server (`<publicURL>/{server_name}/auth/callback`). Point clients that use OAuth to `<publicURL>/mcp/{server_name}` too. A client that connects through another URL may be unable to log in, because that URL does not match `resource` in the metadata.
- `X-Forwarded-Proto` accepts only `http` and `https`; other values are ignored. For a list such as `https, http`, the first value is used.
- The body of a dynamic client registration is now limited to 64 KiB instead of 1 MiB. A larger one gets `400 invalid_client_metadata`.
- The callback URL sent to the upstream is now saved with the login in progress, and the token exchange uses that value. A login that is in progress while you change `publicURL` still completes as long as the old URL reaches the gateway. Keep routing the old URL until logins in progress have finished.
- **Rolling update**: 1.32.x pods keep building the URL from `Host`. A login started on 1.32.x has no saved callback URL, so it is built from the request's `Host` as before. 1.32.x pods do not use the saved value either, so set a `publicURL` that differs from `Host` only after every pod is updated. Otherwise a login that spans old and new pods can fail and has to be started again. **Rolling back**: you can leave `publicURL` in the config (it is ignored).

**How files from A2A agents are returned, and how files are saved to `storage`, changes.**

- Without `storage`, a file returned by an A2A agent whose declared type is not an image, audio or text (`text/*`, JSON, XML, YAML) arrived as broken `text` when it was not readable as UTF-8. It is now returned in URL-safe base64. A file of a text type is still returned as is in `text`, even when it is not readable as UTF-8.
- The readable part of these base64 files is still checked by the guardrail as text. When the guardrail rewrites that text, the rewritten text is returned as before (not base64). Checking the part that is not readable as UTF-8 (Japanese text in Shift_JIS, ...) requires `guardrail.files.enabled: true`. With it enabled, content that used to be checked as text only, such as Shift_JIS text declared as `octet-stream`, is also sent as a file, so the guardrail may reject it.
- A file saved to `storage` used to be decoded first if its content happened to be valid base64. It is now saved exactly as received.
- For OpenAPI / Swagger tools, the form of a binary response that the spec declares as binary is unchanged. When the upstream returns a binary the spec does not declare, it is handled like the files of A2A agents: only what arrived as broken `text` under the same conditions is now base64. Images and audio, files saved to `storage` and returned as resource links, and content readable as UTF-8 are returned in the same form as before.
- The format of persistent data is unchanged. **During a rolling update**, pods still on 1.32.x respond as before. **Rolling back** restores the previous behavior.

**A spec with `null` entries no longer crashes the gateway.** In 1.32.x and earlier, a `null` path item or parameter in a Swagger 2.0 spec, or a `null` first server in an OpenAPI 3.x spec, crashed the gateway at startup and `openapi generate`. Such entries are now skipped.

- No config change and no persisted data change. **Rolling update** and **rolling back**: pods on 1.32.x still crash on such a spec, including one embedded in a `tools.file` generated by the new version. If you may run both versions, remove the `null` entries from the spec and generate the file again.

**The OAuth endpoints now answer as the specifications require.**

- Errors from the token endpoint are JSON (such as `{"error": "invalid_grant"}`) instead of plain text. A refresh token that the upstream authorization server rejects, or whose stored data the gateway cannot decrypt (after changing `encryptKey`, for example), returns `400` instead of `401` (one that is not in the gateway's store already returned `400`). A temporary failure of the upstream authorization server returns `502 server_error` instead of `401 invalid_grant`, and a failure to read the gateway's own store (Redis, for example) returns `500 server_error` instead of `400 invalid_grant`, so clients do not discard their login meanwhile. If the upstream refresh succeeds but the gateway cannot save the new refresh token in its store, the refresh still succeeds, as before, and the next one requires a new login. Check any client of your own that looks at the response text or status directly.
- When the upstream authorization server ends a login with an error (for example, the user declined consent), the gateway returns `error` to the client's `redirect_uri` instead of stopping at a `400` page.
- An `http` loopback `redirect_uri` is accepted even when its port differs from the registered one. `Bearer` in the `Authorization` header is case-insensitive.
- No configuration change is needed, and persistent data is unchanged. **During a rolling update**, pods still on 1.32.x answer as before. **Rolling back** restores the previous behavior.

**A `stdio` server's `env` is now also passed under the names with the case you wrote.** In 1.32.x and earlier, `GITHUB_TOKEN` reached the process as `github_token`, and when both `HTTP_PROXY` and `http_proxy` were set, the lower-case value was ignored and `http_proxy` got the value of `HTTP_PROXY`.

- **If names that differ only in case have different values**, the value of the lower-case name changes: `http_proxy` now gets the value written for `http_proxy`. To keep passing the same value as before, write the same value for both.
- The lower-case names are still passed. If you worked around this, for example with a shell in `args` that reads the lower-case name, it keeps working.
- If the gateway's own environment has the same name, the value written in `env` is passed (the gateway's value used to be). If the value of a name with upper-case letters is empty, the gateway's value is kept, as before. A name in lower case only is still passed as empty.
- A server whose `authValue` lacks a usable `header` or `value` logs a warning at startup (startup is not stopped).
- Persistent data is unchanged. **During a rolling update**, pods still on 1.32.x pass only the lower-case names. **Rolling back** restores the previous behavior.

**Fixed credentials are now sent only to the configured backend host.** In 1.32.x and earlier, the `authValue` header, the token obtained through `tokenExchange`, and the `headers` headers were also sent to another host when the backend redirected there. If the upstream API has an open redirect, for example, the operator's API key reaches a third-party host. They are now sent only to the host and port of `baseURL` (OpenAPI / Swagger), `url` (the MCP `http` transport), `prompts.url`, an A2A agent's `url` (fetching the Agent Card), and the endpoint its Agent Card declares (`message/send`); `Authorization` and those headers are removed from requests to any other host, and so is `Referer`, which carries the URL of the redirecting request (its path or query may contain a key). `oauth2`, `googleServiceAccount`, and `forwardCallerToken` already behaved this way, except on an A2A agent's `message/send`.

- A setup where the API redirects requests to another host (including another port, or `https` to `http`, but not `http` (80) to `https` (443) on the same host) that requires the same credential now fails to authenticate at the redirect target. Set `baseURL` / `url` to the host the API redirects to.
- For an OpenAPI / Swagger server with no authentication settings, the caller's token forwarded upstream is likewise no longer sent to another host on a redirect.
- No config file or persisted data change. **Rolling update**: behavior simply differs per pod. **Rolling back** returns to the old behavior.

**Calls to the guardrail, OPA, identity introspection and token endpoints no longer follow redirects to another host.** In 1.32.x and earlier, a redirect from any of these URLs was followed to any host. The content being checked, user details and credentials, and the `client_secret` were sent to that host, and its answer was used as the decision or the token.

- A setup that relies on a redirect to another host (including another port, or from `https` to `http`; `http` on port 80 to `https` on port 443 of the same host is excepted) now fails the calls or logins. Set `guardrail.url`, `authz.opaURL`, `identities.<name>.url`, `oauth2.tokenURL` and the `tokenExchange` URL (for `googleServiceAccount`, the `token_uri` in the key) to the final destination. A refresh token is renewed at the `oauth2.tokenURL` in effect when it was issued, so users need to log in again after you correct `tokenURL`.
- Within the same host, only `307` and `308` are followed. `301`, `302` and `303` are not, because they drop the request body.
- No persisted data change. **Rolling update**: 1.32.x pods still follow such redirects. **Rolling back** returns to the old behavior.

**Authorization codes and refresh tokens no longer work at another server's `/{server_name}/auth/token`.** In 1.32.x and earlier, a grant obtained by logging in to server `a` could be used at the token endpoint of `b`, so a client could end up sending `a`'s upstream token to `b`. Such a request now gets `400 invalid_grant`.

- Clients that follow the metadata are not affected. A refresh token still works between servers whose upstream client ID and token endpoint URL are both the same.
- A server whose OAuth settings are auto-discovered accepts another server's refresh token only when the pod that receives the request has already discovered them. Each pod keeps the result in its own memory, so if you run several pods and get `invalid_grant`, configure `oauth2`.
- Renaming a key in `mcpServers` (the server name) removes the endpoint under the old name. Refresh tokens obtained before the change work at the endpoint under the new name if they meet the conditions above. Otherwise, or if a client keeps using the old URL, users need to log in again.
- `/token`, which has no server name in its path, still accepts grants for any server.
- No change to the config or the persisted data format. **Rolling update**: 1.32.x pods still accept such grants. **Rolling back** returns to the old behavior.

**A spec refreshed by `gateway.specRefresh` is no longer adopted when it moves the API to another host.** A server without `baseURL` sends the operator's API key and the caller's token to the host in the spec's `servers`. In 1.32.x and earlier, rewriting the spec at its source changed that destination at the next refresh. The previous spec and tools now keep being served, and an `ERROR` is logged.

- If you move the API to another host and relied on the spec's `servers` alone to switch, set `baseURL`, or restart the gateway after the move. A change of the port is treated the same way, including one from `http` on 8080 to `https` on 8443. A change from `http` to `https` on the same host and port, from `http` on 80 to `https` on 443, or of the path only, is still adopted.
- No persisted data change. **Rolling update**: behavior simply differs per pod. **Rolling back** returns to the old behavior.

**Authorization (`authz`) now decides `resources/*` of MCP backends.** In 1.32.x and earlier, `resources/list`, `resources/templates/list`, and `resources/read` were forwarded to the backend without a decision. A user denied every tool by the policy, or a request without identity headers, could still list and read the backend's resources. They now query the same `decisionPath.call` / `decisionPath.list` as tools, under the URI prefixed with `resource:` (such as `resource:file:///reports/q1.csv`).

- If `authz` is enabled and you use an MCP backend's resources (including the `ui://` resources of [MCP Apps](mcp-backends.md#mcp-apps-apps)), add `<server>/resource:<uri>` rules to the policy **before upgrading**. Until then, resources are not listed and cannot be read. For only the MCP Apps UI, grant `<server>/resource:ui://**`. With a glob that uses `/` as its delimiter, `<server>/*` does not match a URI that contains `/` (`file:///...`, `ui://...`) but does match one that does not (such as `memo:today`) (see [Authorization](authorization.md#decision-contract)).
- A policy that ignores the name (granting everything per group, for example) grants resources as is.
- `resources/read` of a URI with a `.` or `..` segment is denied regardless of the policy.
- OPA receives more queries: one per resource listing and read.
- Deployments without `authz` are not affected. No config file or persisted data change. **Rolling update**: pods on 1.32.x keep forwarding without a decision. **Rolling back** returns to the old behavior.

**Files saved to `storage` are now checked by the guardrail.** In 1.32.x and earlier, files were not checked when `storage` was configured, even with `guardrail.files.enabled: true`, because they appear in the result only as a download URL (a resource link). The content of saved files is now sent as well.

- If you use both `storage` and `guardrail.files.enabled` (with `post_call` in `mode`), a tool that returns files totalling more than `guardrail.files.maxBytes` is rejected. The default of this cap goes from 8 MiB to 100 MiB. If you set it explicitly, or handle larger files, raise the value **before upgrading**.
- Files of a type that cannot be checked are now rejected too. With the defaults of `manifold-guardrail file`, that means types the `--extractor` does not support (ZIP, PowerPoint, audio, video), text that is not UTF-8 and declares no charset (such as a Shift_JIS CSV) or one such as ISO-8859-1, as well as 17 or more files in one call. To keep such downloads working, review `--extractor`, `--allow-unsupported-files` (which passes them unchecked), and `--max-files` **before upgrading**.
- A file declared as text with a `charset` that does not read as text is rejected even with `--allow-unsupported-files`: UTF-16 without a byte order mark (any content reads as some characters, so there is no way to tell whether it is right), an unknown `charset` name, and so on. The same goes for a file without a `charset` that is valid UTF-8 but contains NUL characters. There are two exceptions: UTF-16 without a byte order mark that is also valid UTF-8 without NUL characters is checked in both readings, and a file whose type the `--extractor` supports is transcribed instead. Files that are now rejected but are also valid UTF-8 used to be checked by `manifold-guardrail file` as garbled text, and could be let through. For a UTF-16 file, add a byte order mark or convert it to UTF-8. A file without a `charset` that is not valid UTF-8 is one of the types that cannot be checked, described above.
- **If you use `manifold guardrail bedrock`, update it before the gateway.** The request size it accepts goes up from 16 MiB to 160 MiB (`--max-request-bytes`). Left on 1.32.x, it fails larger files with `guardrail check failed`. It checks text only, so if the gateway connects to it directly, files that used to be rejected for their size now pass unchecked. To check files, put `manifold-guardrail file` in between. If you use another guardrail, confirm the size it accepts.
- `manifold-guardrail` is released separately from the gateway. The character encoding rules above and `--max-request-bytes` (160 MiB) come in the version after 1.26.3. Versions up to 1.26.3 accept requests of up to 32 MiB (files of about 24 MiB); larger files fail with `guardrail check failed`. When a newer version is available, update it before the gateway.
- That version of `manifold-guardrail` also changes the following. RTF declared as text, which used to be checked as plain text, is rejected unless the `--extractor` supports RTF (`--allow-unsupported-files` does not let it through). In its config file, `${VAR:-default}` uses the default when the variable is empty, not only when it is not set. On shutdown it waits for the checks in progress up to the limit of one request (13 minutes by default) instead of 30 seconds; a second signal stops it at once.
- While a file is being checked, the gateway uses about 3 times its size in extra memory (about 300 MiB for a 100 MiB file; the guardrail uses up to about 14 times). The number of checks running at once is not limited, so if you use `guardrail.files.enabled`, leave room in the memory of both containers, or lower `maxBytes`.
- Transcribing a large file has limits of its own (4.5 MB per document for Bedrock, for example), and `guardrail.timeout` (default `5s`) may be too short. See [Checking large files](../guardrails/README.md#checking-large-files). To keep the previous cap, set `guardrail.files.maxBytes: 8388608`.
- No config file or persisted data format change. **Rolling update**: pods on 1.32.x let the files through unchecked. **Rolling back** returns to the old behavior.

**The guardrail's `post_call` also checks the name and description of resource links.** 1.32.x and earlier did not check a `resource_link` in a result, so text placed in its `name`, `title` or `description` reached the caller without passing the guardrail.

- For tools that return resource links, more `texts` are sent to the guardrail, and a result that used to pass can be blocked or rewritten. The `uri` is not sent, nor is the same value in `name` and the others. With `guardrail.files.enabled: true`, for a link to a file the gateway saved, the content of the file is checked instead of the name and description.
- When a check carried files (`guardrail.files.enabled: true`) and the guardrail answers `GUARDRAIL_INTERVENED` without changing any text, the call is now rejected (unless all the files are images and it echoes them). In 1.32.x and earlier, the original file went through if the check also carried texts.
- When the guardrail rewrites `structuredContent`, the numbers in the JSON it returns are passed on as they are. In 1.32.x and earlier, integers above 2^53 were rounded to a different value.
- An RTF or a PDF is now sent as a file (in `files`) with `application/rtf` or `application/pdf` as its `mime_type`, even if the backend declares `text/plain`, `image/png` or another type. As `text/*`, a guardrail would check it as plain text and miss text that is encoded inside it. `manifold-guardrail file` rejects RTF by default, as a type it cannot transcribe.
- No configuration change is needed and stored data is unchanged. **During a rolling update**, pods still on 1.32.x pass them unchecked as before. **Rolling back** restores the previous behavior.

**HTML and SVG from `/media/download/{id}` are now downloaded instead of opened in the browser.** HTML returned by the upstream API used to open as a page on the gateway's origin, and its scripts ran. Images (PNG, JPEG, GIF, WebP, AVIF, and BMP), audio, video, PDF, and plain text are still displayed. The response body and `Content-Type` are unchanged, so programmatic downloads are not affected.

**An OpenAPI spec fetched over `http(s)` can no longer reference local files through `$ref`.** In 1.32.x and earlier, a `$ref` to `file://` or an absolute path was resolved even in a spec fetched from a URL. If the place serving the spec was tampered with, parts of the gateway's local files (the values of keys named like schema keywords) ended up in a tool's input schema, visible to every client through `tools/list`. A cross-origin `$ref` could also fetch URLs on the internal network.

- When `spec` is a URL and a `$ref` points at a local file, the spec fails to load (the gateway starts with no tools for that server; on a refresh it keeps the existing tools). Serve the referenced document under the same URL, or make `spec` a file path. A `spec` that is a file path or `configmap://` can reference local files as before.
- A `$ref` to an origin other than the spec's no longer fetches loopback or link-local addresses (private addresses only when `SKIP_SECURE_CLIENT` is true). Same-origin `$ref`s are unchanged unless they redirect to another origin.
- Even when `spec` is a file or `configmap://`, an `http(s)` document it references can no longer reference a local file, or a loopback or link-local address on another origin. Files and origins referenced directly by the `spec` or by local documents are still read.
- Servers started from `tools.file` (a generated catalog) are not affected. No config file or persisted data change. **Rolling back** returns to the old behavior.

**Responses received from upstreams now have a size limit.** In 1.32.x and earlier, the response of a backend and a spec fetched over `http(s)` were read into memory whatever their size. Exceeding one of the following limits is now an error (a compressed response is measured after decompression).

- A response of a backend (an OpenAPI / Swagger upstream, an MCP `http` backend, or an A2A agent): 500 MiB each (the same as the default `maxSize` of input files). A file returned as base64 counts as 4/3 of its size, so it can be up to about 375 MiB. Responses are processed in memory, so if your tools return large files, leave room in the memory limit of the container too.
- A spec fetched over `http(s)`, and each document referenced by an external `$ref`: 50 MiB each.
- One connection of the browser extension: 256 tabs at a time, and 32 MiB in total of received data waiting to be processed. The limit on a single message goes the other way, from 32 KiB up to 16 MiB.
- A response of OPA for `authz`: 16 MiB each. Exceeding it denies the request.
- Results filtered at the same time by `tools.resultFilter`: 512 MiB of estimated memory in total. This one is not an error: a call that would exceed it waits until earlier ones finish. A call whose own estimate is above 512 MiB runs alone, after all the others finish.
- A document from `prompts.url` can no longer use `range`, `template`, `block`, or functions such as `printf` in its templates ([list](openapi.md#prompts-for-an-openapi-backend-prompts)). If it does, `prompts/list` and `prompts/get` of that server return an error. `prompts.file` is not affected.
- Fetching `prompts.url` is cut off after `callTimeout` (default `10s`), and the messages returned by `prompts/get` are limited to 4 MiB in total. If the fetch used to take 10 seconds or more, raise `callTimeout`.
- No config file or persisted data change. **Rolling back** removes the limits.

**The destinations of file input URLs, CIMD `client_id`s, OAuth upstreams, and cross-origin `$ref`s are now checked behind a proxy too.** In 1.32.x and earlier, when `HTTP_PROXY` / `HTTPS_PROXY` applied to the destination, only the proxy's address was checked, so a URL such as the metadata endpoint (`169.254.169.254`) was handed to the proxy. The destination is now checked first.

- URLs that point at internal addresses and were fetched through the proxy are now refused, by the same rules as without a proxy (see [Downloading files](files.md#downloading-files-from-urls-filefetch)).
- This includes URLs the operator configures: an `http(s)` `spec`, JWKS (`jwksURL` of `auth.jwt` and of an identity), and token introspection. If these are on an internal host and are fetched through the proxy without `SKIP_SECURE_CLIENT`, **the gateway no longer starts** in the case of JWKS, and the server starts with no tools in the case of `spec`. Set the environment variable `SKIP_SECURE_CLIENT=true` **before upgrading** (the official Docker image already sets it).
- A proxy at a private or loopback address now works without `SKIP_SECURE_CLIENT`. Connecting to such a proxy used to be refused.
- Deployments without a proxy are not affected. No config file or persisted data change. **Rolling back** returns to the old behavior.

**Images and audio returned by OpenAPI / Swagger tools now display correctly when `storage` is not configured.** In 1.32.x and earlier, `data` was base64-encoded twice, so clients could not open it as an image.

- If a client of yours undoes the double encoding, change it to decode once.
- If you use `guardrail.files.enabled`, images and audio that used to slip through as text are now checked as files. So are PDFs and other files returned as base64 text (how they are returned does not change). `manifold-guardrail file` without `--extractor` rejects them.
- These files are no longer sent as text (a base64 string), so what checks them changes. If you connect directly to a guardrail that does not read files, such as `manifold guardrail bedrock`, they pass unchecked: put the [file guardrail](guardrails.md#file-guardrail-manifold-guardrail-file) in front of it. `manifold-guardrail file` has the transcribed text checked as input (`request`) by default. To apply your output-side (`response`) policies, set `--extracted-input-type response`; the input-side policies then no longer apply to the content of files.
- No config file or persisted data change. **Rolling update**: only the behavior per pod differs. **Rolling back** returns to the old behavior.

**The path of a URL written in the configuration is now masked in traces, logs, and the errors returned to callers.** In 1.32.x and earlier, a backend URL with an API key in its path, such as `https://host/s/<key>/mcp`, was left as is in traces and in the logs of some errors.

- Path segments of five or more characters in a configured URL become `REDACTED` (see [URLs recorded in traces and logs](observability.md#urls-recorded-in-traces-and-logs)). If you search or aggregate traces by the path in `url.full`, update the conditions.
- The error that `tools/call` returns when a backend cannot be reached changes too: the path and query of the URL are gone (`Get "https://api.example.com/v1/items/1": …` becomes `Get "https://api.example.com": …`). When the text of an error returned by an MCP `http` backend contains a URL, the values of `token` and the like in it become `REDACTED`. If you branch on the text of errors, update the conditions.
- More query parameters are masked in access logs and traces: `key`, `sig`, `signature`, those of presigned URLs (`X-Amz-Signature` and so on), and names that stand for an API key, such as `x_api_key`.
- Traces and logs already stored are not changed. If you used a URL with a key in its path, consider reissuing the key.
- Logs written during startup after telemetry is initialized (fetching a spec, for example) now go to standard output as JSON, like the logs after startup, and to OTLP as well if `telemetry` exports logs. They used to go to standard error as text. Logs written before that point (the warning that `gateway.encryptKey` is not set, for example) are unchanged.
- Persistent data is unchanged. **During a rolling update**, pods still on 1.32.x record URLs as before. **Rolling back** restores the previous behavior.

**For A2A agents, credentials are no longer sent when an agent card fetched from an `https://` `url` has no usable `https://` endpoint.** 1.32.x and earlier sent them to the `http://` endpoint in cleartext.

- This covers `headers`, `authValue`, and the caller's token (`oauth2`, `tokenExchange`). The warning `agent card declares no usable https:// endpoint` is logged, and calls fail if the agent requires authentication. Declare an `https://` URL in the card, or set `url` to `http://` if cleartext is acceptable.
- Stored data is unchanged. **During a rolling update** and after **rolling back**, pods on 1.32.x send credentials as before.

**The audit log (`audit`) also records `resources/read`.** 1.32.x and earlier recorded only `tools/call`.

- These records have `event` set to `resource_read`, the URI in `resource`, and no `tool`. If something that reads the log assumes `tool` is on every line, filter by `event`. Records of `tools/call` keep their format.
- A key that a backend puts in the path of a resource URI is recorded as is. Mask it with [`audit.redact.patterns`](audit-log.md#redacting-secrets-auditredact).

**`cacheScope` is now `private` when a backend omits it.** 1.32.x and earlier filled in `public`, which lets caches on the way share a result between callers, although a backend may return a different result to each caller.

- A shared cache that relied on `public` no longer stores these results. If they are the same for every caller, have the backend send `cacheScope: public`; Manifold passes it on, except for results filtered by authz, which are always `private`. The lists that Manifold builds itself, namely the prompts of an OpenAPI server and the tools of an A2A agent, are also always `private`.

**The guardrail now checks files returned as plain text by their content too, even without `storage`.** In 1.32.x and earlier, even with `guardrail.files.enabled: true`, these were checked only as text: a PDF or similar file returned by an A2A agent, an OpenAPI / Swagger response of a non-text type that the spec does not declare as binary, and a PDF or RTF declared as text. Those formats can encode the text inside them, so it could be missed.

- The content is now sent in `files` as well. A tool is rejected if the files total more than `guardrail.files.maxBytes`, or if the guardrail does not support their type.
- With the defaults of `manifold-guardrail file`, the types that are now rejected include ZIP, RTF, `application/x-www-form-urlencoded`, `application/jwt` and `multipart/*`. To keep using such a tool, pass `--allow-unsupported-files` (files of these types then pass without their content being checked as files; the text is still checked as before) **before upgrading**.
- Types that are readable as they are (`text/*`, JSON, XML, YAML, JSON Lines, CSV, TOML, JavaScript, SQL, ...) are checked only as text, as before.
- Persistent data does not change. During a **rolling update** and after a **rollback**, 1.32.x pods check them only as text, as before.

**For MCP servers whose upstream OAuth is discovered automatically, only the needed scopes are requested.** 1.32.x and earlier requested every scope the authorization server advertised (`scopes_supported`), so the gateway could end up holding a token with scopes for other APIs or for administration. It now requests the scopes the backend advertises (see [Authentication](authentication.md)).

- If you relied on a scope the backend does not advertise, the permission is missing after the next login. Configure `oauth2` and list the scopes you need in `scopes`. Do the same if the login now fails with an error such as `invalid_scope`, because the authorization server does not accept a scope the backend advertises.
- Clients that are already logged in keep their current scopes until they log in again.
- Persistent data does not change. During a **rolling update**, pods still on 1.32.x request scopes as before. A **rollback** restores the previous behavior.

**When two OpenAPI / Swagger operations have the same tool name, the same one is now always served.** In 1.32.x and earlier, when names collided (`getItem` and `getitem`), which one was served changed on every start, so an authorization rule or a `tools.exclude` entry could apply to a different operation.

- The first one in path order, then method order, is served, and a warning names the one that is dropped. To serve the other one, give them different `operationId`s in the spec, or list the `operationId` of the served one in `tools.exclude` (if it is the same as the tool name, all in lowercase for example, that excludes both).
- A `tools.file` that contains the operation that is no longer served fails startup as stale. Regenerate it with `manifold openapi generate`. Such a file already failed startup at random on 1.32.x.
- During a **rolling update** and after a **rollback**, 1.32.x pods still choose at random.

**A `/` is added when the `basePath` of a Swagger 2.x spec does not start with one.** 1.32.x and earlier built a different host name, such as `https://api.example.comv1`, and tried to send credentials there. No configuration change is needed.

**The startup error for a malformed `${VAR}` reference in the configuration no longer prints the value.** It names the setting instead. Write `$$` for a literal `$`. Check whether logs from 1.32.x and earlier contain a secret, and rotate it if they do.

## Upgrading from 1.32.0 or earlier

**OpenAPI / Swagger servers now send query parameters in the form the spec defines.** In 1.32.0 and earlier, a query object was sent in Go notation as `filter=map[status:open]`, an array as `ids=[1 2]`, and a large integer in exponent notation such as `1e+06`. Manifold now follows `style` / `explode` in OpenAPI 3.x (`filter[status]=open`, `ids=1&ids=2`, and so on) and `collectionFormat` in Swagger 2.x, and sends integers as `1234567` (see [Parameter names and request bodies](openapi.md#parameter-names-and-request-bodies)).

- Large integers in path parameters and in forms (`multipart/form-data` and `application/x-www-form-urlencoded` in OpenAPI 3.x, `in: formData` in Swagger 2.x, including the items of a `collectionFormat: multi` array) are also sent as `1234567` instead of in exponent notation.
- Integers beyond 2^53 were rounded before (`1234567890123456789` arrived as `1234567890123456800`). They are now sent as written in query, path, forms and JSON bodies.
- If you interpret the broken form upstream (in a proxy or in the API) to compensate, make it accept both the old and the new form before upgrading. Remove the handling of the old form only after every pod is upgraded and you no longer plan to roll back.
- When a query name built from an object's properties (`status` for a `form` object with `explode: true`, `filter[status]` for `deepObject`) collides with a query written in the spec's path or with another query parameter of the same operation, the call now fails without sending the request.
- No config change and no persisted data change. **Rolling update**: pods still on 1.32.0 or earlier keep sending the old form. **Rolling back** returns to the old form.

## Upgrading from 1.30.x or earlier

**`oauth2` now sends the caller's token only to the configured host.** In 1.30.x and earlier, an `oauth2` server (MCP `http`, OpenAPI, prompts) attached `Authorization: Bearer <caller's token>` to every request, including a redirect to another host. It now attaches the token only to the host of the server's configured URL (`url` / `baseURL`), and removes `Authorization` from requests to other hosts, as `forwardCallerToken` already did. A plain `http://` hop to a host configured with `https://` also gets no token. Also, the full `/mcp/list?tools=true` now reports `tokenExchange` servers as `authRequired: true`, because they need the caller's token.

- A setup that relies on the token reaching a different host (for example an upstream that redirects to a separate API host) stops working. Put the real host in the configured URL.
- A2A agents are unchanged (the token is still attached without checking the host).
- No config change and no persisted data change. **Rolling update**: pods still on 1.30.x keep sending the token to every host. **Rolling back** returns to the old behavior.

## Upgrading from 1.29.x or earlier

**`callTimeout` now applies to OpenAPI / Swagger servers.** In 1.29.x and earlier, the HTTP request that a `tools/call` sends to the upstream API was cut off after a fixed `10s`, and `callTimeout` was accepted but ignored there. It now uses `callTimeout`. The default when unset stays `10s`, so configs without `callTimeout` behave as before. Set `callTimeout` to let slow upstream APIs finish, or take it from an environment variable with `callTimeout: ${CRM_CALL_TIMEOUT:-10s}`. Fetching the spec (including `specRefresh`) has its own timeout and is not affected.

- If an OpenAPI server already has `callTimeout` set, that value now takes effect in place of `10s`. Check it before upgrading.
- **Rolling update and rollback**: older versions accept `callTimeout` on OpenAPI servers and ignore it, so no config change is needed. Pods on 1.29.x or earlier keep the `10s` limit, so during a rolling update the limit differs from pod to pod, and after a rollback it returns to `10s`.
- When you raise `callTimeout`, an Ingress or load balancer in front of the gateway with a shorter timeout cuts the call first, and graceful shutdown cuts calls still running after `shutdown.timeout` (default `30s`). Raise those too if you rely on long calls.

**On an OpenAPI / Swagger server, a 4xx / 5xx answer from the upstream API is now an error result.** In 1.29.x and earlier, `tools/call` returned the upstream error body as a normal result (`isError` was not set), so the call looked successful. From the next release, it returns `isError: true` (see [Upstream errors](openapi.md#upstream-errors-4xx--5xx)). What changes:

- A client that looks at `isError` now sees these calls as failures and may retry or stop.
- The audit log `outcome` changes from `success` to `tool_error`, and the tool metrics count these calls as errors, so error rates and alerts that use them go up.
- `structuredContent` is no longer set on these results.
- The first text item is a new line such as `HTTP 404 Not Found`, followed by the upstream body. A client that parsed the first text item as JSON must skip that line or read `_meta["manifold.httpStatus"]` instead.
- Other tool failures (for example a network error while calling the upstream API) are also returned as `isError` results now, not as protocol errors.

No config change is needed, and no persisted data (Redis / SQLite) changes. **During a rolling update**, pods still on 1.29.x answer as before, so the same upstream error can look different depending on the pod that served it. **Rolling back** needs no config change; the behavior simply returns to the old one.

If one Manifold relays another as an MCP backend and the relaying one has `toolMetrics` enabled, update the relaying gateway first (and roll it back last). A relaying gateway on 1.29.x or earlier does not know `_meta["manifold.httpStatus"]`, so for an upstream error returned by a newer backend it records the error text, including the start of the upstream body (up to 1024 bytes), in the event's `ErrorMessage`. Events already sent are not removed by a later update.

## Upgrading from 1.28.x or earlier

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
