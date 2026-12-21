#!/usr/bin/env bash
set -euo pipefail

require_universal=0
if [[ "${1:-}" == "--require-universal" ]]; then
    require_universal=1
    shift
fi

if [[ $# -ne 3 ]]; then
    echo "usage: verify-macos-target.sh [--require-universal] APP_EXECUTABLE CLI_EXECUTABLE INFO_PLIST" >&2
    exit 2
fi

app_executable=$1
cli_executable=$2
info_plist=$3
expected_minimum="12.0"

verify_binary() {
    local label=$1
    local binary=$2
    local archs
    archs=$(lipo -archs "$binary")

    if [[ $require_universal -eq 1 ]]; then
        if [[ " $archs " != *" arm64 "* ]] || [[ " $archs " != *" x86_64 "* ]]; then
            echo "ERROR: $label architectures are '$archs'; expected universal (arm64 x86_64)" >&2
            exit 1
        fi
    fi

    for arch in $archs; do
        local actual
        actual=$(otool -arch "$arch" -l "$binary" | awk '
            $1 == "cmd" && $2 == "LC_BUILD_VERSION" { build_version = 1; next }
            build_version && $1 == "minos" { print $2; exit }
        ')
        if [[ "$actual" != "$expected_minimum" ]]; then
            echo "ERROR: $label ($arch) minimum is '$actual'; expected macOS $expected_minimum" >&2
            exit 1
        fi
    done
}

verify_binary "app" "$app_executable"
verify_binary "cli" "$cli_executable"

plist_minimum=$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' "$info_plist")
if [[ "$plist_minimum" != "$expected_minimum" ]]; then
    echo "ERROR: Info.plist minimum is '$plist_minimum'; expected macOS $expected_minimum" >&2
    exit 1
fi

app_archs=$(lipo -archs "$app_executable")
cli_archs=$(lipo -archs "$cli_executable")
echo "macOS deployment target verified: app ($app_archs), CLI ($cli_archs), and Info.plist all require $expected_minimum or later."
