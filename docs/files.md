# File inputs and binary responses

[← Documentation](../README.md#documentation) · [日本語](files_ja.md)

This page covers tools that take or return files. A file argument is passed as base64 content or as a URL that Manifold downloads on the caller's behalf, and a binary response can be stored externally and returned as a download URL (resource link). The same rules apply to OpenAPI / Swagger tools and to the `files` argument of [A2A agents](a2a-agents.md).

## Binary fields and responses

### File inputs

A `format: binary` property in a request body is not exposed as a plain string, but as a file input.

- **Which fields**: `format: binary` properties in a `multipart/form-data`, `application/x-www-form-urlencoded` or `application/json` request body. For Swagger 2, `type: file` form parameters and `format: binary` fields inside an `in: body` schema. Nested objects, arrays, `$ref` and `allOf` are included.
- **Accepted values**: the property becomes a `oneOf` that accepts either of the following.
  - A string: base64 content, or a URL to fetch the file from
  - An object naming the source explicitly: one of `url` / `base64` / `text` / `content`, plus optional `filename` and `contentType`
- **Marker**: it carries `_meta.manifold.file: true` so clients can recognize it as a file input.
- **JSON request bodies**: a binary field's value is resolved the same way (base64, URL or explicit object) and sent to the upstream API as base64.

What a URL may point at is controlled by [`fileFetch`](#downloading-files-from-urls-filefetch).

### Binary responses

An operation whose success response is binary (e.g. `image/png`, `application/octet-stream`) is marked `binaryResponse: true`. At runtime such responses are handled as binary content and, when [`storage`](#storing-binary-responses-storage) is configured, returned as resource links.

Only a successful (2xx) response whose actual `Content-Type` is not textual is treated as binary. Error responses, 3xx responses and text/JSON/XML/YAML bodies (including `+json` / `+xml` types) are returned as-is even for a `binaryResponse: true` tool.

Without `storage`, images and audio are returned as MCP `image` / `audio` content. Any other binary is returned as `text` in URL-safe base64. For a file returned by an A2A agent, images (including SVG) and audio are also returned as `image` / `audio`; anything else is returned as `text` as is when it is readable as UTF-8.

### Binary fields inside a JSON response

A `format: binary` field inside a 2xx JSON response is uploaded to [`storage`](#storing-binary-responses-storage) when it is configured: the base64 value in the JSON is replaced with its download URL, and a resource link is added to the result for each uploaded field.

- For Swagger 2, `format: binary` or `type: file` fields.
- Nested objects and arrays are included.
- An OpenAPI 3.1 `contentMediaType` is used as the content type.
- In a very large response schema, fields beyond the search limit stay base64 (see [Very large specs](openapi.md#very-large-specs)).
- Without `storage`, or for `null` / non-base64 values, the JSON is returned unchanged.

### Example of generated tools

From a spec with one upload and one download operation:

```yaml
tools:
  - name: uploadfile
    operation: POST /files
    description: Upload a file
    binaryResponse: false
    inputSchema:
      properties:
        file:
          _meta:
            manifold:
              file: true
              fileInputHint: 'Provide the file content as a base64-encoded string, or as a URL (e.g. a presigned URL) to download the file from. For explicit control, an object may be passed instead with one of these keys: {url:"..."} ...'
          description: File to upload
          oneOf:
            - description: Base64-encoded file content, or a URL (e.g. a presigned URL) to download the file from.
              type: string
            - description: Explicit file source; provide exactly one of url/base64/text/content.
              properties:
                base64: { type: string, description: Base64-encoded file content. }
                url: { type: string, description: URL to download the file content from. }
                text: { type: string, description: Raw (non-base64-encoded) text file content. }
                content: { type: string, description: Legacy auto-detected base64 or URL content. }
                filename: { type: string, description: Filename to use for the upload. }
                contentType: { type: string, description: MIME content type to use for the upload. }
              type: object
        label:
          _meta: {}
          description: ""
          type: string
      required:
        - file
      type: object
  - name: downloadfile
    operation: GET /files/{fileId}/content
    description: Download a file
    binaryResponse: true
    inputSchema:
      properties:
        fileId:
          description: ""
          type: string
      required:
        - fileId
      type: object
```

## Downloading files from URLs (`fileFetch`)

When a URL is passed to a file input field of an OpenAPI/Swagger tool (or to an A2A `files[]` entry), Manifold downloads the file from that URL on the caller's behalf. As an SSRF countermeasure the download is checked at three layers:

- **Scheme**: only `https://` unless `allowLocal` is set.
- **Destination IP** (checked on the resolved address of every connection, so DNS names resolving to internal addresses are covered):
  - loopback, link-local (including cloud metadata endpoints such as `169.254.169.254`), unspecified, `0.0.0.0/8`, multicast and broadcast addresses are **always** refused;
  - private ranges (RFC 1918, `100.64.0.0/10`, `fc00::/7`) are refused by default, but allowed when the `SKIP_SECURE_CLIENT=true` environment variable is set. The official Docker image sets it, because inside Kubernetes signed URLs routinely point at in-cluster services (ClusterIP) and the ranges cannot practically be enumerated;
  - `deniedCIDRs` are refused regardless of `SKIP_SECURE_CLIENT`.
  - When `HTTP_PROXY` / `HTTPS_PROXY` applies, the host of the URL is checked by the same rules before it is handed to the proxy. A name the gateway's DNS cannot resolve (including no answer within 2 seconds) is let through, and the proxy resolves the address it actually connects to, so have the proxy refuse internal addresses as well.
- **Host**: `allowedHosts` (allowlist) and `deniedHosts` (denylist), checked before the request and on every redirect hop.

`SKIP_SECURE_CLIENT` also lifts every IP check for operator-configured upstream URLs (OAuth token/discovery endpoints). It never affects CIMD `client_id` URLs, which keep the full private-range block.

| Field          | Type     | Description                                                                                                                   |
| -------------- | -------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `allowLocal`   | bool     | Allow connections to any IP (including loopback) and `http://` (for testing with local stacks; default: `false`)             |
| `allowedHosts` | []string | Allowlist of hosts (hostname, or `host:port`). Empty allows all hosts (the IP checks still apply)                             |
| `deniedHosts`  | []string | Denylist of hosts (hostname, or `host:port`), applied after `allowedHosts` and on every redirect                              |
| `deniedCIDRs`  | []string | CIDR blocks the downloader must never connect to, even with `SKIP_SECURE_CLIENT=true` (e.g. an internal admin network)       |
| `maxSize`      | int64    | Maximum bytes for downloaded/base64/text content. 0 or unset defaults to 524288000 (500 MiB)                                  |

Each field can also be overridden via environment variables (`FILEFETCH_MAXSIZE`, `FILEFETCH_ALLOWLOCAL`, `FILEFETCH_ALLOWEDHOSTS`, `FILEFETCH_DENIEDHOSTS`, `FILEFETCH_DENIEDCIDRS`).

```yaml
fileFetch:
  allowLocal: false
  maxSize: 524288000 # 500MiB
  # allowedHosts:
  #   - example.com
  #   - files.example.com:8443
  # deniedHosts:
  #   - vault.internal
  # deniedCIDRs:
  #   - 10.100.0.0/16
```

## Storing binary responses (`storage`)

Stores content included in OpenAPI/Swagger tool responses (images, binaries, etc.) in external storage and returns resource links (download URLs). `format: binary` fields inside JSON responses are uploaded as well and replaced with their download URL (see [Binary fields and responses](#binary-fields-and-responses)). When unset, no storage is used.

| Field          | Type   | Description                                                                                |
| -------------- | ------ | ------------------------------------------------------------------------------------------ |
| `type`         | string | Storage type. Currently only `s3` is supported                                             |
| `hostURL`      | string | Host for download URLs. When set, resource links point at Manifold's `/media/download/{id}` on this host; when unset, they are pre-signed S3 URLs |
| `s3.bucket`    | string | S3 bucket name (required when `type: s3`)                                                  |
| `s3.keyPrefix` | string | S3 object key prefix (required when `type: s3`)                                            |

Stored objects get a file extension chosen from their content type (for example `<uuid>.pdf`); when the upstream API only reports `application/octet-stream`, the type is detected from the bytes. The extension appears in the object key, the download URL, and the resource link name, so AI agents can pick the right tool to read the downloaded file. Content whose type cannot be determined is stored without an extension. Objects stored by earlier versions (no extension) remain downloadable.

When `/media/download/{id}` is opened in a browser, images (PNG, JPEG, GIF, WebP, AVIF, and BMP), audio, video, PDF, and plain text are displayed, and everything else (HTML, SVG, and so on) is downloaded instead. This keeps scripts in a page returned by the upstream API from running on the gateway's origin.

To check the content of stored files with the guardrail, set [`guardrail.files.enabled`](guardrails.md) to `true`.

```yaml
storage:
  type: s3
  hostURL: https://manifold.example.com
  s3:
    bucket: my-bucket
    keyPrefix: manifold/media
```
