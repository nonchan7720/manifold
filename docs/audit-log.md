# Audit log (`audit`)

[← Documentation](../README.md#documentation) · [日本語](audit-log_ja.md)

Every `tools/call`, `resources/read` and [device event](device-tools.md#events) writes one JSON line, separate from the application log. An event of a device paired for several `identity` profiles writes one line per profile. Some device events [are not recorded, such as those of the wrong shape, over the rate limit, or arriving faster than they can be written](device-tools.md#events), so a missing line does not prove that no event occurred.

```yaml
audit:
  enabled: true
  output: /var/log/manifold/audit.jsonl   # stdout, stderr (default) or a file path
  includeArguments: false                 # arguments may contain personal or secret data
```

A record looks like this:

```json
{"time":"2026-10-03T05:00:00Z","level":"INFO","msg":"audit","event":"tool_call","server":"petstore","service":"petstore","tool":"get_pet","outcome":"success","duration_ms":42,"user":"alice","groups":"dev","token":"9f86d081884c"}
```

- `event` is `tool_call` for `tools/call` and `resource_read` for `resources/read`. A `resource_read` record has `resource`, the URI that was read, instead of `tool` (the whole query and fragment, any userinfo, and any other URL inside the path are replaced with `REDACTED`). The rest of the path is recorded as is; if a backend puts a key there, mask it with `redact.patterns`.
- `outcome` is `success`, `tool_error` (the tool returned an error result), `denied` (refused by authz) or `error` (unknown tool, backend failure, ...). `error` holds the message for the last two.
- `user` / `groups` come from the `authz.headers.userID` / `userGroups` headers when present (even with authz disabled). `token` is the first 12 hex characters of the SHA-256 of the caller's bearer token — enough to correlate calls, without recording the token.
- `identity` is the identityKey a reverse (WebMCP) server routed the call by (e.g. `static` under static pairing, or the resolved user under remote pairing). Those endpoints skip JWT validation, so `user` / `groups` / `token` are empty and this is the only caller identity recorded.
- A [device event](device-tools.md#events) has `event: device_event`, with `type` (the kind of event), `device` (the deviceId), `identity` and, if the app sent it, `at`, and none of the call fields such as `outcome`. Its `data` is recorded only when `includeArguments` is `true`, redacted like arguments. Even then, `data` larger than 16 KiB is left out, and `data_omitted_bytes` records its size instead.

## Redacting secrets (`audit.redact`)

Before a record is written, secrets are replaced with `[REDACTED]` in-process (no external call), in the recorded `arguments`, `resource`, and `error`, and in the `type`, `at`, and `data` of device events:

- **Key names**: the value of any key in the arguments or in an event's `data` — at any depth — whose name ends with one of `password`, `passwd`, `secret`, `token`, `apikey`, `authorization`, `cookie`, `privatekey`, `credential`, `credentials` is redacted, comparing case-insensitively and ignoring `-`, `_` and `.` (so `githubToken`, `client_secret` and `X-Api-Key` match, `max_tokens` does not). `redact.keys` adds names to this list.
- **Patterns**: `redact.patterns` are regular expressions (Go RE2); every match inside a string argument value, the resource URI, the error message, or an event's `type`, `at`, or `data` is redacted.
- **URLs of saved files**: in download URLs and pre-signed URLs of files saved to [`storage`](files.md#storing-binary-responses-storage), the file ID is replaced with `REDACTED`, in argument names as well as values, because anyone who knows the ID can download the file without authenticating. This cannot be turned off. `redact.patterns` match against the value before the ID is replaced. For how pre-signed URLs are recognized and which IDs are not replaced, see [URLs recorded in traces and logs](observability.md#urls-recorded-in-traces-and-logs).

```yaml
audit:
  enabled: true
  includeArguments: true
  redact:
    keys: [ssn, cardNumber]
    patterns:
      - '[\w.+-]+@[\w-]+\.[\w.]+'  # e-mail addresses
      - 'AKIA[0-9A-Z]{16}'            # AWS access key IDs
```

## Configuration reference

| Field              | Type   | Description |
| ------------------ | ------ | ----------- |
| `enabled`          | bool   | Write a JSON line for every `tools/call`, `resources/read`, and device event (see [Audit log](#audit-log-audit)) |
| `output`           | string | `stdout`, `stderr` (default) or a file path (appended to) |
| `includeArguments` | bool   | Also record the call's arguments and the `data` of device events (default: `false`). `data` can contain personal information such as the text of notifications |
| `redact.keys`      | []string | Key names, in arguments and in the `data` of device events, whose values are redacted, in addition to the defaults (see [Redacting secrets](#redacting-secrets-auditredact)) |
| `redact.patterns`  | []string | Regular expressions redacted from string argument values, the resource URI, the error message, and the `type`, `at`, and `data` of device events |
