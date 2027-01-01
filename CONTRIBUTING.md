# Contributing to Manifold

Thank you for your interest in contributing to Manifold! Contributions of all kinds are welcome: bug reports, feature requests, documentation improvements, and code changes.

日本語での Issue / Pull Request も歓迎します。

## Getting started

### Prerequisites

- Go 1.27.5+ (see the `go` directive in [`go.mod`](go.mod))
- Docker / Docker Compose (for Redis and integration tests)
- [golangci-lint](https://golangci-lint.run/) (for linting)
- [setup-envtest](https://book.kubebuilder.io/reference/envtest.html) (for the Kubernetes integration tests)
- [buf](https://buf.build/) and [protoc-gen-go](https://pkg.go.dev/google.golang.org/protobuf/cmd/protoc-gen-go) (for the `.proto` schemas under `proto/`)

These tools are declared in [`mise.toml`](mise.toml), so `mise install` installs all of them.

### Setup

```bash
git clone https://github.com/nonchan7720/manifold.git
cd manifold

# Start dependencies (Redis, etc.)
docker compose up -d

# Run the gateway from source
go run main.go gateway
```

### Running tests

```bash
mkdir -p coverage
make test
```

The ConfigMap spec-loading tests run against a real `kube-apiserver` and `etcd` via [envtest](https://book.kubebuilder.io/reference/envtest.html). `make test` downloads these binaries with `setup-envtest` before running the tests, and the tests find them in setup-envtest's default location without `KUBEBUILDER_ASSETS`. If you run `go test` directly, fetch the binaries once first with `setup-envtest use 1.36.2`; the tests fail if they are missing.

CI runs the tests with the race detector. When you change concurrent code, run them the same way (it needs cgo and a C compiler):

```bash
make test GOTESTFLAGS=-race
```

The tests also check the documentation: the YAML examples must not contain keys the configuration does not have, and the relative links and heading anchors must exist.

### End-to-end tests (runn)

```bash
make runn
```

`make runn` builds the gateway, starts OPA and a stub Petstore API, and runs the [runn](https://github.com/k1LoW/runn) runbooks in [`tests/runn/`](tests/runn/) that check tool filtering, tool authorization, the protocol edge cases and the audit log together. runn comes from `mise install` (`runn` in [`mise.toml`](mise.toml)). CI runs it on every pull request.

### Upgrade tests

```bash
make upgrade              # the gateway, with emulated AWS services and an OpenTelemetry Collector
make upgrade-kubernetes   # a rolling update and a rollback in a k3d cluster
make upgrade-webmcp       # the browser extension with the gateway
```

These compare the working tree with the latest release: responses, logins, stored data, and the browser extension with the gateway of the other version. CI runs them on every release pull request. An intended difference has to be listed in [`tests/upgrade/known_changes_test.go`](tests/upgrade/known_changes_test.go), so if you change what an existing user sees, run `make upgrade` and add it there. See [`tests/upgrade/README.md`](tests/upgrade/README.md).

### Linting

```bash
make lint            # golangci-lint
make lint-workflows  # actionlint and zizmor, when you change .github/workflows
```

### Protocol Buffers

Message schemas live under `proto/`, and the Go code generated from them is committed under `pkg/proto`. After editing a `.proto` file, regenerate and check it:

```bash
make proto           # regenerate pkg/proto
make proto-lint      # buf lint
make proto-breaking  # buf breaking against origin/main
```

CI runs both lint and tests on every pull request, so running them locally first saves a round trip.

### Dependency graph (optional)

[depgraph](https://github.com/nonchan7720/depgraph) checks the import graph (cycles, layer violations, duplicated or unused code) against [`.depgraph.yml`](.depgraph.yml). It is installed by `mise install` (pinned in [`mise.toml`](mise.toml)), and CI fails a pull request with findings of severity `warn` or higher (the `depgraph` job of [`ci.yaml`](.github/workflows/ci.yaml)). Run the same check locally with:

```bash
mise run depgraph:ci
```

While you edit:

```bash
# Neo4j for depgraph (compose.yaml's "depgraph" profile; `docker compose up -d` does not start it)
mise run neo4j

# Scan, then keep the graph up to date while you edit (UI: http://127.0.0.1:27777)
mise run depgraph:watch
```

`watch` also rewrites the `<!-- depgraph:start -->` section of `CLAUDE.md`. For Claude Code, [`.claude/settings.json`](.claude/settings.json) adds what changed in the findings at every prompt (through `mise exec`, so the `[env]` of `mise.toml` applies) and enables the depgraph plugin for `/depgraph:setup` and `/depgraph:fix` (Claude Code asks you to trust the marketplace the first time; its hooks stay quiet because this repository runs them itself), and [`.claude/gate.yaml`](.claude/gate.yaml) ([claude-hook-gate](https://github.com/nonchan7720/claude-hook-gate)) adds the summary at session start and fails an edit that adds new findings. Without depgraph or a running Neo4j they do nothing.

## How to contribute

### Reporting bugs

Open a [bug report](https://github.com/nonchan7720/manifold/issues/new?template=bug_report.yml) with:

- What you expected to happen and what actually happened
- Steps to reproduce (a minimal `config.yaml` helps a lot — **remove any secrets first**)
- Manifold version, OS, and how you run it (binary / Docker / source)

For security vulnerabilities, please do **not** open a public issue — see [SECURITY.md](SECURITY.md).

### Suggesting features

Open a [feature request](https://github.com/nonchan7720/manifold/issues/new?template=feature_request.yml). Describing the use case (what you are trying to achieve, not just the solution you have in mind) makes it much easier to discuss.

### Submitting pull requests

1. Fork the repository and create a branch from `main`.
2. Make your changes. Please add or update tests for behavior changes.
3. Run `make test` and `make lint` locally.
4. Open a pull request against `main`.

Notes:

- **PR titles must follow [Conventional Commits](https://www.conventionalcommits.org/)** (e.g. `feat: add healthz path`, `fix: handle empty spec URL`). This is enforced by CI and drives automated releases via release-please.
  - Common types: `feat`, `fix`, `docs`, `refactor`, `test`, `ci`, `chore`
- Keep pull requests focused — one logical change per PR is easier to review.
- For large changes or new features, consider opening an issue first to discuss the direction before investing significant effort.

## Release process

Releases are automated with [release-please](https://github.com/googleapis/release-please) and [GoReleaser](https://goreleaser.com/). Merged PRs with `feat:` / `fix:` titles are collected into a release PR; merging that release PR publishes a new version and updates the [CHANGELOG](CHANGELOG.md). You do not need to touch version numbers or the changelog manually.

## Code of Conduct

This project follows the [Code of Conduct](CODE_OF_CONDUCT.md). By participating, you are expected to uphold it.

## License

By contributing, you agree that your contributions will be licensed under the [MIT License](LICENSE).
