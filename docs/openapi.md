# OpenAPI / Swagger backends

[← Documentation](../README.md#documentation) · [日本語](openapi_ja.md)

Manifold generates MCP tools from an OpenAPI 3.x / Swagger 2.x spec and turns each tool call into a request to the REST API.

## Connecting to an OpenAPI / Swagger backend

```yaml
gateway:
  port: 9999
  encryptKey: ${ENCRYPT_KEY}

mcpServers:
  my-api:
    description: Sample REST API
    spec: https://example.com/api/openapi.json
    baseURL: https://example.com
```

`spec` is a file path, a URL, or a [`configmap://` reference](#spec-from-a-configmap). `baseURL` defaults to the first `servers` entry of the spec. In Swagger 2.x it is built from `host` and `basePath`. Without `host`, it is the directory the spec is in (`https://example.com/docs` for `https://example.com/docs/swagger.json`); `basePath` is not used then, and a warning is logged if it would give a different URL. When the spec URL does not end in `.json`, `.yaml` or `.yml`, it is the host the spec was fetched from plus `basePath` (with `https://`, even for a spec fetched over `http://`, when `schemes` lists only `https`). Set `baseURL` in the following cases, where the URL cannot be determined: the spec has neither `host` nor `basePath` and its URL does not end in `.json` or the like; a spec without `host` is read from a file or `configmap://`; or a spec whose `schemes` lists only `https` is fetched from an `http://` URL that has an explicit port and does not end in `.json` or the like. Every field is listed under [`mcpServers.<name>`](configuration.md#mcpserversname).

When an OpenAPI 3 spec references another document through `$ref`, Manifold fetches that document too. What it may fetch depends on where `spec` comes from:

| Where `spec` comes from | `$ref` targets it may reference |
| ---- | ---- |
| A file path, `configmap://` | Local files and `http(s)` URLs. A document fetched over `http(s)` cannot itself reference a local file |
| An `http(s)` URL | `http(s)` URLs only. A spec that references a local file (`file://`, an absolute path) fails to load |

When a spec fetched over `http(s)` references another origin (a URL whose scheme, host, or port differs), loopback and link-local addresses (including cloud metadata endpoints) are never fetched. Private addresses are fetched only when `SKIP_SECURE_CLIENT` is true. The same applies when a same-origin `$ref` redirects to another origin. When `spec` is a file or `configmap://`, the same limit applies to the `http(s)` documents it references, except for origins that the `spec` or a local document references directly.

To see which tools a spec produces before starting the gateway, or to start from a committed file instead of fetching the spec, see [Static tool catalog](openapi-cli.md). For authenticating to the API, see [Authentication](authentication.md).

## How operations become tools

Each operation becomes one MCP tool. The tool name is the lowercased `operationId` (`getPetById` → `getpetbyid`). An operation without an `operationId` gets a name of the form `<method>_<path>` (for example `get__pets_{id}`).

If two operations get the same tool name (for example their `operationId`s differ only in case), only the first one in path order, then method order, becomes a tool, and the gateway logs a warning that names both. To serve both, or the other one, give them different `operationId`s in the spec. Listing the `operationId` you do not need in `tools.exclude` also serves the other one, but only when it differs from the tool name (it has an uppercase letter, for example): an entry equal to the tool name excludes both.

File arguments and binary responses are covered in [File inputs and binary responses](files.md).

### Parameter names and request bodies

- **Names containing `[` or `]`**: MCP input schema property names cannot contain `[` or `]` (a name that does not match `^[a-zA-Z0-9_.-]{1,64}$` can make a client reject the whole tool list), so parameter names and request body property names are exposed with `[` replaced by `_` and `]` removed (`ids[]` → `ids_`, `filter[status]` → `filter_status`). The original name is restored when the request is sent upstream. If two names of one operation convert to the same name (`filter[status]` next to `filter_status`), they collapse into a single property and only one of the original names is sent upstream. This applies to both OpenAPI 3.x and Swagger 2.x: path / query / form parameters and JSON body properties, including nested objects.
- **Parameters written on a path**: `parameters` written on a path apply to every operation of that path. When an operation defines a parameter with the same `name` and `in`, the operation's definition is used.
- **Header and cookie parameters** (`in: header` / `in: cookie`) are sent as request headers and cookies. They never replace a header or cookie set in `headers`, or the credentials the gateway adds. `Accept`, `Accept-Encoding`, `Content-Type`, `Authorization`, and headers that control the connection, such as `Host`, are not sent even if the spec lists them as parameters, and do not appear as tool arguments. A cookie value with characters that are not allowed in a cookie, such as `;`, is an error. They are not sent on a redirect to another host.
- **Request bodies on GET / DELETE**: when the spec defines a request body (`requestBody` in OpenAPI 3.x, `in: body` / `in: formData` in Swagger 2.x), it appears in the input schema regardless of the method and is sent when the caller passes a value. On GET / DELETE, no body and no `Content-Type` are sent when no value is passed.
- **Content type of the request body (OpenAPI 3.x)**: the first one the spec has of `application/json`, `application/x-www-form-urlencoded`, and `multipart/form-data` is used. One without a schema is skipped when another of them has one. When it has none of the three, one with a parameter (`application/json; charset=utf-8`) or a `+json` one (`application/vnd.api+json`) is used. JSON is sent with the `Content-Type` written in the spec. Forms are sent without parameters such as `charset` (`multipart/form-data` gets its boundary). `*/*` or `application/*` alone is sent as JSON. When several match, the first one by name is used. The following bodies are not supported (they do not appear as tool arguments): only XML or plain text, a `+json` one whose top level is an array (such as `application/json-patch+json`), and, among bodies that match none of the three exactly, those without a schema and those with an argument name (`body` for JSON, each field for a form) that collides with a parameter of the operation. For `in: body` in Swagger 2.x, a `+json` type in `consumes` becomes the `Content-Type` when `consumes` has no `application/json` (the first one by name when there are several, except `application/json-patch+json`, whose body is an array).
- **Query parameter objects and arrays** are sent according to `style` / `explode` in OpenAPI 3.x and `collectionFormat` in Swagger 2.x. For example, a `style: deepObject` value `filter: {status: "open"}` is sent as `filter[status]=open`, and a `style: form` array `[1, 2]` as `ids=1&ids=2` (`explode: true`, the default) or `ids=1,2` (`explode: false`). A `style: form` object with `explode: true` uses its property names as the query names (`status=open`). When a query name built from an object's properties (`status` for `form`, `filter[status]` for `deepObject`) collides with a query written in the spec's path or with another query parameter of the same operation, the request is not sent and an error is returned (it contains only names, never a value).
- **Swagger 2.x `in: formData` arrays** are sent according to `collectionFormat`: the default `csv` joins values as `a,b`, `ssv` with a space, `tsv` with a tab, `pipes` with `|`, and `multi` repeats the field once per element.

### Upstream errors (4xx / 5xx)

When the upstream API answers with HTTP 400 or above, the `tools/call` result has `isError: true`, so clients, the audit log (`outcome: tool_error`) and the tool metrics count the call as a failure.

- **Content**: the first text item is one line with the status, such as `HTTP 404 Not Found` (only the number when the status has no standard text). The upstream body follows as text, so the reason can be read; an empty body is replaced by the status text. Two kinds of body are replaced by a line with the declared type and size, such as `(response body omitted: 512 bytes, image/png)`: an `image/*`, `audio/*` or `video/*` body (also when it is valid UTF-8, such as SVG, so that it does not bypass the guardrail's file limits and checks as text), and a body that is not valid UTF-8. When the type is `application/octet-stream` or missing, the media type is detected from the body, as for a normal response.
- **`_meta`**: the status code is also in `_meta["manifold.httpStatus"]` as a number (`404`), for clients that want it without parsing the text.
- **No `structuredContent`**: it is never set on an error, even when the body is a JSON object. The error body does not follow the tool's output schema.
- **No `tools.resultFilter`**: the [result filter](result-filter.md) does not apply to an error result, so the full body is returned.
- An error body is never converted to image or audio content or uploaded to media storage. Binary fields in it are not replaced by media URLs, and it is not base64-encoded.
- Only the status goes to the trace span and the tool-call event (the metrics record); the upstream body does not. The event is recognized by `_meta["manifold.httpStatus"]`, so this also holds on a gateway that relays another Manifold as an MCP backend.

### Very large specs

Building a tool's input schema expands every schema it references, nested objects included. A spec that references the same large definition from many properties can make that expansion explode, so Manifold stops after 10,000 schemas per property (and per request body field summary). Past the limit, the remaining schemas are shown in a shallow form without their nested properties, and the client sees less detail. Manifold still sends the call and passes those values on as they are, with one exception: a `format: binary` field nested inside the omitted part is not recognized as a file, so it is sent as an ordinary value (for example a `field[file][text]` form field instead of a file part), and an upstream API that expects a file there rejects the call. A binary field that is itself beyond the limit is still handled as a file. Searching a response for [binary fields](files.md#binary-fields-inside-a-json-response) stops the same way after 10,000 locations per operation.

When this happens, Manifold logs a `WARN` per tool (with `server`, `tool` and `operation`) when it registers the tools at startup, and again whenever a [spec refresh](#refreshing-the-spec-periodically-gatewayspecrefresh) replaces them with a changed spec. Large Kubernetes-style specs such as Argo Workflows or Argo CD can hit the limit. The limit is counted per property and per operation, so excluding other operations does not help and it cannot be changed; if a tool you need is affected, simplify the schemas it references in the spec.

### Tool annotations

Each OpenAPI / Swagger tool carries MCP [tool annotations](https://modelcontextprotocol.io/specification/2025-06-18/server/tools#tool-annotations) derived from its HTTP method:

| Method | Kind | `readOnlyHint` | `destructiveHint` | `idempotentHint` |
|---|---|---|---|---|
| `GET` / `HEAD` / `OPTIONS` / `TRACE` | `readOnly` | `true` | `false` | `true` |
| `POST` / `PUT` / `PATCH` (and others) | `write` | `false` | `false` | `false` |
| `DELETE` | `destructive` | `false` | `true` | `false` |

An operation can override them with the `x-mcp.annotations` extension. `kind` replaces the method-derived preset, and the individual hints (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`) and `title` override it on top:

```yaml
paths:
  /pets/search:
    post:
      operationId: searchPets
      x-mcp:
        annotations:
          kind: readOnly # readOnly | write | destructive
  /pets/{petId}:
    put:
      operationId: replacePet
      x-mcp:
        annotations:
          kind: destructive
          idempotentHint: true
          title: Replace a pet
```

An unknown `kind` or key, or a value of the wrong type, makes the whole `x-mcp.annotations` of that operation ignored with a warning log naming the operation; the tool keeps its method-derived annotations.

### Overriding an operation's summary and description (`tools.operationOverrides`)

When the spec's wording does not help an agent pick the right tool, and editing the spec is not an option, `tools.operationOverrides` replaces the `summary` and/or `description` of individual operations, matched by `operationId`. It works with a live `spec` as is: no `tools.file` is needed.

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverrides:
        - operationId: getPetById
          summary: Look up a single pet by its numeric ID.
        - operationId: findPetsByStatus
          summary: ""               # clear the spec's summary so the description below is used
          description: |
            Search pets by adoption status.
            Use status=available to list pets that can be adopted.
```

- **Matching**: `operationId` is matched exactly and case-sensitively against the spec (`getPetById`, not the tool name `getpetbyid`). An operation without an `operationId` is matched by the `<method>_<path>` id its tool name is derived from (e.g. `get__pets_{id}`). An entry that matches no operation in the spec is ignored with a warning log naming it, so a typo or an operation removed upstream shows up in the logs. To fail CI on such an entry instead, run [`manifold openapi validate`](openapi-cli.md#validating-the-config-in-ci-openapi-validate), which also suggests the right casing. Once the gateway is running, the gauge `manifold.openapi.operation_overrides.unmatched` (attribute `server`; `manifold_openapi_operation_overrides_unmatched` on Prometheus) holds the number of such entries for the catalog each server currently serves. It is updated at startup and whenever a [`specRefresh`](#refreshing-the-spec-periodically-gatewayspecrefresh) adopts a new spec, so alerting on a value above `0` catches an operation removed upstream after deployment. Servers without `operationOverrides` do not report it.
- **Values**: an omitted field keeps the spec's value; an empty string (`""`) clears it. Each entry must set `summary` or `description` (or both), and each `operationId` may appear only once.
- **Tool description**: the MCP tool description is the `summary` when there is one, otherwise the `description`, otherwise `METHOD /path` — after the overrides are applied. Overriding only `description` therefore does not change the tool description when the operation has a `summary`; set `summary: ""` as above to have the description used.
- **Where it shows**: the overrides are applied while the catalog is built, as if the spec said so: in `tools/list`, in the `summary` / `description` of [`/mcp/list?tools=true`](authorization.md#tool-catalog-for-policy-authoring), in `manifold openapi tools` and in a generated `tools.file`. They are re-applied after every [`specRefresh`](#refreshing-the-spec-periodically-gatewayspecrefresh). Breaking-change detection (`openapi diff`, `specRefresh`) looks at the spec itself and is not affected.
- **With `tools.file`**: the overrides are written into the file's `tools` section by `manifold openapi generate` and re-applied when the gateway rebuilds the catalog from it, so changing them makes the file stale: regenerate it (see [The generated file](openapi-cli.md#the-generated-file-toolsfile)).
- **With `tools.overrides`**: [`tools.overrides`](tool-selection.md) works on the tool rather than the operation, is keyed by the tool name and is applied when the tool list is served, after `operationOverrides`. When both set a description for the same tool, `tools.overrides` wins.
- Only OpenAPI-mode servers (`spec` or `tools.file`) accept `operationOverrides` / `operationOverridesFile`; on any other server they are a configuration error.

#### Keeping the overrides in a separate file (`tools.operationOverridesFile`)

A long list of overrides can make the config outgrow a single Kubernetes ConfigMap: a ConfigMap holds at most 1 MiB, and client-side `kubectl apply` already fails at 256 KiB because it copies the whole object into the `kubectl.kubernetes.io/last-applied-configuration` annotation. `tools.operationOverridesFile` names a separate YAML or JSON file with the same entries, so the overrides can live in their own ConfigMap:

```yaml
# config.yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      operationOverridesFile: /etc/manifold/overrides/petstore.yaml
```

```yaml
# /etc/manifold/overrides/petstore.yaml
operationOverrides:
  - operationId: getPetById
    summary: Look up a single pet by its numeric ID.
  - operationId: findPetsByStatus
    summary: ""
    description: Search pets by adoption status.
```

```yaml
# Mount the ConfigMap next to the config
volumes:
  - name: overrides
    configMap:
      name: manifold-operation-overrides   # data: { petstore.yaml: ... }
containers:
  - name: manifold
    volumeMounts:
      - name: overrides
        mountPath: /etc/manifold/overrides
        readOnly: true
```

- The file is read once when the config is loaded, so a change takes effect on the next restart, like any other config change. A missing or invalid file, an unknown key in it, or a second YAML document (`---`) fails startup with an error naming the server and the file. The path is used as written (a relative path is resolved against the working directory, as for `tools.file`), and `${VAR}` is not expanded inside the file.
- The entries follow the rules above. The file's entries are added after the inline `operationOverrides`, and an `operationId` may appear only once across both. A server may use either or both.
- Like the inline list, changing the file makes a `tools.file` stale when a tool description changes, and `manifold openapi generate` reads the file as well.

## Skills over MCP (`x-mcp.skills`)

The `description` of a tool is a poor place for "how to combine these tools". An OpenAPI spec can instead declare [Agent Skills](https://agentskills.io/) at the document root under `x-mcp.skills`, and Manifold serves them with the MCP [Skills extension](https://modelcontextprotocol.io/seps/2640-skills-extension) (SEP-2640, `io.modelcontextprotocol/skills`). A skill is served as a resource, not as a tool, so `tools/list` does not grow.

```yaml
openapi: 3.1.0
info: { title: Petstore, version: 1.0.0 }
x-mcp:
  skills:
    - name: adopt-pet                # lowercase letters, digits and single hyphens, 1-64 characters
      description: Find a pet and order it   # 1-1024 characters
      instructions: |                # the body of SKILL.md; a string or { $ref: ./SKILL.md }
        1. {{tool "findPetsByStatus"}} to look for available pets
        2. {{tool "getPetById"}} to check the details
        3. {{tool "placeOrder"}} to order
      files:                         # optional supporting files: path -> { $ref }
        references/status.md: { $ref: ./skills/adopt-pet/status.md }
      frontmatter:                   # optional extra frontmatter fields (license, metadata, ...)
        license: Apache-2.0
```

- **Tool references**: write `{{tool "<operationId>"}}` in `instructions`. It is rendered to the name the tool is finally exposed under, after `tools.overrides`. The body is a Go [`text/template`](https://pkg.go.dev/text/template); write `{{"{{"}}` for a literal `{{`. Referencing an `operationId` that does not exist, or one that `tools.exclude` or `tools.include` keeps out of the catalog, is an error at `manifold openapi generate` and at startup.
- **`$ref`** is resolved relative to the spec's location: a relative path for a file spec, a URL resolved against the spec URL for an http(s) spec, or an absolute http(s) URL. A `configmap://` spec has no location to resolve a relative `$ref` against, so it can only use absolute http(s) URLs (or inline the instructions). Each `$ref` is read up to the remaining 16 MiB budget of the skill, never in full first. A `$ref` that resolves to the spec's own origin (scheme, host and port), whether written as a relative or an absolute URL, is fetched like the spec itself (and may only redirect within that origin). Any other http(s) `$ref` (a different origin, or an http(s) URL in a file spec) is fetched with a strict client that never connects to private, loopback or link-local addresses, even with `SKIP_SECURE_CLIENT=true`, because the spec's author, not the operator, chose that URL.
- **Validation** (at generate and at startup): the `name` rules of the Agent Skills specification, a non-empty `description` of at most 1024 characters, file paths that are clean relative paths (`SKILL.md` is reserved), `name` / `description` not repeated in `frontmatter`, and the SEP-2640 limits of 512 files and 16 MiB in total per skill (`SKILL.md` included). An invalid declaration stops startup, even without `tools.file`.
- **What is served**: `SKILL.md` is assembled from `name`, `description`, `frontmatter` and the rendered `instructions`. Each file is a resource at `skill://<server name>/<skill name>/<path>` (`.../SKILL.md` for the skill itself) and is read with `resources/read`. `skills/list` and `skills/get` return each skill's frontmatter and the `sha256` digest and size of every file, as an array (so a host can verify and cache them). The gateway declares `capabilities.extensions["io.modelcontextprotocol/skills"]` and `resources` only while a server serves at least one skill; a server whose spec has no `x-mcp.skills` is unchanged. `resources/directory/read` is not implemented.
- **Generated file**: `manifold openapi generate` resolves the `$ref`s and writes a `skills` section into `tools.file` (the instructions template, the contents of the files, and the digest and size of each rendered file). The gateway then needs neither the spec nor the `$ref` targets at startup. The digests are checked at startup: if `tools.overrides`, `tools.include` or `tools.exclude` changed the rendered tool names, or the file was edited, startup fails with `generated skills are stale ... (run "manifold openapi generate")`. `manifold openapi generate --check` reports an added, removed or changed skill as drift, including a change only to a `$ref`'d file, and `manifold openapi diff` lists them as informational lines (they never affect `--fail-on`, since skills are not part of the API).
- **Without `tools.file`**, the skills are read from the live spec, and `specRefresh` picks up a change to the spec or to a `$ref`'d file. If fetching a remote `$ref` fails (a transient error), startup is not stopped: the server's tools are registered as usual, the skills are not served, and a warning is logged (without the `$ref`'s query string). Only `specRefresh` retries (it is disabled by default): with it disabled, the skills stay unavailable until the gateway restarts, and the warning says so; with it enabled, the next refresh retries. A refresh whose skill `$ref` fetch fails is discarded as a whole, like a failed spec fetch: neither the tools nor the skills are replaced (so the skills never refer to a tool that was renamed or removed), and the next refresh retries. Declaration, name, `operationId`, limit and rendering errors, and a missing local `$ref` file, still stop startup.
- **MCP backends**: passing through the skills of an upstream MCP server is described in [MCP backends](mcp-backends.md#skills-over-mcp-skill).
- With [`authz`](authorization.md) enabled, `skills/list`, `skills/get` and `resources/*` decide skills under the name `resource:skill://<server name>/...`. To allow them, grant a rule such as `<server name>/resource:skill://**` (with a glob that uses `/` as its delimiter, `*` cannot cross the `/` in a URI, so use `**`; see [Authorization](authorization.md)). Without `authz`, the endpoint's authentication applies.

## Prompts for an OpenAPI backend (`prompts`)

An OpenAPI spec has no way to describe MCP prompts, so an OpenAPI-mode server can serve them from a separate prompts document, kept apart from `spec`. Set exactly one source under `mcpServers.<name>.prompts`:

- **`url`**: the document is fetched from this absolute http(s) URL on every `prompts/list` and `prompts/get`, so the backend can change its prompts without a gateway release. The request carries the same authentication as tool calls (`authValue` / `oauth2` / `tokenExchange`) and `headers`. A fetch that fails, or that takes longer than `callTimeout` (default `10s`), returns an error to the caller.
- **`file`**: the document is read at startup (an unreadable or invalid file fails startup) and re-read whenever it changes. The directory is watched, so a Kubernetes ConfigMap mounted as a volume, which is updated by swapping its `..data` symlink, is picked up without a restart. A change to an invalid document is logged and the previous prompts keep being served.

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    prompts:
      file: /etc/manifold/prompts/petstore.yaml   # or url: https://petstore.example.com/mcp-prompts.yaml
```

The document is YAML or JSON, at most 1 MiB:

```yaml
prompts:
  - name: summarize_pet
    title: Summarize a pet            # optional
    description: Summarize a pet's profile
    arguments:
      - name: petId
        description: ID of the pet
        required: true
      - name: tone
    messages:                         # role is user or assistant
      - role: user
        content: "Summarize the pet {{.petId}}.{{if .tone}} Tone: {{.tone}}.{{end}}"
```

`content` is a Go [`text/template`](https://pkg.go.dev/text/template) that refers to the arguments by name (`{{index . "pet-id"}}` for names that contain `-`). A missing required argument is rejected with an invalid-params error, and an omitted optional argument expands to an empty string. Rendered messages that exceed 4 MiB in total are an error. A document from `url` cannot use `range`, `template`, or `block`, or the functions `print`, `printf`, `println`, `html`, `js`, `urlquery`, and `call`, because they would let one `prompts/get` use up the CPU or memory. `authz` applies to these prompts with the same decisions as tools (see [Decision contract](authorization.md#decision-contract)); `tools.include` / `exclude` / `overrides` do not.

## Refreshing the spec periodically (`gateway.specRefresh`)

Periodically re-fetches the specs of OpenAPI mode servers (`mcpServers.<name>.spec`) and updates the MCP tool definitions without restarting Manifold. Added tools are registered and removed tools are unregistered; a client gets the updated list the next time it calls `tools/list`. Manifold serves MCP over stateless HTTP, so it cannot push `notifications/tools/list_changed` to clients: a client that keeps its tool list until it receives that notification sees the change only after it reconnects.

```yaml
gateway:
  specRefresh:
    interval: 5m
```

Changes are detected by hashing the fetched spec document, so a change made only in an externally `$ref`-ed document leaves the hash unchanged and is not picked up. When a fetch or parse fails, the existing tool definitions are kept and the next interval retries.

For a server without `baseURL`, the spec's `servers` (`host` in Swagger 2.0) decides where the API is called. The operator's API key and the caller's token are sent there too, so a refreshed spec that moves the API to another host (including another port, or `https` to `http`) is not adopted. The previous spec and tools keep being served, an `ERROR` is logged, and `manifold.openapi.spec_refresh.rejected` (attributes `server`, `reason` = `base_url_changed`) is incremented. If the move is legitimate, set `baseURL` or restart the gateway. The spec fetched at startup is not checked this way, so setting `baseURL` is recommended when the spec comes from somewhere other than the API (a warning is logged at startup when a fixed credential is configured without it).

### Breaking changes during refresh

When a refresh fetches a spec that differs from the one currently served, Manifold diffs the two with the same [oasdiff](https://github.com/oasdiff/oasdiff) checks as [`openapi diff`](openapi-cli.md#breaking-change-detection-openapi-diff) before swapping the tools:

- **Logs**: a summary line with the server name and the number of `error` / `warning` / `info` changes — at `WARN` level if any change is breaking (`error` or `warning`), `INFO` otherwise — plus one `WARN` line per breaking change with its `level`, `id`, `operation`, affected `tool` and `message`.
- **Metrics**: the OpenTelemetry counter `manifold.openapi.spec_refresh.changes` (attributes `server`, `level` = `error` / `warning` / `info`) is incremented once per detected change.
- **Rejection**: with `rejectOn` set (`gateway.specRefresh.rejectOn`, or per server `mcpServers.<name>.specRefreshRejectOn`), a refreshed spec whose most severe change is at or above that level is not adopted. The previous spec and tools keep being served, an `ERROR` log lists the changes that caused the rejection, and `manifold.openapi.spec_refresh.rejected` (attributes `server`, `level` = the most severe change level) is incremented.

```yaml
gateway:
  specRefresh:
    interval: 5m
    rejectOn: ERR   # keep the current tools if upstream introduces an error-level breaking change
```

A rejection lasts until upstream publishes a spec that passes the check against the spec still being served; re-fetching the same rejected spec is not re-diffed, logged or counted again. Restarting the gateway (including a config reload that restarts it) adopts whatever spec is fetched at boot, without any check. Detection is best-effort: if the diff itself fails, a warning is logged and the new spec is adopted as before. It is skipped when there is nothing to compare against — the first successful fetch after the spec failed at startup, or a Swagger 2.x spec.

## `spec` from a ConfigMap

`spec: configmap://<namespace>/<name>/<key>` reads the spec from `data[<key>]` of a Kubernetes ConfigMap, fetched through the in-cluster Kubernetes API (`client-go`, in-cluster config — no separate kubeconfig setting). The gateway's ServiceAccount needs `get` RBAC permission on that ConfigMap:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  namespace: my-namespace
  name: manifold-spec-reader
rules:
  - apiGroups: [""]
    resources: ["configmaps"]
    resourceNames: ["my-specs"]
    verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  namespace: my-namespace
  name: manifold-spec-reader
subjects:
  - kind: ServiceAccount
    name: manifold
roleRef:
  kind: Role
  name: manifold-spec-reader
  apiGroup: rbac.authorization.k8s.io
```

## When the spec cannot be loaded at startup

If fetching or parsing `spec` fails at startup — whether it's a file, URL, or `configmap://` reference — the affected server still starts, with zero tools and a warning log naming the server and the error, instead of failing the whole gateway. When the server's effective refresh interval is greater than `0` (`specRefreshInterval`, falling back to `gateway.specRefresh.interval`), the gateway keeps retrying on that schedule, and the tools appear once the spec becomes fetchable. The server advertises the `tools` capability even while it has no tools, so a client that connected in the meantime still knows the server serves tools and gets them from its next `tools/list` call once they appear (no `notifications/tools/list_changed` is sent; see [Refreshing the spec periodically](#refreshing-the-spec-periodically-gatewayspecrefresh)). When it is unset or `0`, nothing is retried: restart the gateway once the spec is available.

This does not apply to `tools.file`: a stale or unreadable generated tools file still fails startup (see [The generated file](openapi-cli.md#the-generated-file-toolsfile)).
