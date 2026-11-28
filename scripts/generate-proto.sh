#!/bin/sh
set -eu

repo_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tool_dir="$repo_dir/.tooling/bin"
mkdir -p "$tool_dir"

GOBIN="$tool_dir" go install github.com/bufbuild/buf/cmd/buf@v1.75.0
GOBIN="$tool_dir" go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
GOBIN="$tool_dir" go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

cd "$repo_dir"
PATH="$tool_dir:$PATH" "$tool_dir/buf" lint
PATH="$tool_dir:$PATH" "$tool_dir/buf" generate
