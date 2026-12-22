# Choosing which tools to expose (`tools.include` / `exclude` / `overrides`)

[← Documentation](../README.md#documentation) · [日本語](tool-selection_ja.md)

APIs generated from OpenAPI often have far more tools than an agent needs. `tools.include` / `tools.exclude` take [`path.Match`](https://pkg.go.dev/path#Match) glob patterns matched against the tool's original name; a tool is exposed when it matches an `include` pattern (or `include` is empty) and no `exclude` pattern. `tools.overrides`, keyed by the original name, renames a tool and/or replaces its description and `summary`. This works for the servers under `mcpServers` (OpenAPI, MCP backends, WebMCP), except that a `summary` override has no effect on WebMCP (see below). A2A agents have no `tools` setting; use [`skills`](a2a-agents.md#agent-card-and-skills) to choose which of their skills are exposed.

```yaml
mcpServers:
  petstore:
    description: Swagger Petstore
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    tools:
      include: ["get*", "find*", "addpet"]
      exclude: ["*inventory*"]
      overrides:
        getpetbyid:
          name: get_pet
          description: Look up a single pet by its numeric ID.
          summary: Get a pet    # shown by /mcp/list only
        pets_by_status:     # any key works when `tool` names the original tool explicitly
          tool: findpetsbystatus
          name: find_pets_by_status
```

Names are compared case-sensitively. On an OpenAPI / Swagger server the original name is the `operationId` in lower case with spaces replaced by `_` (`findPetsByStatus` becomes `findpetsbystatus`), so write `include` and `overrides` in lower case there. Other kinds of server keep the name exactly as the backend reports it.

`summary` replaces the short line [`/mcp/list?tools=true`](mcp-backends.md#tool-summary-in-the-catalog) returns for showing a tool in a UI, whatever its source (an OpenAPI `summary`, an MCP tool's `title`, ...). It does not change `tools/list`, and it has no effect on a WebMCP (`reverse`) server, whose tools `/mcp/list` does not list (it reports `dynamic` instead). As with `name` and `description`, leaving it out or empty keeps the original value.

To change an OpenAPI operation's `summary` / `description` by its `operationId` (as written in the spec, case-sensitive) rather than a tool's description by its tool name, see [`tools.operationOverrides`](openapi.md#overriding-an-operations-summary-and-description-toolsoperationoverrides).

The fields are listed under [`mcpServers.<name>`](configuration.md#mcpserversname). To trim what a tool returns rather than which tools exist, see [Filtering tool results](result-filter.md).

## How filtering behaves

- A renamed tool is only callable under its new name. If the new name equals another tool's original name, the renamed tool wins and the other one is hidden.
- Filtering happens before authz, so authz — and `/mcp/list?tools=true` — only see the exposed names. Write OPA policies against the exposed names.
- A tool that is filtered out behaves exactly like a tool that doesn't exist (`unknown tool`).
- On a reverse (WebMCP) server the filter only applies to the tab's tools: `create_pairing_code` is registered by the gateway itself and is always exposed under that name, so users can still pair when `include` doesn't match it. Likewise the `<agent>__<skill>` tools of `mcpServers.<name>.agents` are never filtered or renamed: the filter only applies to the service's own tools, including a service tool whose name happens to start with `<agent>__`.

## `exclude` on OpenAPI / Swagger servers

On an OpenAPI / Swagger server, `tools.exclude` goes one step further: it is applied while the catalog is built, matched against each operation's `operationId` as well as the (lowercase) tool name derived from it, so `"deletePet"` and `"deletepet"` both work. An operation without an `operationId` is matched against the `<method>_<path>` id its tool name is derived from (e.g. `get__pets_{id}`), which is also its tool name. A matching operation is never turned into a tool — it is absent from `tools/list`, from `manifold openapi tools` and from the generated `tools.file`, and `openapi diff` / `specRefresh` have no tool to map its changes to. The spec itself is not altered, so changes to an excluded operation are still detected (see below). `include` and `overrides` still apply when the tool list is served.

- With `tools.file`, `exclude` is applied by `manifold openapi generate`, and the gateway applies the same list when it rebuilds the catalog from the file at startup. Changing `exclude` therefore makes the committed file stale (`generated tools are stale … (run "manifold openapi generate")`): regenerate it. The one exception is a file that still lists the excluded tools, such as one generated before 1.25.0 (whose `generate` did not apply `exclude` yet) or one not regenerated after adding a pattern: if it matches the catalog built without `exclude`, the gateway still starts, drops the excluded tools and logs a warning to regenerate it. `manifold openapi generate --check` stays strict and reports such a file as stale.
- Breaking changes `openapi diff` or `specRefresh` detects on an excluded operation are still reported and still count toward `--fail-on` / `rejectOn`, with no tool attributed to them (under `(spec-wide)` with `--by-tool`).
