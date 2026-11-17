#!/bin/sh
# Installs bm and branchmem from the latest release.
#   curl -fsSL https://raw.githubusercontent.com/blackmammoth/branchmem/main/install.sh | sh
# BM_INSTALL_DIR changes where they go (default ~/.local/bin).
set -eu

repo="blackmammoth/branchmem"
dir="${BM_INSTALL_DIR:-$HOME/.local/bin}"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "✗ Unsupported system: $(uname -s). On Windows, use install.ps1." >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "✗ Unsupported CPU: $(uname -m)." >&2; exit 1 ;;
esac

if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL "$1" -o "$2"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -q "$1" -O "$2"; }
else
  echo "✗ Install curl or wget first." >&2; exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
name="branchmem_${os}_${arch}.tar.gz"
base="${BM_DOWNLOAD_URL:-https://github.com/$repo/releases/latest/download}"
fetch "$base/$name" "$tmp/$name"
fetch "$base/checksums.txt" "$tmp/checksums.txt"

want="$(grep " $name\$" "$tmp/checksums.txt" | cut -d' ' -f1)"
if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$tmp/$name" | cut -d' ' -f1)"
else
  got="$(shasum -a 256 "$tmp/$name" | cut -d' ' -f1)"
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
  echo "✗ Checksum mismatch for $name. Nothing was installed." >&2; exit 1
fi

tar -xzf "$tmp/$name" -C "$tmp"
mkdir -p "$dir"
for b in bm branchmem; do
  mv -f "$tmp/$b" "$dir/$b"
  chmod 755 "$dir/$b"
done

echo "✓ Installed bm $("$dir/bm" --version | sed 's/^bm version //') to $dir"
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "  Add it to your PATH: export PATH=\"$dir:\$PATH\"" ;;
esac
echo "  Run bm inside any git repo to start."
