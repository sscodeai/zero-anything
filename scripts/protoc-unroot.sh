#!/usr/bin/env bash
# Install protoc without root, under ~/tools.
#
# goctl rpc protoc shells out to a literal `protoc` binary on PATH. buf 1.76 has no `protoc`
# subcommand, so "just use buf" does not work: without a real protoc the entire go-zero rpc
# project generator is unavailable. apt needs root; dpkg-deb -x does not. The binary is built
# against libprotoc/libprotobuf SONAMEs that are not on the system either, so both libraries
# come out of their own packages and a wrapper sets LD_LIBRARY_PATH.
set -euo pipefail
TOOLS="${PROTOC_TOOLS:-$HOME/tools}"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

cd "$TMP" || exit 1
apt-get download protobuf-compiler libprotoc32 libprotobuf32 2>&1 | grep -E "^Get|E:" || true

for deb in *.deb; do
  dpkg-deb -x "$deb" root/
done

mkdir -p "$TOOLS/libexec" "$TOOLS/lib" "$TOOLS/bin"
cp root/usr/bin/protoc "$TOOLS/libexec/protoc"
cp -a root/usr/lib/x86_64-linux-gnu/libprotoc.so.* root/usr/lib/x86_64-linux-gnu/libprotobuf.so.* \
      "$TOOLS/lib/" 2>/dev/null || true

cat > "$TOOLS/bin/protoc" <<'WRAP'
#!/bin/sh
# Wrapper: the unpacked protoc needs its shared libraries, which live beside it, not in /usr/lib.
TOOLS="$(cd "$(dirname "$0")/.." && pwd)"
LD_LIBRARY_PATH="$TOOLS/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
export LD_LIBRARY_PATH
exec "$TOOLS/libexec/protoc" "$@"
WRAP
chmod +x "$TOOLS/bin/protoc" "$TOOLS/libexec/protoc"

"$TOOLS/bin/protoc" --version
echo "protoc installed at $TOOLS/bin/protoc"
