# Manifold

**One interface. Many connections. Manifold.**

[![CI](https://github.com/nonchan7720/manifold/actions/workflows/ci.yaml/badge.svg)](https://github.com/nonchan7720/manifold/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/nonchan7720/manifold)](https://github.com/nonchan7720/manifold/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

English | [日本語](README_ja.md)

Manifold is a gateway that acts as a single MCP server in front of many backends: external MCP servers, OpenAPI / Swagger REST APIs, and A2A agents. An MCP client connects to Manifold and uses every backend as MCP tools.

```mermaid
flowchart TD
    client["MCP Client"] --> manifold["Manifold<br/>(this server)"]
    manifold --> mcp["External MCP Servers"]
    manifold --> rest["OpenAPI / Swagger<br/>REST API Servers"]
    manifold --> a2a["A2A Agents"]
```

## Features

**Connect backends**

- **OpenAPI / Swagger → MCP**: Generate MCP tools from OpenAPI 3.x / Swagger 2.x specs ([OpenAPI / Swagger backends](docs/openapi.md))
- **Static tool catalog**: Inspect the generated tools before starting the gateway, start from a committed, diffable file, and detect breaking upstream changes with [oasdiff](https://github.com/oasdiff/oasdiff) ([Static tool catalog](docs/openapi-cli.md))
- **MCP backends**: Relay the tools and prompts of external MCP servers, including [MCP Apps](https://modelcontextprotocol.io/docs/extensions/apps) UIs ([MCP backends](docs/mcp-backends.md))
- **Skills over MCP**: Serves [Agent Skills](https://agentskills.io/) declared in an OpenAPI spec (`x-mcp.skills`) as `skill://` resources with the [Skills extension](https://modelcontextprotocol.io/seps/2640-skills-extension) (`io.modelcontextprotocol/skills`, SEP-2640), with tool names rendered from `operationId`s, and passes the skills of MCP backends through ([Skills over MCP](docs/openapi.md#skills-over-mcp-x-mcpskills))
- **A2A agents**: Expose the skills of an [A2A (Agent2Agent)](https://a2a-protocol.org/) agent as MCP tools ([A2A agents](docs/a2a-agents.md))

**Shape the tools**

- **Tool selection and renaming**: Expose only the tools you need, under the names and descriptions you choose ([Choosing which tools to expose](docs/tool-selection.md))
- **Result filtering**: Let the agent pass a [JMESPath](https://jmespath.org/) expression and get back only the fields it selects ([Filtering tool results](docs/result-filter.md))
- **Files**: Accept file arguments as base64 or a URL, and return binary responses as download URLs (resource links) backed by S3 ([File inputs and binary responses](docs/files.md))

**Secure and observe**

- **Authentication**: Built-in OAuth 2.1 server with PKCE. Downstream clients register through DCR or CIMD. Backends are authenticated with a static header, OAuth 2.0, token exchange, or a Google service account ([Authentication](docs/authentication.md), [Downstream client registration](docs/oauth-clients.md))
- **Tool authorization**: Decide which tools each caller may use with an OPA sidecar ([Tool authorization](docs/authorization.md))
- **Guardrails**: Inspect tool arguments and results with an external guardrail ([Guardrails](docs/guardrails.md))
- **Audit log**: Write one JSON line per tool call ([Audit log](docs/audit-log.md))
- **Tool-call metrics to a queue**: Asynchronously ship one event per `tools/call` (status, error message, latency) to Amazon SQS or Redis Streams ([Tool-call metrics](docs/tool-metrics.md))
- **OpenTelemetry**: Export traces, metrics, and logs over OTLP, or expose Prometheus metrics ([Observability](docs/observability.md))

**Operate**

- **Selectable store**: Keep sessions and tokens in memory (default), Redis, or SQLite ([Configuration](docs/configuration.md))
- **Multiple replicas**: Rolling updates and autoscaling on Kubernetes ([Running on Kubernetes](docs/kubernetes.md))

## Quick start

### 1. Install

Pick one of the following. The prebuilt binary and the Docker image need nothing else.

- **Binary**: download the latest binary from [Releases](https://github.com/nonchan7720/manifold/releases).
- **Docker**: `docker pull ghcr.io/nonchan7720/manifold:latest`
- **From source** (Go 1.27.5+):

  ```bash
  git clone https://github.com/nonchan7720/manifold.git
  cd manifold
  go build -o manifold .
  ```

### 2. Write a config file

Put a `config.yaml` in the current directory. This one turns the public Swagger Petstore API into MCP tools:

```yaml
gateway:
  port: 9999

mcpServers:
  petstore:
    description: Swagger Petstore sample API
    spec: https://petstore3.swagger.io/api/v3/openapi.json
    baseURL: https://petstore3.swagger.io/api/v3
```

With no store configured, sessions and OAuth tokens are kept in memory and lost on restart. To keep them, configure `sqlite` or `redis` together with `gateway.encryptKey` (see [Configuration](docs/configuration.md)).

### 3. Start the gateway

```bash
# Run the binary
manifold gateway

# Specify a config file explicitly (-c / --config, config name without extension)
manifold gateway -c config

# Run from source
go run main.go gateway

# Docker (working directory is /home/nonroot)
docker run -p 9999:9999 \
  -v $(pwd)/config.yaml:/home/nonroot/config.yaml \
  ghcr.io/nonchan7720/manifold:latest
```

### 4. Connect a client

Each server is served over Streamable HTTP at `/mcp/{server_name}`. A request to it must carry a Bearer token (WebMCP `transport: reverse` servers identify the caller by pairing or an `identity` profile instead, which decides whether a token is needed; see [Authentication](docs/authentication.md)). By default Manifold only checks that the token is present and passes it on to an OpenAPI backend like this one. The Petstore API needs no authentication, so any value works. With [Claude Code](https://claude.com/claude-code), for example:

```bash
claude mcp add --transport http petstore http://localhost:9999/mcp/petstore \
  --header "Authorization: Bearer dummy"
```

To authenticate against a real backend, see [Authentication](docs/authentication.md). List the registered servers with:

```bash
curl http://localhost:9999/mcp/list
```

More ready-to-run configurations (MCP backends, A2A agents, OAuth, OPA) are in [`examples/`](examples/).

## Documentation

The details live under [`docs/`](docs/), one page per topic.

| Topic | What it covers |
| ----- | -------------- |
| **Getting started** | |
| [Configuration](docs/configuration.md) | Where the config file lives, environment variable expansion, splitting it with `include`, grouping servers with `service`, and the reference for `gateway`, `mcpServers.<name>`, and the session store |
| [HTTP endpoints](docs/http-endpoints.md) | Every endpoint the gateway serves |
| [Examples](examples/) | Ready-to-run configurations |
| **Backends** | |
| [OpenAPI / Swagger backends](docs/openapi.md) | Connecting a REST API, how operations become tools, prompts, Skills over MCP (`x-mcp.skills`), periodic spec refresh |
| [Static tool catalog](docs/openapi-cli.md) | `manifold openapi tools` / `generate` / `validate` / `dry-run` / `diff`, starting from a committed file (`tools.file`), CI checks |
| [MCP backends](docs/mcp-backends.md) | Proxying `http` / `stdio` MCP servers, prompts, MCP Apps, skills |
| [A2A agents](docs/a2a-agents.md) | Exposing Agent Card skills as tools, attaching agents to a service |
| [WebMCP reverse gateway](docs/design/webmcp-reverse-gateway.md) | Calling WebMCP tools that live in a browser tab (design document; see also the [browser extension](tools/extension/README.md)) |
| **Tools** | |
| [Choosing which tools to expose](docs/tool-selection.md) | `tools.include` / `exclude` / `overrides` |
| [Filtering tool results](docs/result-filter.md) | Letting the agent select result fields with JMESPath (`tools.resultFilter`) |
| [File inputs and binary responses](docs/files.md) | File arguments, URL downloads (`fileFetch`), resource links (`storage`) |
| **Security** | |
| [Authentication](docs/authentication.md) | Backend authentication (`authValue` / `oauth2` / `tokenExchange` / `googleServiceAccount`) and JWT verification at the gateway (`auth.jwt`) |
| [Downstream client registration](docs/oauth-clients.md) | DCR, client ID metadata documents (CIMD), mapping downstream clients to upstream clients |
| [Tool authorization](docs/authorization.md) | Per-caller authorization of tools with an OPA sidecar (`authz`) |
| [Guardrails](docs/guardrails.md) | Inspecting tool arguments and results (`guardrail`) |
| [Audit log](docs/audit-log.md) | One JSON line per tool call (`audit`) |
| [Tool-call metrics](docs/tool-metrics.md) | One event per tool call, shipped to Amazon SQS or Redis Streams (`toolMetrics`) |
| **Operations** | |
| [Running on Kubernetes / multiple replicas](docs/kubernetes.md) | Checklist for replicas, probes, graceful shutdown, autoscaling |
| [Observability](docs/observability.md) | OpenTelemetry traces, metrics, and logs (`telemetry`) |
| [Upgrade notes](docs/upgrading.md) | What to check before upgrading, during a rolling update, and before rolling back |
| **Design documents** | |
| [Upstream CIMD](docs/cimd/upstream-cimd.md) | Identifying Manifold to an upstream MCP server with a client ID metadata document |
| [`docs/design/`](docs/design/) | Background and decisions behind individual features |

Upgrading from an earlier version? Check the [upgrade notes](docs/upgrading.md) first.

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to set up a development environment and submit changes.

### Docker Compose

Start a development environment that includes Redis:

```bash
docker compose up -d
```

### Test

The ConfigMap spec-loading tests use [envtest](https://book.kubebuilder.io/reference/envtest.html), which needs a `kube-apiserver`/`etcd` binary set fetched via `setup-envtest`. Run `mise install` once (`setup-envtest` is declared in [`mise.toml`](mise.toml)). `make test` downloads the binaries before running the tests, and the tests find them in setup-envtest's default location without `KUBEBUILDER_ASSETS`. If you run `go test` directly, fetch them once first with `setup-envtest use 1.36.2`; the tests fail if they are missing.

```bash
make test
```

### End-to-end (runn)

`make runn` builds the gateway, starts OPA and a stub Petstore API, and runs the [runn](https://github.com/k1LoW/runn) runbooks in [`tests/runn/`](tests/runn/) that check tool filtering, tool authorization, the protocol edge cases and the audit log together. runn comes from `mise install` (`runn` in [`mise.toml`](mise.toml)). CI runs it on every pull request.

### Upgrade tests

`make upgrade`, `make upgrade-kubernetes` and `make upgrade-webmcp` run the latest release and the working tree side by side, and fail when someone who upgrades would notice a difference that is not listed as intended (see [`tests/upgrade/`](tests/upgrade/README.md)). CI runs them on every release pull request.

### Lint

```bash
make lint
```

## Why "Manifold"?

The name **Manifold** comes from an engine's **intake manifold**.

An intake manifold is the component that distributes air and fuel evenly and efficiently from a single inlet to multiple cylinders. We named this project **Manifold** because its structure is similar.

| Engine manifold        | This project                         |
| ---------------------- | ------------------------------------ |
| Single inlet           | Requests from MCP clients            |
| Distribution / routing | Protocol conversion / routing        |
| To multiple cylinders  | To multiple external MCP / REST APIs |

## Inspiration

This project is inspired by the **Agent / MCP Gateway** of [LiteLLM](https://github.com/BerriAI/litellm).

Just as LiteLLM's MCP Gateway provides a unified access point to multiple MCP servers, Manifold aims to be a gateway that connects a single MCP interface to many MCP servers / REST APIs.

## License

MIT License

## Support

If this project is useful to you, you can support its development via [GitHub Sponsors](https://github.com/sponsors/nonchan7720).
