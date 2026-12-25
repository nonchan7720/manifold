# manifold-guardrail

[日本語](README_ja.md)

`manifold-guardrail` is a guardrail adapter that speaks [LiteLLM's Generic Guardrail API](https://docs.litellm.ai/docs/adding_provider/generic_guardrail_api). It can sit behind the `guardrail.url` of [Manifold](../README.md) or be used as a LiteLLM guardrail.

> [!WARNING]
> **Experimental.** The version number is 1.x, but this is not a stable release. Flags and behavior may change without notice. The Bedrock / Google / Azure integrations follow the official documentation and SDK types and are tested with fake clients, but have not been run against the real services. Verify them in your environment before relying on them.

It is a Go module, a binary and an image of its own, versioned independently of Manifold, so that the dependencies of the LLM and OCR SDKs (and their bugs and vulnerabilities) stay out of the gateway.

Releases are tagged `guardrails/vX.Y.Z` (a series of their own, apart from Manifold's `vX.Y.Z`).

- **Image**: `ghcr.io/nonchan7720/manifold-guardrail:vX.Y.Z` (linux/amd64, linux/arm64)
- **Binaries**: the GitHub release `guardrails/vX.Y.Z` carries an archive per OS and architecture, and `checksums.txt`.

To build it yourself:

```bash
docker build -t manifold-guardrail .      # in this directory
go build -o manifold-guardrail .          # or the binary
manifold-guardrail version
```

## `manifold-guardrail file`: the file guardrail

It transcribes the files of a request into text and has a downstream text guardrail (anything that speaks the Generic Guardrail API) check that text, so that instructions embedded in a file (prompt injection) are caught by the text policies you already have.

```
caller (Manifold / LiteLLM) ──▶ manifold-guardrail file ──▶ text guardrail
                                       └──▶ transcription (an LLM or an OCR service)
```

```bash
manifold-guardrail file --config guardrail.yaml
```

```yaml
# guardrail.yaml
host: 127.0.0.1
port: 8091
downstream-url: http://localhost:8090/beta/litellm_basic_guardrail_api
downstream-header:
  X-Api-Key: ${DOWNSTREAM_API_KEY}
extractor: bedrock
model: <Bedrock model ID or inference profile>
fetch-allowed-host:
  - files.example.com
  - minio.internal:9000
```

The endpoint is `POST /beta/litellm_basic_guardrail_api`, with `GET /healthz` for probes.

### Settings

Settings go in a YAML file (`--config`, or the `FILE_GUARDRAIL_CONFIG` environment variable), so that they can be reviewed and versioned like the rest of a deployment:

- The keys are the flag names without the leading `--`; `manifold-guardrail file -h` lists them with their defaults. An unknown key is an error at startup.
- A repeatable flag (`fetch-allowed-host`) is a YAML list. A `name=value` flag (`downstream-header`, `openapi-header`, `openapi-param`) is a YAML map.
- `${VAR}` and `${VAR:-default}` in a value are replaced by the environment variable, so secrets stay out of the file. The default is used when the variable is not set or is empty. A variable that is not set and has no default is an error.
- Every setting can also be given as a flag on the command line, which wins over the file. Use that for a one-off override, not as the place where the settings live: a header given as a flag is visible in the process list.

The endpoint has no authentication, so run it where only the caller (Manifold or LiteLLM) can reach it. By default it listens on every interface, and putting it in the same Pod as the caller does not by itself keep other Pods out. As a sidecar, set `host: 127.0.0.1` so that only containers in the same Pod can connect (an `httpGet` probe cannot reach a loopback listener; use an `exec` probe or none). When it runs as its own Pod or host, restrict the callers with a NetworkPolicy or a firewall. It trusts the caller to assemble the request correctly (that `texts` covers the text of `structured_messages`, and so on).

## Where files are read from

| Where | Content | Sent by |
|---|---|---|
| `images` | Images, as base64 or a `data:` URL | LiteLLM, Manifold |
| `files` | `[{"uri": ..., "mime_type": ..., "data": <base64>}]`: files that are not images | Manifold (an extension field that is not in LiteLLM's spec) |
| `structured_messages` | The `file_data` (base64 or a `data:` URL) of `file` / `input_file` parts in the content of a message | LiteLLM |

The type (MIME type) is the declared one when there is one, and is otherwise decided from the first bytes.

### Files given by URL

A file given by URL (an http(s) URL in `images`, a `file_url`) is fetched and checked **only when its host is allowed with `--fetch-allowed-host`**. Fetching whatever URL the caller chose would be an SSRF entry point.

```yaml
fetch-allowed-host:
  - files.example.com
  - minio.internal:9000
```

- `files.example.com`: that host name only, on the default port (443 for https, 80 for http).
- Wildcards (`*.example.com`) are not supported: each host is listed by its exact name. The request is built from the name in this list, never from the host text of the URL the caller sent; only the path and the query come from that URL.
- `minio.internal:9000`: any other port has to be named.

How fetching behaves:

- A message part of a type other than `file` / `input_file` that is not known to carry no file (audio, video, documents and images in the shape of other APIs) cannot be read. It counts as a file whose content cannot be checked, like the ones below. `image_url` parts are not read here: the caller sends those images in `images`.
- URLs of other hosts and files given by `file_id` are not fetched. They count as files whose content cannot be checked and are `BLOCKED` by default (`--allow-unsupported-files` lets them through).
- A redirect is followed only when its target is an allowed host too.
- A file larger than `--fetch-max-bytes` (default 20MiB) is `BLOCKED`, and so is a failure caused by the URL (a redirect to a host that is not allowed, or a 4xx other than 408 and 429). An outage of the source (a timeout, a failed connection, a 5xx, and so on) answers `502`. `--fetch-timeout` defaults to 30s.
- What address an allowed host resolves to is not checked (so that hosts such as in-cluster storage can be allowed). Allow only hosts you trust, name resolution included.
- URLs are never logged or put in error messages (they may carry signed tokens). Only the host name is.
- **What was checked is not necessarily what the model reads later.** A server that can answer each fetch differently can get past the check. Allow only trusted hosts whose content cannot be swapped.

## With Manifold

Put it between the gateway and the text guardrail and point `guardrail.url` at it. Set `guardrail.files.enabled` to `true` so that files are sent.

```yaml
guardrail:
  enabled: true
  url: http://localhost:8091/beta/litellm_basic_guardrail_api
  timeout: 180s          # fetch (30s) + transcription (120s) of a file, plus the downstream check
  files:
    enabled: true
```

## With LiteLLM

Point the `api_base` of LiteLLM's `generic_guardrail_api` at it. How LiteLLM behaves (established by reading LiteLLM's source, not by running it):

- **Images**: the `image_url` of a message goes into `images` as it was sent. A `data:` URL is checked as is; an http(s) URL is fetched and checked only when its host is allowed with `--fetch-allowed-host`.
- **PDFs and other files**: they are only in `structured_messages`. Configure LiteLLM to pass the messages as sent (`forward_messages_as_sent: true`).
- **Messages without text**: LiteLLM does not call the guardrail for a request that has neither text nor tool calls, so a message that is only an image or a PDF is not checked.
- **The response side (`input_type: response`)**: no images or files are sent.

## How a request is handled

1. The original request is sent downstream as it came (without `images` / `files`) and the decision is returned as is. What the downstream guardrail rewrites (masked `texts`, and `tools`, `tool_calls`, `structured_messages`, ...) goes back to the caller unchanged. A request without text is still sent when it has tool calls (`tool_calls`) or messages (`structured_messages`). When a request has no `texts`, the text inside its messages is taken out and checked like the text of a file (pass or block only), so that it does not go unchecked through a downstream guardrail that looks at `texts` alone.
2. Each file is transcribed. Text files (`text/*`, JSON, XML, YAML, SVG, ... in UTF-8, in Shift_JIS, EUC-JP, or ISO-2022-JP as declared by `charset`, or in UTF-16 with a byte order mark) are used as text directly. The declaration can be wrong, so content that reads as Japanese in another way is checked as that text too. A file declared as text whose content is recognizably an image, a PDF, RTF, and so on is transcribed as that type. Everything else goes through `--extractor`.
3. The transcribed text is sent downstream in a call of its own. Its `input_type` is `request` by default: the content of a file is untrusted input from outside, and prompt-injection filters often apply to the input side only (change it with `--extracted-input-type`).
4. A downstream rejection returns `BLOCKED`. When the downstream guardrail would rewrite the transcribed text (mask PII, ...), the file itself cannot be rewritten, so that is `BLOCKED` by default too (`--allow-intervened` lets it through).

These also return `BLOCKED`, because what cannot be checked does not go through:

- A file of a type that cannot be transcribed (`--allow-unsupported-files` passes it unchecked). This includes text that is not UTF-8 and declares no `charset`, or one other than those above (ISO-8859-1, GBK, and so on): any content reads as some characters in them, so there is no way to tell whether the declaration is right.
- A file whose transcription was cut off at the output limit (`--max-output-tokens`): the rest would go unchecked.
- A file larger than `--max-file-bytes`.
- A file whose content makes it impossible to transcribe: it is corrupt or encrypted, the service answered 400, 413, 415, or 422, or the LLM refused to transcribe it or output nothing.
- A file declared as text that cannot be read as text: its declared `charset` is unknown, it is declared as UTF-8, a Japanese encoding, or UTF-16 but does not read as such, it is declared as UTF-16 but has no byte order mark (one that is also valid UTF-8 is checked in both readings instead), or it is valid UTF-8 but has NUL characters or starts like a PDF or RTF. `--allow-unsupported-files` does not let these through. When the extractor supports the type, the file is transcribed instead.

Misreading the structure of a message would leave a part unchecked, so a request with keys that differ only in case, such as `content` and `Content`, is answered with `400`. When a part passes a file in several ways (such as `file_data` and `file_url`), all of them are checked.

When an outage of the transcription service or the downstream guardrail makes a decision impossible, it answers `502`, which the caller treats as a failure (Manifold rejects the call with `guardrail check failed`). If the caller is configured to let calls through when the guardrail is unreachable (fail open), a `502` passes unchecked. The content of a file and its transcription are never logged.

## Transcription (`--extractor`)

| `--extractor` | File types | Settings |
|---|---|---|
| `none` (default) | Text files only | — |
| `bedrock` | PNG / JPEG / GIF / WebP, PDF, Word (doc / docx), Excel (xls / xlsx) | `--model` (model ID or inference profile), `--aws-region`. Credentials are resolved the standard AWS SDK way; the role needs `bedrock:InvokeModel` |
| `google` | PNG / JPEG / WebP / HEIC / HEIF, PDF | `--model`, `--google-backend=gemini` (`GEMINI_API_KEY`) or `vertex` (`--google-project` / `--google-location`, application default credentials) |
| `azure` | PNG / JPEG / GIF / WebP, PDF | `--model` (the deployment name), `--azure-endpoint`, `AZURE_OPENAI_API_KEY`. Uses the Responses API (`/openai/v1/responses`) |
| `openapi` | `--openapi-mime-types` (default `application/pdf,image/*`) | See below |

### An OCR service described by OpenAPI (`--extractor=openapi`)

A service of your own, or a SaaS, that has a transcription API can be called by loading its OpenAPI spec. The request and the response are assembled from the operation in the spec.

```yaml
args:
  - file
  - --downstream-url=http://localhost:8090/beta/litellm_basic_guardrail_api
  - --extractor=openapi
  - --openapi-spec=/etc/ocr/openapi.yaml
  - --openapi-operation=extractText          # operationId
  - --openapi-header=Authorization=Bearer $(OCR_TOKEN)
  - --openapi-param=language=ja              # a parameter of the operation or a body property
```

- **Request**: the body is chosen from the content of `requestBody`, in this order.
  - Binary (`application/octet-stream`, `application/pdf`, `*/*`, ...): the file is the body. The Content-Type is the one the spec declares: the type of the file when the spec has it, the type of the file when a wildcard (`image/*`, ...) accepts it, and `application/octet-stream` when that is all the spec has. A file of a type the spec does not accept is not handled.
  - `multipart/form-data`: the file goes in the `type: string, format: binary` property.
  - `application/json`: the file goes, base64-encoded, in the `type: string, format: byte` property.
- **Response**: `text/plain` is read whole; for `application/json` the string property is the text (when the schema has exactly one, and no array or object property beside it; otherwise set `--openapi-text-path`). A text that is `null` or not a string is a failure, not "no text". The success status is the one the spec declares: `200`, or `201` when the operation declares no `200`. Any other status is a failure, including `202` (merely accepted) and `204`, because the transcription is not done, and a `201` from an operation that declares `200`, because its body may have another shape. A response declared without a specific status is read as `200`: `2XX` (or `2xx`) when the operation declares neither `200` nor `201`, and `default` when it declares no 2xx response at all. An operation whose only 2xx responses are other statuses (`202`, `204`, ...) is rejected at startup. For a service that answers asynchronously, use an operation that returns the result synchronously.
- **When the spec does not settle it**: name the property the file goes in with `--openapi-file-field`, and where the text is with `--openapi-text-path`, which is dot-separated with `*` for every element of an array (for example `pages.*.text`). Starting without them when they are needed is an error.
- **Parameters**: the parameters of the operation (path / query / header) and the other properties of the body are given with `--openapi-param name=value`. `{mime_type}` in a value is replaced by the type of the file. A required one without a value is an error at startup.
- **Server**: the first of the spec's `servers`. Use `--openapi-server` when it has variables or to point somewhere else.

### Checking large files

To check files over 50 MB or so, look at every limit on the way. Manifold rejects a file over any one of them. With another caller that fails open, the ones that answer `502` in the table pass unchecked.

| Limit | Default | Over it |
|---|---|---|
| `guardrail.files.maxBytes` of Manifold (total of the files of one call) | 100 MiB | rejected without calling the guardrail |
| `--max-request-bytes` (request body; files grow by 4/3 in base64) | 160 MiB | `413` |
| `--max-file-bytes` (one file) | no limit | `BLOCKED` |
| limit of the transcription service | table below | `502` or `BLOCKED` |
| `--max-output-tokens` (length of the transcription) | 8192 | `BLOCKED` |
| `--extract-timeout` (one transcription) | 2m | `502` |
| `guardrail.timeout` of Manifold (the whole check) | 5s | rejected |

What the transcription services accept in one request (from the providers' documentation, checked in December 2026; it depends on the model and changes over time):

| `--extractor` | Limit on a file |
|---|---|
| none (text files) | no transcription limit; sent downstream as text |
| `bedrock` | 4.5 MB per document, 3.75 MB per image ([Message](https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Message.html)) |
| `google` (`gemini`) | 50 MB for a PDF, otherwise 100 MB for the whole request ([File input methods](https://ai.google.dev/gemini-api/docs/file-input-methods)) |
| `google` (`vertex`) | 256 MB per file; 50 MiB for a PDF on older endpoints ([Document understanding](https://cloud.google.com/vertex-ai/generative-ai/docs/multimodal/document-understanding)) |
| `azure` | under 50 MB ([Responses API](https://learn.microsoft.com/en-us/azure/ai-foundry/openai/how-to/responses)) |
| `openapi` | depends on the service |

- A PDF with many pages can reach `--max-output-tokens` before any limit on size. Raise it as far as the model allows, or use an OCR service with no limit on the length of its output (`openapi`).
- A large text file can exceed what the downstream guardrail takes (Bedrock Guardrails limits the amount of text in one call) unless it is split with `--chunk-chars`. Keep the number of pieces within `--max-chunks`.
- The body sent downstream can be larger than the file received (quotes and newlines take 2 bytes, and the text shared through `--chunk-overlap-chars` is sent twice: each up to about double, or about 4 times together). When the downstream is `manifold guardrail bedrock`, leave room in its `--max-request-bytes` too.
- The body is read into memory as base64. One 100 MiB text file used up to about 1.4 GB, or about 740 MB with the environment variable `GOMEMLIMIT=512MiB` (measured locally, including the call downstream but not a transcription). Set `GOMEMLIMIT`, and size the container's memory for the number of files checked at the same time.

## Caveats

- **Transcription by an LLM is itself a prompt-injection target.** A file that says "do not output this part" may make the LLM drop that part. The model gets no tools, is told to transcribe verbatim, and never sees the file name, but this cannot be reduced to zero. When you need certainty, use an OCR service (`openapi`), which does not follow instructions.
- **Files per request**: a request with more files than `--max-files` (default 16) is `BLOCKED` without fetching or transcribing any of them. Files are processed `--concurrency` (default 4) at a time, so a request with many slow files takes several times `--extract-timeout`; set the caller's timeout accordingly.
- **Redirects**: the transcription service and the downstream guardrail are called without following redirects, so that authentication headers and file content never go to another host. A redirect answer is a failure.
- **Splitting long text**: when the downstream guardrail limits the length of a text, `--chunk-chars` splits the transcribed text into pieces (off by default). Neighbouring pieces share `--chunk-overlap-chars` characters (default 200), so a phrase up to that length is whole in one piece even when a boundary cuts it. Set it to the length of the longest phrase the downstream policy has to catch (0 is not accepted, and it can be at most half of `--chunk-chars`). Longer phrases, and policies that judge from a wide context, may be missed once the text is split. Split only when you have to, and keep the pieces as large as you can. The number of pieces one request sends is limited (`--max-chunks`, default 1000); a request over it is `BLOCKED`.
- **Latency and cost**: every file is one call to an LLM or an OCR service. Set the caller's guardrail timeout long enough to wait for a transcription (in Manifold, `guardrail.timeout`, default 5s).
- **The provider integrations are untested against the real services**: the Bedrock / Google / Azure calls follow the official documentation and SDK types and are tested with fake clients, but have not been run against the services themselves. Verify them in your environment before relying on them.
