# syntax=docker/dockerfile:1
# Runner image for Node.js stdio MCP servers.
# Design sample: `manifold runner` is not implemented yet (docs/design/stdio-agent-sessions.md).
ARG MANIFOLD_VERSION=v1.28.1
FROM ghcr.io/nonchan7720/manifold:${MANIFOLD_VERSION} AS manifold

FROM node:24-trixie-slim

# Install the MCP servers at build time, so starting a process never downloads anything
# (no `npx -y` at runtime). Pin versions and bump them deliberately.
RUN npm install --global --omit=dev @modelcontextprotocol/server-filesystem@2.4.3 \
  && npm cache clean --force

# The manifold binary is static, so it runs on any base image.
COPY --from=manifold /usr/local/bin/manifold /usr/local/bin/manifold

RUN mkdir -p /var/lib/manifold/workspaces && chown node:node /var/lib/manifold/workspaces
USER node
WORKDIR /home/node

EXPOSE 8091
CMD ["manifold", "runner", "--config", "/etc/manifold/config.yaml"]
