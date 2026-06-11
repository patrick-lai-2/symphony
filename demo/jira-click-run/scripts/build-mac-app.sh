#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP_NAME="Symphony Jira Demo"
BUILD_DIR="$ROOT/dist"
APP_DIR="$BUILD_DIR/$APP_NAME.app"
MACOS_DIR="$APP_DIR/Contents/MacOS"
RESOURCES_DIR="$APP_DIR/Contents/Resources"

mkdir -p "$MACOS_DIR" "$RESOURCES_DIR"
(cd "$ROOT" && go build -o "$MACOS_DIR/symphony-jira-demo" ./cmd/symphony-jira-demo)

ICONSET="$BUILD_DIR/AppIcon.iconset"
rm -rf "$ICONSET"
python3 "$ROOT/scripts/generate-icon.py" "$ICONSET"
iconutil -c icns "$ICONSET" -o "$RESOURCES_DIR/AppIcon.icns"

run_with_mise_if_needed() {
  if command -v "$1" >/dev/null 2>&1; then
    "$@"
  elif command -v mise >/dev/null 2>&1; then
    (cd "$ROOT/../../elixir" && mise exec -- "$@")
  else
    return 127
  fi
}

SYMPHONY_BIN="$ROOT/../../elixir/bin/symphony"
if [ -x "$SYMPHONY_BIN" ]; then
  cp "$SYMPHONY_BIN" "$RESOURCES_DIR/symphony"
else
  echo "Warning: $SYMPHONY_BIN not found. Build Symphony first with: cd elixir && mise exec -- mix build" >&2
fi

ERLANG_ROOT="$(run_with_mise_if_needed erl -eval 'io:format("~s", [code:root_dir()]), halt().' -noshell 2>/dev/null || true)"
if [ -n "$ERLANG_ROOT" ] && [ -d "$ERLANG_ROOT/bin" ]; then
  rm -rf "$RESOURCES_DIR/erlang"
  mkdir -p "$RESOURCES_DIR/erlang"
  (cd "$ERLANG_ROOT" && tar cf - .) | (cd "$RESOURCES_DIR/erlang" && tar xf -)
else
  echo "Warning: Erlang runtime not found. Bundled Symphony escript will require escript on the target PATH." >&2
fi

cat > "$APP_DIR/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key>
  <string>symphony-jira-demo</string>
  <key>CFBundleIdentifier</key>
  <string>com.openai.symphony.jirademo</string>
  <key>CFBundleName</key>
  <string>$APP_NAME</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>0.1.0</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
</dict>
</plist>
PLIST

echo "Built $APP_DIR"
echo "Zip it with: ditto -c -k --keepParent '$APP_DIR' '$BUILD_DIR/$APP_NAME.zip'"
