# Development image for `make dev`: the Go toolchain, air and node, with no
# source in it. docker-compose.dev.yml mounts the repository at /app and air
# rebuilds and restarts the binary there when a Go file changes.
# Build context is the repository root.

# --- front-end dependencies, installed for Linux ---
# The repository's own frontend/node_modules may hold macOS binaries (esbuild),
# so the container gets its own copy; infra/dev/server-prebuild.sh puts it in place.
FROM node:22-bookworm-slim AS frontend
WORKDIR /opt/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund

FROM golang:1.27.4-bookworm
# Keep in step with ./bin/air (see readme.md).
RUN go install github.com/air-verse/air@v1.61.7
# With RUN_ENV=DEV the server rebuilds the CSS and the Vue app by running node.
COPY --from=frontend /usr/local/bin/node /usr/local/bin/node
COPY --from=frontend /opt/frontend /opt/frontend
WORKDIR /app
