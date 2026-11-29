#!/bin/sh
set -eu

repo_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
export CLANG_MODULE_CACHE_PATH="${CLANG_MODULE_CACHE_PATH:-$repo_dir/.tooling/swift-module-cache}"
export SWIFTPM_MODULECACHE_OVERRIDE="${SWIFTPM_MODULECACHE_OVERRIDE:-$repo_dir/.tooling/swift-module-cache}"
if command -v buf >/dev/null 2>&1; then
    buf_bin=$(command -v buf)
else
    buf_bin="$repo_dir/.tooling/bin/buf"
fi
swift_build() {
    if [ -n "${JAMKIT_SWIFT_BUILD_SYSTEM:-}" ]; then
        swift build --build-system "$JAMKIT_SWIFT_BUILD_SYSTEM" --cache-path "$repo_dir/.tooling/swift-cache" --config-path "$repo_dir/.tooling/swift-config" --security-path "$repo_dir/.tooling/swift-security" "$@"
    else
        swift build --cache-path "$repo_dir/.tooling/swift-cache" --config-path "$repo_dir/.tooling/swift-config" --security-path "$repo_dir/.tooling/swift-security" "$@"
    fi
}
swift_build --package-path "$repo_dir/apple" --product protoc-gen-swift --jobs 2
swift_build --package-path "$repo_dir/apple" --product protoc-gen-grpc-swift-2 --jobs 2
swift_bin=$(swift_build --package-path "$repo_dir/apple" --show-bin-path)
cd "$repo_dir"
PATH="$swift_bin:$PATH" "$buf_bin" lint
PATH="$swift_bin:$PATH" "$buf_bin" generate --template buf.gen.swift.yaml
