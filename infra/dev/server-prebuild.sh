#!/bin/sh
# Runs in the server container of `make dev` before each build (air's pre_cmd).
# The source tree is mounted read-only, so the two directories the server writes
# to or needs Linux builds of are volumes; this brings them up to date.
set -e

# Static files: the server builds CSS and JS into dist/ and caches compressed
# copies next to the files it serves.
cp -a /mnt/static/. pkg/static/files/

# node_modules: the image's Linux install, in place of the host's (which may
# hold macOS binaries). Copied again only when the image has a new lockfile.
if ! cmp -s /opt/frontend/package-lock.json frontend/node_modules/.dev-lock; then
	echo "refreshing frontend/node_modules from the dev image"
	find frontend/node_modules -mindepth 1 -delete
	cp -a /opt/frontend/node_modules/. frontend/node_modules/
	cp /opt/frontend/package-lock.json frontend/node_modules/.dev-lock
fi
