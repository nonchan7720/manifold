# Static tool catalog (`manifold openapi`)

[← Documentation](../README.md#documentation) · [日本語](openapi-cli_ja.md)

For OpenAPI-mode servers (`spec` and/or `tools.file` configured), `manifold openapi` shows what the gateway would register, and can write it to a file the gateway starts from — without ever fetching the spec at boot.

## Commands

```bash
# Print the tools every OpenAPI-mode server would register (no gateway started)
manifold openapi tools -c config

# One server, with the full inputSchema
manifold openapi tools -c config --server petstore --json

# Write the generated tools file for every server that has tools.file configured
# (errors for a server that has no spec configured)
manifold openapi generate -c config

# CI: fail if the committed file doesn't match the live spec, without writing anything
manifold openapi generate -c config --check

# Show breaking changes between the committed file and the live spec (oasdiff)
manifold openapi diff -c config

# CI: fail on config problems the gateway would only log, such as a
# tools.operationOverrides entry that matches no operation
manifold openapi validate -c config

# Check that a single OpenAPI / Swagger file loads (no config file needed)
manifold openapi dry-run ./specs/petstore.openapi.yaml
```

`openapi tools` output:

```text
SERVER    TOOL          OPERATION          DESCRIPTION
petstore  addpet        POST /pet          Add a new pet to the store.
petstore  getpetbyid    GET /pet/{petId}   Find pet by ID.
```

## The generated file (`tools.file`)

`mcpServers.<name>.tools.file` points at a generated tools file written by `manifold openapi generate`. When it is set, the gateway does not fetch `spec` at startup or during `specRefresh` — it loads the tools and the (already-resolved) spec straight from the file, with no network access.

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json   # optional here — needed only for generate/--check/--from-spec
    baseURL: https://petstore3.swagger.io/api/v3
    tools:
      file: ./generated/petstore.yaml
```

The file is YAML, with a diffable `tools` section followed by the resolved spec:

```yaml
version: 1
generatedBy: manifold 1.12.0
source:
  spec: https://petstore3.swagger.io/api/v3/openapi.json
  sha256: "..."
  fetchedAt: "2026-09-04T00:00:00Z"
format: openapi3
tools:
  - name: getpetbyid
    operation: GET /pet/{petId}
    description: Find pet by ID.
    binaryResponse: false
    inputSchema: { ... }
spec: { ... }   # openapi3 document, external $refs internalized
```

The rules for `tools.file`:

- **`baseURL` and `spec`**: `baseURL` is still required. `spec` is optional when `tools.file` is set — the gateway never reads it, but `manifold openapi generate` (and `--check`) need it to rebuild the file, so keep it in the config if you use those commands.
- **`manifold openapi tools`**: reads the generated file when `tools.file` is set. `--from-spec` reads the live spec instead, and errors if `spec` isn't configured.
- **Verification at startup**: Manifold rebuilds the tool catalog from the spec embedded in the file and compares it against the file's `tools` section. If they don't match (the file is out of date relative to its own embedded spec, or was hand-edited), startup fails, e.g. `server "petstore": generated tools are stale: tool "addpet" description differs (run "manifold openapi generate")`. A file written by an older release that differs only in what that release did not support (`tools.exclude` before 1.25.0, and path-level `parameters`, request bodies such as `application/vnd.api+json`, and header parameters that are never sent up to 1.32.x) is accepted with a warning, and the current definitions are served.
- **`tools.exclude`**: applied when the file is generated and again when the gateway rebuilds the catalog from it, so changing it also makes the file stale — regenerate after editing the list (see [Choosing which tools to expose](tool-selection.md)).
- **`tools.operationOverrides`**: likewise applied when the file is generated and when the gateway rebuilds the catalog from it, so changing an override that alters a tool's description makes the file stale — regenerate after editing (see [Overriding an operation's summary and description](openapi.md#overriding-an-operations-summary-and-description-toolsoperationoverrides)).
- **No spec refresh**: `tools.file` and a positive `specRefreshInterval` are mutually exclusive, and a server with `tools.file` is excluded from `gateway.specRefresh` — there is no live spec to refresh from.
- **Local path only**: `tools.file` must be a local path; a URL is rejected.
- **Swagger 2.x**: Both OpenAPI 3.x and Swagger 2.x specs are supported. A Swagger 2.x spec is embedded as-is (`format: swagger2`), not converted to OpenAPI 3.x, and the gateway rebuilds the tools from it the same way it does from `spec`, so they are identical to the tools served without `tools.file`. As when reading `spec` directly, a Swagger 2.x `$ref` is resolved only within the document (`#/definitions/...`, `#/parameters/...`). A `format: swagger2` file needs 1.26.0 or later (see [Upgrading from 1.25.x or earlier](upgrading.md#upgrading-from-125x-or-earlier)).
- **`x-mcp.skills`**: adds a `skills` section to the file (see [Skills over MCP](openapi.md#skills-over-mcp-x-mcpskills)). `version` stays `1`.
- **Review before committing**: The generated file embeds the full resolved spec, including any internal hostnames or example values it contains. Review it before committing to a public repository.

## Recommended workflow

1. Add `tools.file` to the server's config (see [The generated file](#the-generated-file-toolsfile)) and run `manifold openapi generate -c config`.
2. Commit the generated file. Its `tools` section makes upstream spec changes reviewable as a normal PR diff.
3. Start the gateway (`manifold gateway -c config`) — it reads the tools from the file, with no network access to `spec` at startup.
4. After the upstream spec changes, re-run `manifold openapi generate -c config` and commit the update. The gateway never reads the live spec when `tools.file` is set. It keeps running with the contents of the committed file, and at startup it only checks the file against itself (the `tools` section against the embedded spec). A forgotten regeneration is therefore not caught at startup; step 5 (`generate --check` in CI) catches it.
5. Add `manifold openapi generate -c config --check` as a CI step, so a PR that changes the upstream spec without regenerating the file fails before merge.

### Checking in CI (`generate --check`)

`--check` only checks servers with `tools.file` configured — a server without one is skipped with a stderr note, and `--server` restricts the check to a single server. For each, it rebuilds the catalog from the live spec and compares it against the committed file. It never writes.

It compares:

- `source.sha256` (the upstream spec's raw bytes)
- the `tools` section
- the embedded `spec` section (the internalized document the gateway actually runs from)

`generatedBy` and `source.fetchedAt` are not compared. It exits non-zero on any difference, including a spec change that leaves the tool list untouched, since the embedded spec also drives runtime request building.

Example GitHub Actions step:

```yaml
- name: Check generated OpenAPI tools files are up to date
  run: manifold openapi generate -c config --check
```

When the embedded spec differs, `--check` also prints an [oasdiff](https://github.com/oasdiff/oasdiff) breaking-change summary for that server, listing each breaking change with the MCP tool it affects (non-breaking changes are only counted; see [`openapi diff`](#breaking-change-detection-openapi-diff) for the full list). Its exit status is unchanged — any drift still fails:

```text
server "petstore": drift detected (generated/petstore.yaml)
  spec changed (sha256 a31896bb… → 3958dc03…)
  embedded spec differs from what the live spec produces
  compatibility: 2 breaking changes (2 errors, 0 warnings), 2 non-breaking
    error    GET /pet/{petId} (getpetbyid)  new-required-request-parameter: added the new required `query` request parameter `verbose`
    error    POST /pet/{petId}/uploadImage (uploadfile)  api-path-removed-without-deprecation: api path removed without deprecation
  + added: listpets (GET /pet)
  - removed: uploadfile (POST /pet/{petId}/uploadImage)
  ~ changed: getpetbyid (inputSchema)
  run "manifold openapi generate" to update
```

## Validating the config in CI (`openapi validate`)

`manifold openapi validate` checks every OpenAPI-mode server in the config without starting the gateway, and exits non-zero when it finds a problem, so a mistake fails the PR that introduces it instead of surfacing as a log line in production. Loading the config already validates it (schema errors, a broken or unknown key in `tools.operationOverridesFile`, an `operationId` listed twice). On top of that, it builds each server's catalog the way the gateway does at startup and reports:

- a spec (or `tools.file`) that cannot be loaded, or a `tools.file` that is stale against the spec embedded in it;
- a base URL that cannot be resolved (no `baseURL` and no absolute `servers` entry in the spec), which the gateway refuses to start with;
- a `tools.operationOverrides` entry that matches no operation in the spec. The gateway only logs a warning for these, so that an operation removed upstream does not stop it or a [spec refresh](openapi.md#refreshing-the-spec-periodically-gatewayspecrefresh). Because `operationId` is case-sensitive, an entry whose `operationId` differs from one in the spec only by case gets a suggestion.

```text
$ manifold openapi validate -c config
other: ok
petstore: 2 problem(s)
  - tools.operationOverrides: operationId "getpetbyid" matches no operation in the spec (did you mean "getPetById"? operationId is case-sensitive)
  - tools.operationOverrides: operationId "deletePet" matches no operation in the spec
error: openapi validate: 1 of 2 server(s) have problems
```

A server with `tools.file` is checked against the spec embedded in that file, which is what the gateway serves; `--from-spec` checks against the live `spec` instead (it needs `spec` to be configured), and `--server` restricts the check to one server. To catch drift between `tools.file` and the live spec, use [`generate --check`](#checking-in-ci-generate---check) as well.

```yaml
- name: Validate the manifold config
  run: manifold openapi validate -c config
```

### When CI cannot reach the spec

`validate` fetches `spec` like the gateway does, so a spec served from an internal URL cannot be checked from a CI runner that has no route to it. Run it where the URL is reachable instead. On Kubernetes, the simplest place is an init container of the gateway's own Pod: it uses the same image (which has no `ENTRYPOINT`, so `command` runs the CLI directly), the same config and the same network as the gateway, and a failure keeps the new Pod from starting, so a rolling update stops while the old Pods keep serving.

```yaml
spec:
  template:
    spec:
      initContainers:
        - name: validate-config
          image: ghcr.io/nonchan7720/manifold:<version>   # the gateway's image
          # -c takes a config name looked up in the working directory, as for the gateway
          workingDir: /etc/manifold
          command: ["manifold", "openapi", "validate", "-c", "config"]
          envFrom:                                        # whatever the config expands with ${VAR}
            - secretRef:
                name: manifold-env
          volumeMounts:                                   # the gateway's config, overrides file, ...
            - name: config
              mountPath: /etc/manifold
              readOnly: true
      containers:
        - name: manifold
          # ...
```

This catches a mistake at deploy time rather than in the PR. To catch it in the PR, give `validate` a spec it can read without that route:

- **`spec` as a local file**: point `spec` at an OpenAPI / Swagger file committed to the repository (for example when the API's spec lives in the same repository, or is copied in alongside the config). `validate` and the gateway then both read the file, with no network access.
- **`tools.file`**: `validate` checks against the spec embedded in the generated file, offline.
- **A self-hosted CI runner** with access to the URL.

None of these can see an operation removed upstream after deployment: for that, alert on the [`manifold.openapi.operation_overrides.unmatched`](openapi.md#overriding-an-operations-summary-and-description-toolsoperationoverrides) gauge.

## Checking a single spec file (`openapi dry-run`)

`manifold openapi dry-run <file>` checks whether one OpenAPI 3.x / Swagger 2.x file can be loaded, without a config file and without starting the gateway. It runs the same steps the gateway runs at startup — parse the spec, resolve `$ref`s, build the MCP tools and register each one on an MCP server — but sends no request to the API.

```bash
manifold openapi dry-run ./specs/petstore.openapi.yaml
```

```text
OK: ./specs/petstore.openapi.yaml
  format:   OpenAPI 3.0.3 (from file name)
  base URL: https://petstore.example.com/v1
  tools:    2

TOOL        OPERATION         DESCRIPTION
addpet      POST /pet         Add a new pet to the store
getpetbyid  GET /pet/{petId}  Find pet by ID
```

- **Format**: a file named `<name>.openapi.yaml` / `.openapi.yml` is loaded as OpenAPI 3.x, and `<name>.swagger.yaml` / `.swagger.yml` as Swagger 2.x. Any other file name (including `.json`) is read as YAML/JSON and its top-level `openapi: 3.x` or `swagger: 2.x` field decides. A file whose name and version field disagree (e.g. `swagger: "2.0"` in `petstore.openapi.yaml`) is an error.
- **Result**: the first line is `OK: <file>` or `NG: <file>`. It exits non-zero when the file cannot be read or parsed, has no supported version field, fails to load as the chosen format (e.g. an unresolvable `$ref`, or Swagger's `swagger: 2.0` written as a number instead of `"2.0"`), or contains a tool the gateway would skip because the MCP SDK rejects its definition (listed under `invalid:`).
- **Warnings**: when no absolute base URL can be derived from the spec (`servers` / `host`), the command still succeeds but warns on stderr that `mcpServers.<name>.baseURL` must be set. A spec with no operations also succeeds with a warning.
- Only a local file is accepted, and config-dependent settings (`baseURL`, `tools.exclude`, authentication) are not applied. To check a configured server, use `manifold openapi tools -c config`.

## Breaking-change detection (`openapi diff`)

`manifold openapi diff` answers "is this upstream spec change safe for my MCP clients?". For every server with `tools.file` configured (others are skipped with a stderr note), it compares the spec embedded in the committed generated file (base) against what the live spec produces now (revision) using [oasdiff](https://github.com/oasdiff/oasdiff)'s backward-compatibility checks, and reports every change with its level — `error` and `warning` are breaking, `info` is not — and the MCP tool whose operation it affects. It never writes.

| Flag        | Default | Description |
| ----------- | ------- | ----------- |
| `--server`  | (all)   | Restrict to a single server |
| `--fail-on` | `ERR`   | Exit non-zero if any change is at or above this level: `ERR`, `WARN` or `INFO`. `""` or `NONE` never fails on changes (load errors still fail) |
| `--format`  | `text`  | `text`, `json` or `markdown` |
| `--by-tool` | `false` | Group the report by MCP tool instead of listing changes flat (see below) |

```bash
# Fail only on errors (default)
manifold openapi diff -c config

# Fail on warnings too, as a Markdown table
manifold openapi diff -c config --fail-on WARN --format markdown

# Report only, never fail on changes
manifold openapi diff -c config --server petstore --format json --fail-on NONE

# Which tool calls break?
manifold openapi diff -c config --by-tool
```

`text` output:

```text
petstore: 2 breaking changes (2 errors, 0 warnings), 2 non-breaking
  error    GET /pet/{petId} (getpetbyid)  new-required-request-parameter: added the new required `query` request parameter `verbose`
  error    POST /pet/{petId}/uploadImage (uploadfile)  api-path-removed-without-deprecation: api path removed without deprecation
  info     -  api-version-not-bumped: a breaking change was detected but the version is still `1.0.0`
  info     GET /pet (listpets)  endpoint-added: endpoint added
```

### Output formats

A server whose spec is unchanged prints `petstore: no API changes`.

- **`json`**: an object keyed by server name, each with `breaking` / `errors` / `warnings` / `infos` counts and a `changes` array of `{level, id, operation, message, tool}`. `operation` and `tool` are omitted for a change outside `paths`, such as `api-version-not-bumped`.
- **`markdown`**: a `### <server>` section with a table per server, suitable for a PR comment or a job summary.

### Grouping by tool (`--by-tool`)

With `--by-tool` the same result is grouped by MCP tool, answering "which tool calls will break". Each affected tool is listed with its status and highest level, most severe first, and its changes indented below; unaffected tools are omitted and counted in the summary line. Changes tied to no tool (components, security, `api-version-not-bumped`, …) go last under `(spec-wide)`:

```text
petstore: 3 of 5 tools affected, 2 breaking changes (2 errors, 0 warnings), 2 non-breaking
  error    changed  getpetbyid (GET /pet/{petId})
    error    new-required-request-parameter: added the new required `query` request parameter `verbose`
  error    removed  uploadfile (POST /pet/{petId}/uploadImage)
    error    api-path-removed-without-deprecation: api path removed without deprecation
  info     added    listpets (GET /pet)
    info     endpoint-added: endpoint added
  (spec-wide)
    info     -  api-version-not-bumped: a breaking change was detected but the version is still `1.0.0`
```

A tool's status also reflects the generated tools themselves (the same comparison `generate --check` prints):

| Status | Meaning |
| ------ | ------- |
| `removed` | The tool is no longer generated, so every client still calling it breaks. It always counts as `error`, even if oasdiff reported nothing for it (e.g. an `operationId` rename) |
| `added` | A new tool |
| `changed` | oasdiff reported a change on its operation, or its generated `inputSchema` changed. When only the `inputSchema` changed and oasdiff reported nothing (e.g. a parameter description edit), the tool is listed at level `none` with a note |

With `--by-tool`, the other formats change as follows:

- **`json`**: `{affected, total, tools: [{name, operation, status, level, note?, changes: [{level, id, message}]}], specWide: [...]}` per server.
- **`markdown`**: a single table per server with `Tool | Operation | Status | Level | Rule | Message` columns, one row per change.

`--fail-on` still compares against the highest level, with a removed tool counted as `error`.

### Running in CI

Run it in CI before regenerating, so a PR that pulls in a breaking upstream change is flagged with exactly which tools break:

```yaml
- name: Check upstream OpenAPI changes for breaking changes
  run: manifold openapi diff -c config --format markdown >> "$GITHUB_STEP_SUMMARY"
```

With `>>` the step's exit status is still `manifold`'s, so the job fails on an `ERR`-level change while the report lands in the job summary.

Swagger 2.x specs are compared too: oasdiff only reads OpenAPI 3.x, so both sides are converted to OpenAPI 3.x for the comparison. The conversion is used only here (and in `generate --check`'s compatibility summary); the tools are still built from the Swagger 2.x document.
