#!/bin/sh
# Installs the maizehost CLI on macOS or Linux:
#
#   curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh
#
# Settings (environment):
#   MAIZEHOST_VERSION        a version such as 1.2.0 (default: latest)
#   MAIZEHOST_DOWNLOAD_BASE  where the release files are (default: the CLI's GitHub releases):
#                              latest    -> $BASE/latest/download/<file>
#                              a version -> $BASE/download/v<version>/<file>
#   MAIZEHOST_INSTALL_DIR    where to put the binary (default: /usr/local/bin when writable, else ~/.local/bin)
#
# Downloads maizehost_<os>_<arch>.tar.gz and checksums.txt, checks the SHA-256 and installs the binary.
# On Windows, download maizehost_windows_<arch>.zip from the releases page instead.
set -eu

REPO_RELEASES="https://github.com/tekscopes/maizehost-cli/releases"
BASE="${MAIZEHOST_DOWNLOAD_BASE:-$REPO_RELEASES}"
BASE="${BASE%/}"
VERSION="${MAIZEHOST_VERSION:-latest}"

fail() {
  echo "maizehost install: $*" >&2
  exit 1
}

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "this script installs on macOS and Linux. On Windows, download maizehost_windows_amd64.zip from $REPO_RELEASES" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "no build for this processor ($(uname -m)); builds are for amd64 and arm64" ;;
esac

if [ "$VERSION" = "latest" ]; then
  url="$BASE/latest/download"
else
  url="$BASE/download/v${VERSION#v}"
fi
file="maizehost_${os}_${arch}.tar.gz"

if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL --retry 3 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -q -O "$2" "$1"; }
else
  fail "needs curl or wget"
fi

if command -v sha256sum >/dev/null 2>&1; then
  sha() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
  sha() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
  fail "needs sha256sum or shasum to check the download"
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

echo "Downloading maizehost ($VERSION, $os/$arch)…"
fetch "$url/$file" "$tmp/$file" || fail "couldn't download $url/$file"
fetch "$url/checksums.txt" "$tmp/checksums.txt" || fail "couldn't download $url/checksums.txt"

want="$(awk -v f="$file" '$2 == f || $2 == "*"f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || fail "checksums.txt has no entry for $file"
got="$(sha "$tmp/$file")"
[ "$want" = "$got" ] || fail "the download's checksum doesn't match ($file). Nothing was installed."

tar -xzf "$tmp/$file" -C "$tmp" maizehost || fail "couldn't unpack $file"
chmod 755 "$tmp/maizehost"

dir="${MAIZEHOST_INSTALL_DIR:-}"
if [ -z "$dir" ]; then
  if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
    dir=/usr/local/bin
  else
    dir="$HOME/.local/bin"
  fi
fi
mkdir -p "$dir" || fail "couldn't make $dir"
mv -f "$tmp/maizehost" "$dir/maizehost" || fail "couldn't write $dir/maizehost"

echo "Installed $(MAIZEHOST_NO_UPDATE_CHECK=1 "$dir/maizehost" version | head -n 1) to $dir/maizehost"
case ":${PATH}:" in
  *":$dir:"*) ;;
  *)
    if [ -n "${GITHUB_PATH:-}" ]; then
      echo "$dir" >> "$GITHUB_PATH" # later steps of a GitHub Actions job find it
    fi
    echo "Add $dir to your PATH to run maizehost from anywhere, e.g.: export PATH=\"$dir:\$PATH\""
    ;;
esac
