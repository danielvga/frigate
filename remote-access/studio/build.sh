#!/bin/sh
# Builds Comodoro Studio for macOS (.app), Windows (.exe) and Linux.
# Usage: ./build.sh [version]
set -eu
cd "$(dirname "$0")"
VERSION="${1:-0.1.0}"
OUT=dist
rm -rf "$OUT" && mkdir -p "$OUT"

go test ./...

for ARCH in arm64 amd64; do
  APP="$OUT/mac-$ARCH/Comodoro Studio.app"
  mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
  CGO_ENABLED=0 GOOS=darwin GOARCH=$ARCH go build -trimpath -ldflags "-s -w" -o "$APP/Contents/MacOS/comodoro-studio" .
  sed "s/VERSION/$VERSION/g" packaging/Info.plist > "$APP/Contents/Info.plist"
  [ -f packaging/AppIcon.icns ] && cp packaging/AppIcon.icns "$APP/Contents/Resources/"
  (cd "$OUT/mac-$ARCH" && zip -qry "../ComodoroStudio-$VERSION-mac-$ARCH.zip" "Comodoro Studio.app")
done

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o "$OUT/ComodoroStudio-$VERSION-windows.exe" .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$OUT/comodoro-studio-$VERSION-linux-amd64" .
ls -la "$OUT"
