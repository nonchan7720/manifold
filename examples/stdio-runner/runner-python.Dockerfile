# syntax=docker/dockerfile:1
# Runner image for Python stdio MCP servers.
# Design sample: `manifold runner` is not implemented yet (docs/design/stdio-agent-sessions.md).
ARG MANIFOLD_VERSION=v1.28.1
FROM ghcr.io/nonchan7720/manifold:${MANIFOLD_VERSION} AS manifold

FROM python:3.13-slim-trixie

# mcp-server-git shells out to git.
RUN apt-get update \
  && apt-get install --yes --no-install-recommends git \
  && rm -rf /var/lib/apt/lists/*

# Install the MCP servers at build time (no `uvx` at runtime). Pin versions.
RUN pip install --no-cache-dir mcp-server-git==2026.12.11

COPY --from=manifold /usr/local/bin/manifold /usr/local/bin/manifold

RUN useradd --create-home --uid 10001 runner \
  && mkdir -p /var/lib/manifold/workspaces \
  && chown runner:runner /var/lib/manifold/workspaces
USER runner
WORKDIR /home/runner

EXPOSE 8091
CMD ["manifold", "runner", "--config", "/etc/manifold/config.yaml"]
