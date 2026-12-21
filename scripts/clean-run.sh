#!/usr/bin/env bash
# scripts/clean-run.sh
# Stops Awake, cleans previous runtime state and preferences, rebuilds, and launches fresh from build/.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

ASSUME_YES=0
RESET_PERMISSION=0

for arg in "$@"; do
    case "$arg" in
        -y|--yes)
            ASSUME_YES=1
            ;;
        --reset-permission)
            RESET_PERMISSION=1
            ;;
        -h|--help)
            echo "Usage: scripts/clean-run.sh [--yes] [--reset-permission]"
            exit 0
            ;;
        *)
            echo "Unknown option: $arg" >&2
            echo "Usage: scripts/clean-run.sh [--yes] [--reset-permission]" >&2
            exit 2
            ;;
    esac
done

if [[ $ASSUME_YES -ne 1 ]]; then
    echo "This will stop Awake and delete:"
    echo "  - ~/.config/awake (all saved rules and runtime state)"
    echo "  - ~/Library/Preferences/com.most-too.Awake.plist"
    if [[ $RESET_PERMISSION -eq 1 ]]; then
        echo "  - /etc/sudoers.d/awake (requires sudo)"
    fi
    read -r -p "Continue? [y/N] " reply
    if [[ ! "$reply" =~ ^[Yy]$ ]]; then
        echo "Aborted."
        exit 0
    fi
fi

cd "$PROJECT_ROOT"

echo "==> 1. Stopping running Awake instances..."
killall Awake 2>/dev/null || true

if [[ $RESET_PERMISSION -eq 1 ]]; then
    echo "==> Removing sudoers rule to test GUI permission prompt..."
    sudo rm -f /etc/sudoers.d/awake
fi

echo "==> 2. Resetting runtime state, rules, and preferences..."
rm -rf "$HOME/.config/awake" "$HOME/.config/mac-awake"
rm -f "$HOME/Library/Preferences/com.most-too.Awake.plist"

echo "==> 3. Rebuilding fresh binary and app bundle..."
make clean
make build

echo "==> 4. Launching fresh build/Awake.app..."
open build/Awake.app

echo ""
echo "========================================================"
echo "✅ Clean run complete! Awake is running from: build/Awake.app"
echo "• Default duration: 1 hour"
echo "• CLI tool: ./build/awake status"
if [[ $RESET_PERMISSION -eq 1 ]]; then
    echo "• Permission reset: Click 'Setup…' in the popover to test GUI Touch ID prompt."
fi
echo "========================================================"
