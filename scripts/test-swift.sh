#!/bin/sh
set -eu

repo_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$repo_dir/.tooling"
export CLANG_MODULE_CACHE_PATH="${CLANG_MODULE_CACHE_PATH:-$repo_dir/.tooling/swift-module-cache}"
export SWIFTPM_MODULECACHE_OVERRIDE="${SWIFTPM_MODULECACHE_OVERRIDE:-$repo_dir/.tooling/swift-module-cache}"
export GOCACHE="${GOCACHE:-$repo_dir/.tooling/go-cache}"
export GOMODCACHE="${GOMODCACHE:-$repo_dir/.tooling/go-mod}"
report=""
expect_report=false
for argument in "$@"; do
    if "$expect_report"; then
        report="$argument"
        expect_report=false
    elif [ "$argument" = --xunit-output ]; then
        expect_report=true
    else
        case "$argument" in --xunit-output=*) report=${argument#--xunit-output=} ;; esac
    fi
done
if [ -z "$report" ]; then
    report="$repo_dir/apple/.build/swift-tests.xml"
    set -- --xunit-output "$report" "$@"
fi
# Do not let an old passing report stand in for an aborted or missing new run.
rm -f -- "$report"
(
    cd "$repo_dir/backend"
    go build -o "$repo_dir/.tooling/jamkit-swift-fixture" ./internal/transport/testdata/swiftfixture
    go build -o "$repo_dir/.tooling/jamkit-client-fixture" ./internal/transport/testdata/androidfixture
    go build -o "$repo_dir/.tooling/jamkit-swift-server" ./cmd/server
    go build -o "$repo_dir/.tooling/jamkit-devcredentials" ./cmd/devcredentials
)
export JAMKIT_SWIFT_FIXTURE="$repo_dir/.tooling/jamkit-swift-fixture"
export JAMKIT_SWIFT_NETWORK_FIXTURE="$repo_dir/.tooling/jamkit-client-fixture"
export JAMKIT_SWIFT_SERVER="$repo_dir/.tooling/jamkit-swift-server"
export JAMKIT_SWIFT_DEVCREDENTIALS="$repo_dir/.tooling/jamkit-devcredentials"
if [ -n "${JAMKIT_SWIFT_BUILD_SYSTEM:-}" ]; then
    swift test --build-system "$JAMKIT_SWIFT_BUILD_SYSTEM" --cache-path "$repo_dir/.tooling/swift-cache" --config-path "$repo_dir/.tooling/swift-config" --security-path "$repo_dir/.tooling/swift-security" --package-path "$repo_dir/apple" --jobs 2 --disable-swift-testing --parallel --num-workers 2 "$@"
else
    swift test --cache-path "$repo_dir/.tooling/swift-cache" --config-path "$repo_dir/.tooling/swift-config" --security-path "$repo_dir/.tooling/swift-security" --package-path "$repo_dir/apple" --jobs 2 --disable-swift-testing --parallel --num-workers 2 "$@"
fi
swift "$repo_dir/scripts/check-swift-tests.swift" "$report" 1
