#!/bin/sh
# Install the cpaste CLI from the latest GitHub release (Linux and macOS).
# CPASTE_RELEASE_BASE overrides the download base (testing, mirrors).
# CPASTE_INSTALL_DIR overrides the install directory.
set -eu

base="${CPASTE_RELEASE_BASE:-https://github.com/err0rgod/pastebin/releases/latest/download}"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "cpaste: unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "cpaste: unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

asset="cpaste-$os-$arch"

tmp=$(mktemp -d 2>/dev/null || mktemp -d -t cpaste)
trap 'rm -rf "$tmp"' EXIT

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    echo "cpaste: need curl or wget to download $asset" >&2
    exit 1
  fi
}

echo "Downloading $asset"
download "$base/$asset" "$tmp/cpaste"
chmod +x "$tmp/cpaste"

# Verify the checksum when a sha tool and the sums file are both there.
# Warn loudly when verification is skipped: a missing sums file is tolerated
# (mirrors may not carry it) but the skip must never be silent.
if command -v sha256sum >/dev/null 2>&1; then
  sha="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  sha="shasum -a 256"
else
  sha=""
fi

if [ -z "$sha" ]; then
  echo "cpaste: warning: no sha256sum or shasum found; skipping checksum verification" >&2
elif ! download "$base/sha256sums.txt" "$tmp/sums" 2>/dev/null; then
  echo "cpaste: warning: could not download sha256sums.txt; skipping checksum verification" >&2
else
  want=$(awk -v f="$asset" '{ sub(/^\*/, "", $2) } $2 == f { print $1 }' "$tmp/sums")
  got=$($sha "$tmp/cpaste" | awk '{ print $1 }')
  if [ -z "$want" ]; then
    echo "cpaste: $asset is not in sha256sums.txt" >&2
    exit 1
  fi
  if [ "$want" != "$got" ]; then
    echo "cpaste: checksum mismatch for $asset" >&2
    exit 1
  fi
  echo "Checksum verified"
fi

if [ "${CPASTE_INSTALL_DIR:-auto}" = auto ]; then
  if [ -w /usr/local/bin ]; then
    dir=/usr/local/bin
    sudo=""
  elif command -v sudo >/dev/null 2>&1; then
    dir=/usr/local/bin
    sudo="sudo"
  else
    dir="$HOME/.local/bin"
    mkdir -p "$dir"
    sudo=""
  fi
else
  dir="$CPASTE_INSTALL_DIR"
  mkdir -p "$dir"
  sudo=""
fi

$sudo cp "$tmp/cpaste" "$dir/cpaste"
echo "Installed $dir/cpaste"

case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "Note: $dir is not in your PATH. Add it to run cpaste from anywhere." ;;
esac

"$dir/cpaste" --version
