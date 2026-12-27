# Guardrails (`guardrail`)

[← Documentation](../README.md#documentation) · [日本語](guardrails_ja.md)

A guardrail checks every `tools/call` on its way through the gateway, the way authz does: the arguments before they reach the backend (`pre_call`) and the text of the result before it reaches the caller (`post_call`). With `resource_read` in `mode`, it checks the results of `resources/read` as well. There is no standardized guardrail API, so Manifold speaks [LiteLLM's Generic Guardrail API](https://docs.litellm.ai/docs/adding_provider/generic_guardrail_api): any guardrail service built for LiteLLM works as is, and AWS Bedrock Guardrails is used through the [bundled sidecar](#aws-bedrock-guardrails-sidecar-manifold-guardrail-bedrock).

## Configuration

```yaml
guardrail:
  enabled: true
  url: http://localhost:8090/beta/litellm_basic_guardrail_api
  headers:                    # optional, e.g. the guardrail's API key
    X-Api-Key: ${GUARDRAIL_API_KEY}
  timeout: 5s                 # per call (default 5s)
  mode: [pre_call, post_call] # default: these two; resource_read only when listed
  files:                      # optional: also check the files in a result
    enabled: true             # default false (files pass through unchecked)
    maxBytes: 104857600       # cap on the total size of the files of one call (default 100MiB)
```

## How calls are checked

Manifold POSTs `{"texts": [...], "input_type": "request" | "response", ...}` with `additional_provider_specific_params` carrying `server`, `service`, `method` (`tools/call` or `resources/read`) and, for `tools/call`, `tool` or, for `resources/read`, `uri`:

- **`pre_call`** sends the arguments as one JSON text. `GUARDRAIL_INTERVENED` calls the backend with the rewritten arguments (which must still be a JSON object).
- **`post_call`** sends every `text` content, the text of every embedded resource (`resource`) and the `name`, `title` and `description` of every resource link (`resource_link`) of the result, then `structuredContent` as JSON when present. `GUARDRAIL_INTERVENED` returns them rewritten. Images, audio and embedded resource blobs are sent only when `files.enabled` is `true` (below). So are files saved to [`storage`](files.md#storing-binary-responses-storage) and returned as resource links. Other resource links are not fetched: `resource_read` checks them when the caller reads them with `resources/read`. The `uri` of a resource link (it can carry a credential, such as the signature of a presigned URL; the same goes for a `name` that repeats it) and `_meta` are not checked. When the same URL, such as `https://...`, appears inside a longer text, only its scheme and host are sent.
- **`resource_read`** sends the text of every content of a `resources/read` result (`input_type` is `response`). `GUARDRAIL_INTERVENED` returns them rewritten; blobs are handled as in `post_call`. It is on only when listed in `mode`, and is not part of the default when `mode` is omitted.
- **`files`**: with `files.enabled: true`, the files in a checked result go to the guardrail too. Files without content (such as a `204` response saved to `storage`) are not sent. Images (declared as `image/*`, or recognised as an image from their content) are sent in the Generic Guardrail API's `images` (base64), everything else in `files` (`[{"uri": ..., "mime_type": ..., "data": <base64>}]`). `files` is a Manifold extension that is not part of LiteLLM's spec, so a guardrail that does not read it does not check those files (and one that rejects unknown fields fails the call, which fails closed). A guardrail cannot rewrite a file, so the decision is pass or `BLOCKED`. Answer `BLOCKED` to stop a file: when the request also carried texts and the guardrail rewrites them, `GUARDRAIL_INTERVENED` does not stop what is in `files`. When the guardrail answers with rewritten images (`GUARDRAIL_INTERVENED` with `images` that differ from the ones sent, including an empty list), or answers `GUARDRAIL_INTERVENED` to a request that carried files without changing any text (unless all the files are images and it echoes them), the original file is not let through: the call is rejected with `blocked by guardrail: the guardrail would rewrite a file, which cannot be rewritten`. A result whose files exceed `files.maxBytes` cannot be checked and is rejected with `blocked by guardrail: files exceed the size limit of the guardrail check`, without calling the guardrail. Without `storage`, an OpenAPI / Swagger response that the spec declares as binary (a PDF, ...) is returned as base64 text. It is sent in `files` only; the same content is not repeated as base64 in `texts`. Files of A2A agents and binaries the spec does not declare that are returned as base64 are sent in `files`, and their readable part is also sent in `texts` (in `texts` even when `files.enabled` is `false`). When the guardrail rewrites that text, the rewritten text is returned instead of the base64. A file that is readable as UTF-8 but is not of a text type (an ASCII-only PDF, RTF, ...) is sent in both `texts` and `files`. Files saved to `storage` are checked after they are saved. `uri` carries the stored ID, not the download URL. When the call is rejected, the caller does not get the download URL, but the stored object remains; remove it with a bucket lifecycle rule.
- **`BLOCKED`** rejects the call with `blocked by guardrail: <blocked_reason>`. On `pre_call` the backend is never called.
- **Fail closed**: a guardrail that fails, answers non-200, or answers something invalid rejects the call with `guardrail check failed`, without passing the reason on (it is logged). A redirect to another host (including another port, or from `https` to `http`) is not followed and is treated the same way, so set `url` to the final destination.

The guardrail is called synchronously, so its latency adds to every `tools/call` (and `resources/read`); `mode` limits it to the side you need. It runs inside authz (denied calls never reach it) and applies to every server, including reverse (WebMCP) ones. The audit log records the arguments as the caller sent them (with [`audit.redact`](audit-log.md#redacting-secrets-auditredact) applied).

## AWS Bedrock Guardrails sidecar (`manifold guardrail bedrock`)

`manifold guardrail bedrock` serves the Generic Guardrail API and translates each request to Bedrock's `ApplyGuardrail`. Run it next to the gateway (same image) and point `guardrail.url` at it; it needs no Manifold config file. AWS credentials and the region are resolved the standard AWS SDK way (environment, shared config, IRSA, ...), and the role needs `bedrock:ApplyGuardrail` on the guardrail.

```yaml
# Kubernetes: a sidecar container in the gateway Pod
- name: guardrail
  image: ghcr.io/nonchan7720/manifold:latest
  command: ["manifold", "guardrail", "bedrock", "--port", "8090"]
  env:
    - {name: BEDROCK_GUARDRAIL_ID, value: abc123xyz}   # or --guardrail-id
    - {name: BEDROCK_GUARDRAIL_VERSION, value: "1"}    # or --guardrail-version (e.g. DRAFT)
    - {name: AWS_REGION, value: ap-northeast-1}        # or --region
```

Each text is sent to `ApplyGuardrail` on its own (`input_type: request` → source `INPUT`, `response` → `OUTPUT`), so the answer's `texts` line up with the request's. A text whose sensitive-information filters `ANONYMIZE` comes back masked (`GUARDRAIL_INTERVENED`); if any policy `BLOCKED` it — or Bedrock intervened without returning a rewrite — the whole request is `BLOCKED` with Bedrock's `actionReason`. A Bedrock error is answered with `502`, which the gateway turns into `guardrail check failed`. `GET /healthz` answers `200` for probes.

A request can be up to 160 MiB (`--max-request-bytes`; `413` beyond that). Files are part of the body even though they are not checked, so when you raise `files.maxBytes`, set this to more than 4/3 of it plus the text and other fields sent along.

The sidecar checks `texts` only. It does not look at `images` or `files` yet, so with `files.enabled: true` files still pass through the sidecar unchecked. To check files, put the [file guardrail](#file-guardrail-manifold-guardrail-file) in front of it.

## File guardrail (`manifold-guardrail file`)

To check the content of the files of a result (the `images` / `files` that `guardrail.files.enabled` sends), put [`manifold-guardrail file`](../guardrails/README.md) between the gateway and the text guardrail. It transcribes each file into text (with an LLM, or an OCR service described by OpenAPI) and has the downstream text guardrail check that text, so instructions embedded in a file (prompt injection) are caught by the text policies you already have.

```
Manifold ──▶ manifold-guardrail file ──▶ text guardrail (guardrail bedrock, ...)
                      └──▶ transcription (an LLM or an OCR service)
```

```yaml
guardrail:
  enabled: true
  url: http://localhost:8091/beta/litellm_basic_guardrail_api
  timeout: 180s          # fetch (30s) + transcription (120s) of a file, plus the downstream check
  files:
    enabled: true
```

To check files over 50 MB or so, also review the limits of the transcription service (4.5 MB per document for Bedrock, for example) and the timeouts. See [Checking large files](../guardrails/README.md#checking-large-files).

`manifold-guardrail` is a Go module of its own ([`guardrails/`](../guardrails)), separate from Manifold: a different binary and a different image. It is split off so that the dependencies of the LLM and OCR SDKs stay out of the gateway, and it is versioned independently (currently experimental: the version number is 1.x, but it is not a stable release). It also works on its own as a LiteLLM guardrail. See [`guardrails/README.md`](../guardrails/README.md) for the transcription methods, the flags and the caveats.

## Configuration reference

| Field     | Type              | Description |
| --------- | ----------------- | ----------- |
| `enabled` | bool              | Check every `tools/call` with the guardrail (see [Guardrail](#guardrails-guardrail)) |
| `url`     | string            | Generic Guardrail API endpoint (**required** when enabled; absolute http(s) URL) |
| `headers` | map[string]string | Headers added to every guardrail request |
| `timeout` | duration          | Timeout of one guardrail call (default `5s`) |
| `mode`    | []string          | Any of `pre_call`, `post_call` and `resource_read` (default: `pre_call` and `post_call`) |
| `files.enabled`  | bool       | Also send the files in a checked result (images, audio, resource blobs, files saved to `storage`) to the guardrail (default: `false`) |
| `files.maxBytes` | int        | Cap on the total size in bytes of the files sent for one call; a call over it is rejected (default: `104857600`, 100 MiB) |
