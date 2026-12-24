# Filtering tool results (`tools.resultFilter`)

[← Documentation](../README.md#documentation) · [日本語](result-filter_ja.md)

A tool result is often far larger than what the agent needs (a list API returning every field, say). With `tools.resultFilter` enabled, the agent passes a [JMESPath](https://jmespath.org/) expression with the call and gets back only the fields it asked for. JMESPath is the language of `--query` in the AWS CLI and the Azure CLI, so agents (LLMs) write it without being taught.

```yaml
mcpServers:
  github:
    description: GitHub
    transport: http
    url: https://api.githubcopilot.com/mcp/
    tools:
      resultFilter:
        enabled: true
```

## How it works

On a server that has it enabled:

1. `tools/list` adds a string argument, `_jmespath`, to the input schema of every tool.
2. When the agent puts `_jmespath` in the arguments of a `tools/call`, the gateway removes it before calling the backend (the backend never sees it).
3. The gateway applies the expression to the JSON in the result and returns only the expression's result.

```jsonc
// params of tools/call
{"name": "list_issues", "arguments": {"repo": "acme/app", "_jmespath": "items[].{number: number, title: title}"}}

// content[0].text of the result
[{"number":12,"title":"Fix login"},{"number":15,"title":"Add docs"}]
```

## What an expression can do

An expression selects the fields to return. Filtering by a condition, and by position or count, are switched on per tool with `features`. Functions that aggregate, sort or convert (`length()`, `sort_by()`, ...) are not supported.

| To | Expression | Available on |
| -- | ---------- | ------------ |
| Select fields | `items[].{id: id, title: title}`, `items[].labels[].name`, `user.login` | every filterable tool |
| Filter by a condition | ``items[?state=='open' && comments > `10`].title`` | the tools listed in `features.conditions` |
| Filter by position or count | `items[0]`, `items[:5]` | the tools listed in `features.indexing` |

```yaml
mcpServers:
  github:
    # ...
    tools:
      resultFilter:
        enabled: true
        argument: _jmespath              # name of the argument that takes the expression (default)
        include: ["list_*", "search_*", "get_*"]  # filterable tools (default: all)
        exclude: ["get_file_contents"]
        features:
          conditions: ["list_*", "search_*"]  # tools that accept conditions
          indexing: ["list_*"]                # tools that accept indexes and slices
```

- `include` / `exclude` and the values of `features` are globs like `tools.include` / `exclude` and match the tool's **original name** (the original name even when `overrides` renames it).
- `features.conditions` / `features.indexing` are off for every tool unless listed. `["*"]` turns one on for every filterable tool.
- The description of the added argument lists the fields of the tool's result when they are known (`Result fields: items[]{id, title, user{login}}, total.`). An agent can only ask for the fields it needs if it knows which ones exist (see [Result fields](#result-fields-in-the-argument-description) below).
- The description also says which syntax that tool accepts and which it does not, so the agent does not have to try.
- The description is part of `tools/list` for every filterable tool (the field list is at most 1024 bytes per tool), so `include` only the tools with large results to keep `tools/list` small.

## Behavior in detail

- **What it applies to**: the result's `structuredContent`, and every text (`text` in `content`) that is a JSON object or array. The same expression is applied to each. Text that is not JSON, images and resource links are returned as they are (for a text over 32 MiB, see [Evaluation limits](#evaluation-limits)). Write the expression against the JSON a call without `_jmespath` returns. An OpenAPI tool whose response is an `application/json` array has it wrapped as `{"items": [...]}`, so start from `items[...]`. The same goes for a media type whose `profile` parameter is `application/json` (`application/hal+json; profile="application/json"`). An array in any other JSON media type (a plain `application/hal+json` and the like) is returned as the array itself, so start from `[...]`.
- **What comes back**: the expression's result as JSON text without whitespace. When the backend returned `structuredContent`, the result is returned as `structuredContent` as well: an object as it is, an array or a scalar wrapped as `{"result": ...}` (`structuredContent` has to be an object). Key order and number formatting are those of the original JSON, and integer IDs beyond 2^53 keep all their digits. (The `structuredContent` of an MCP backend reaches the gateway with its numbers already rounded to 64-bit floats, with or without `_jmespath`. When the backend returns the same JSON as text too, the filtered result takes its digits from the text; when it returns only `structuredContent`, the rounding stays. "The same JSON" means the whole text and the `structuredContent` are equal once numbers are rounded, so a backend that deliberately returns two documents differing only in integers that round to the same float gets the text's value in `structuredContent`.)
- **Without an expression** (an empty string and `null` count as none), the whole result is returned as before.
- **Errors in the expression**: a syntax error, syntax that is not enabled for the tool, and a function call are returned as an `isError: true` result before the backend is called (`invalid _jmespath: functions are not supported (length()): an expression can only select and filter at offset 0. The tool was not called.`). The only failure after the call is exceeding the [evaluation limits](#evaluation-limits). The backend call itself has completed by then, and the message says so.
- **When the result is `null`**: an expression usually returns `null` because it guessed the top-level key wrong. The gateway adds the shape of the result (`_jmespath returned null. The result is an object with keys: items, total.`), so the agent can fix the expression without fetching everything. A key that cannot be written as an identifier is shown the way an expression writes it (`"x-rate"`). When the result is also returned as `structuredContent`, the same sentence is added there as `hint` (`{"result": null, "hint": "..."}`).
- **Error results** (`isError: true`) are not filtered.
- **`outputSchema`**: removed from `tools/list` for every tool that `include` / `exclude` select. A call with an expression returns the shape the expression selects, which no longer matches the tool's schema, and the TypeScript and Python SDKs reject a `structuredContent` that does not match the advertised `outputSchema`. The fields the schema describes are listed in the argument's description instead (see [Result fields](#result-fields-in-the-argument-description)), and `structuredContent` is returned as before. To keep a tool's `outputSchema`, leave that tool out with `exclude`.

## Supported JMESPath syntax

- **Selecting fields (always available)**: fields (`a.b`, `"x-rate"`), projections (`items[*].id`, `by_id.*.name`), flattening (`items[].labels[]`), multiselect (`{id: id, author: user.login}`, `[id, title]`), pipes (`|`) and literals (`'text'`, `` `1` ``).
- **Conditions (`features.conditions`)**: `[?condition]` with the comparison (`==` `!=` `<` `<=` `>` `>=`) and logical (`&&` `||` `!`) operators. Like the Python implementation the AWS CLI uses, ordering also compares two strings (`items[?created_at >= '2024-01-01']`). Numbers are compared without rounding, so integer IDs beyond 2^53 compare correctly.
- **Position and count (`features.indexing`)**: indexes (`items[0]`, `items[-1]`) and slices (`items[:5]`, `items[::2]`). To take the first items of a filtered list, separate with a pipe (`items[?state=='open'] | [:5]`).

## Evaluation limits

The expression is written by the caller, so its evaluation is bounded.

- **Expression length**: at most 4096 bytes.
- **Work and memory**: the work an evaluation may do, and the memory it may use for the values it builds, are capped in proportion to the size of the result. An expression that keeps doubling the result, like `[@,@][]` chained with `|`, or one that wraps every element in a new object many times over, fails part way.
- **Concurrent evaluations**: across the gateway, the estimated memory of evaluations running at the same time stays within 512 MiB. An evaluation that would exceed it waits until earlier ones finish. A single evaluation whose own estimate is above 512 MiB runs alone, after all the others finish, and its estimate exceeds the limit. The results held by calls that are waiting are not part of this total. This happens when several large results are filtered at once: as a guide, from about 1 MiB each for JSON packed with values, such as an array of numbers, and from a few MiB each for ordinary JSON.
- **Result size**: an expression whose result is more than 64 KiB larger than the original JSON is an error.
- **Input size**: a JSON over 32 MiB, or with more than 2,097,152 values, is an error. A result that large is not filtered; call the tool without `_jmespath`, or narrow the request.
- **Text over 32 MiB**: not read in full. When a JSON syntax error is found within its first 64 KiB (a log that starts with `[INFO]`, say) it is returned as it is, like any other text that is not JSON. Otherwise (the first 64 KiB read as JSON so far, even if they end in the middle of a value) it is an error like a JSON over 32 MiB.
- **Disconnects**: an evaluation stops when the caller disconnects.

## Notes

- When a backend tool has an argument with the same name as `argument`, the gateway's argument takes it over (the backend's argument can no longer be used by callers, and a warning is logged). Give `argument` another name, or `exclude` that tool. On a tool that `include` / `exclude` leave out of filtering, an argument of that name goes to the backend untouched.
- When a tool's input schema limits the number of arguments (`maxProperties`), the advertised limit is one higher, to leave room for the added argument. The backend receives the call without `_jmespath` and applies its own limit.
- Only the server's own tools are filterable. The `<agent>__<skill>` tools of `mcpServers.<name>.agents` and `create_pairing_code` of a reverse (WebMCP) server are never filtered.
- A tool with an MCP Apps UI does not get the argument in `tools/list`, because the UI renders the result. A call that sends `_jmespath` to such a tool anyway is still filtered (and an argument of the tool with that name is taken over, as above): a `tools/call` does not tell the gateway whether the tool has a UI. For the same reason, its `outputSchema` is removed like any other filterable tool's. `exclude` those tools to keep their results and their `outputSchema` whole.
- Filtering happens inside authz, the guardrail and the audit log. Authz decides on the tool name, so the expression does not affect it. The guardrail (`post_call`) checks the filtered result, and the audit log (`includeArguments`) records the expression the caller sent. `_jmespath` does not appear in `manifold openapi tools` or in the generated `tools.file` (it is added when `tools/list` is served).
- The gateway does the filtering. The backend still returns everything, so what shrinks is what goes back to the caller (the agent's context), not the traffic to the backend.
- With several replicas, enable it once every replica runs a version that supports it. A replica that does not passes `_jmespath` on to the backend.

## Result fields in the argument description

The list of fields tells the agent what it can select, the way a GraphQL schema does:

```
Result fields: items[]{id, labels[]{name}, title, user{id, login}}, total.
```

- **Notation**: `[]` marks an array, `{}` holds the fields of an object, and `...` stands for fields that are not listed (`user{...}`). A result that is itself an array starts with `[]` (`[]{id, name}`). Names are written the way an expression writes them, so one that is not an identifier is quoted (`"x-rate"`). Fields are in name order. From the list above an agent writes, for example, `items[].{id: id, author: user.login}`.
- **Where it comes from**: for an OpenAPI server, the response definition in the spec: the lowest `2xx` status that declares a JSON body (a `2XX` range when no status is listed; `application/json` first). An `application/json` array body is listed as `items[]{...}`, matching the `{"items": [...]}` the tool returns. For every other tool (MCP backends, WebMCP tabs), the `outputSchema` the backend advertises (the gateway reads it before removing it from `tools/list`). A tool with neither gets no list; the agent still gets the shape of the result when its expression returns `null`.
- **How schemas are read**: `$ref` is followed, and the branches of `allOf` / `anyOf` / `oneOf` are listed together. A schema that refers back to itself stops there (`parent{...}`). A `writeOnly` property is not listed. In an `outputSchema`, only a `$ref` into the same document (`#/$defs/...`) is followed.
- **Limit**: the list is at most 1024 bytes per tool. Shallow levels come first; a level that does not fit lists as many fields as fit and ends with `...` (`items[]{id, title, ...}`). A name longer than 64 bytes is left out. At most 6 levels are read.
- The list comes from the schema, not from an actual response. When the backend returns something else, the `null` hint above shows the actual shape.
- The list is not written to `manifold openapi tools` or the generated `tools.file`. It is added when `tools/list` is served, and a spec refresh updates it together with the tools.

## Configuration reference

The fields under `mcpServers.<name>.tools.resultFilter`:

| Field                              | Type     | Description |
| ---------------------------------- | -------- | ----------- |
| `resultFilter.enabled`             | bool     | Add the expression argument to the input schema of the filterable tools and apply the expression a caller passes to the result (default: `false`) |
| `resultFilter.argument`            | string   | Name of the argument that takes the expression (default: `_jmespath`). 1-64 characters of letters, digits, `_`, `-` or `.` |
| `resultFilter.include`             | []string | Globs of the filterable tools, matched against the original tool name (default: all tools) |
| `resultFilter.exclude`             | []string | Globs of tools that are not filterable; takes precedence over `include` |
| `resultFilter.features.conditions` | []string | Globs of the tools that accept conditions (`[?...]`) (default: none; `["*"]` for every filterable tool) |
| `resultFilter.features.indexing`   | []string | Globs of the tools that accept indexes and slices (`[0]`, `[:5]`) (default: none) |
