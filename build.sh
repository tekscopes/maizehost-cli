#!/usr/bin/env bash
# Builds the maizehost CLI for every platform we ship, as release files in cli/dist/:
#
#   maizehost_<os>_<arch>.tar.gz   (macOS, Linux; the binary inside is named maizehost)
#   maizehost_<os>_<arch>.zip      (Windows; the binary inside is named maizehost.exe)
#   checksums.txt                  (SHA-256 of each archive, as sha256sum writes it)
#
# File names carry no version, so "latest" download links stay stable; the version is set inside the binary
# (maizehost version). Static binaries, no CGO.
#
# Usage: cli/build.sh <version>      e.g. cli/build.sh 1.2.0
set -euo pipefail

version="${1:-}"
if [ -z "$version" ]; then
  echo "Usage: cli/build.sh <version>   (e.g. 1.2.0)" >&2
  exit 2
fi
version="${version#v}"

cd "$(dirname "$0")"
dist="$(pwd)/dist"
rm -rf "$dist"
mkdir -p "$dist"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

targets="darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64"
for target in $targets; do
  os="${target%/*}"
  arch="${target#*/}"
  name="maizehost_${os}_${arch}"
  bin="maizehost"
  [ "$os" = "windows" ] && bin="maizehost.exe"
  mkdir -p "$stage/$name"
  echo "building $name ($version)"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=${version}" -o "$stage/$name/$bin" .
  if [ "$os" = "windows" ]; then
    (cd "$stage/$name" && zip -q -X "$dist/$name.zip" "$bin")
  else
    tar -C "$stage/$name" -czf "$dist/$name.tar.gz" "$bin"
  fi
done

cd "$dist"
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum -- *.tar.gz *.zip > checksums.txt
else
  shasum -a 256 -- *.tar.gz *.zip > checksums.txt
fi
echo "done: $(pwd)"
cat checksums.txt
