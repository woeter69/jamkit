#!/bin/sh
set -eu

repo_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tool_dir="$repo_dir/.tooling/bin"
mkdir -p "$tool_dir"

GOBIN="$tool_dir" go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
cd "$repo_dir/backend"
"$tool_dir/sqlc" generate
