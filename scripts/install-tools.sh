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

# Pinned tool versions. Keep these in sync with .github/workflows/ci.yml so local
# proofs and CI observe the same binaries.
GRPCURL_VERSION="${GRPCURL_VERSION:-v1.9.4}"
GOCTL_VERSION="${GOCTL_VERSION:-v1.11.0}"
BUF_VERSION="${BUF_VERSION:-v1.76.0}"

install_if_missing () {
  local bin="$1" pkg="$2" version="$3"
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
install_if_missing grpcurl github.com/fullstorydev/grpcurl/cmd/grpcurl "$GRPCURL_VERSION"
install_if_missing goctl   github.com/zeromicro/go-zero/tools/goctl "$GOCTL_VERSION"
install_if_missing buf     github.com/bufbuild/buf/cmd/buf "$BUF_VERSION"

echo
echo "add this to your PATH if it is not already there:"
echo "  export PATH=\"$GOBIN_DIR:\$PATH\""
