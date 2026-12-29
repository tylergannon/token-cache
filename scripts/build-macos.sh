#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export GOWORK=off
export GOTOOLCHAIN=go1.27.5
case "${1:-}" in
  "") output=macos ;;
  axi-proof) output=macos-axi-proof ;;
  *) printf 'Usage: %s [axi-proof]\n' "$0" >&2; exit 2 ;;
esac
export MISE_TRUSTED_CONFIG_PATHS="$PWD/native/build/$output/.sdk"
skgo plugin restore
if [ "$output" = macos ]; then
  skgo plugin native-shell build --platform macos
else
  skgo plugin native-shell build --platform macos --preset axi-proof
fi
product="$PWD/native/build/$output/DerivedData/Build/Products/Debug/TokenCache.app"
test -x "$product/Contents/MacOS/TokenCache"
printf 'Built %s\n' "$product"
