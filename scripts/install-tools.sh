#!/usr/bin/env bash
# Install the external tools the end-to-end proofs need.
#
# These are NOT Go module dependencies: grpcurl and goctl are separate binaries, and
# buf exists so protobuf code can be generated without `protoc`. Installing them here
# keeps the prerequisite list in one place.
set -eu

GOBIN_DIR="${GOBIN:-$HOME/tools/bin}"
mkdir -p "$GOBIN_DIR"
export GOBIN="$GOBIN_DIR"

install_if_missing () {
  local bin="$1" pkg="$2" version="${3:-latest}"
  if command -v "$bin" >/dev/null 2>&1; then
    printf '  %-10s already installed (%s)\n' "$bin" "$(command -v "$bin")"
    return
  fi
  if [ -x "$GOBIN_DIR/$bin" ]; then
    printf '  %-10s already installed (%s)\n' "$bin" "$GOBIN_DIR/$bin"
    return
  fi
  printf '  %-10s installing %s@%s ...\n' "$bin" "$pkg" "$version"
  go install "$pkg@$version"
}

echo "installing tools into $GOBIN_DIR"
install_if_missing grpcurl github.com/fullstorydev/grpcurl/cmd/grpcurl
install_if_missing goctl   github.com/zeromicro/go-zero/tools/goctl v1.11.0
install_if_missing buf     github.com/bufbuild/buf/cmd/buf

echo
echo "add this to your PATH if it is not already there:"
echo "  export PATH=\"$GOBIN_DIR:\$PATH\""
