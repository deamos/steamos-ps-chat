#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

make build-daemon
pnpm run build

STAGE_DIR="$(mktemp -d)"
trap 'rm -rf "$STAGE_DIR"' EXIT

PLUGIN_DIR="$STAGE_DIR/ps5-chat"
mkdir -p "$PLUGIN_DIR/dist" "$PLUGIN_DIR/bin"

cp plugin.json package.json main.py "$PLUGIN_DIR/"
cp dist/index.js "$PLUGIN_DIR/dist/index.js"
cp bin/ps5-chat-daemon "$PLUGIN_DIR/bin/ps5-chat-daemon"
chmod +x "$PLUGIN_DIR/bin/ps5-chat-daemon"

OUT_ZIP="$ROOT_DIR/ps5-chat-linux-x86_64.zip"
rm -f "$OUT_ZIP" "${OUT_ZIP}.sha256"

(cd "$STAGE_DIR" && python3 -m zipfile -c "$OUT_ZIP" ps5-chat)
sha256sum "$OUT_ZIP" > "${OUT_ZIP}.sha256"
echo "Packaged: $OUT_ZIP"
cat "${OUT_ZIP}.sha256"
