#!/usr/bin/env bash
set -euo pipefail

OUT_DIR="${1:-bin/matrix}"
mkdir -p "$OUT_DIR"

TARGETS=(
  "linux/amd64"
  "linux/arm64"
  "linux/loong64"
  "darwin/amd64"
  "darwin/arm64"
  "windows/amd64"
  "windows/arm64"
)

echo "Building OpenBin.Store desktop & CLI matrix (CGO_ENABLED=0, mygo_nowebview,mygo_noinspector)..."
for pair in "${TARGETS[@]}"; do
  os="${pair%/*}"
  arch="${pair#*/}"
  ext=""
  extra_ld=""
  if [[ "$os" == "windows" ]]; then
    ext=".exe"
    extra_ld="-H windowsgui"
  fi
  gui_out="${OUT_DIR}/openbin-desktop-${os}-${arch}${ext}"
  cli_out="${OUT_DIR}/openbin-${os}-${arch}${ext}"
  echo "  -> ${os}/${arch}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
    -trimpath \
    -tags mygo_nowebview,mygo_noinspector \
    -ldflags "-s -w ${extra_ld}" \
    -o "$gui_out" ./desktop/cmd/openbin-desktop
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
    -trimpath \
    -ldflags "-s -w" \
    -o "$cli_out" ./desktop/cmd/openbin
  gui_sz=$(du -h "$gui_out" | awk '{print $1}')
  cli_sz=$(du -h "$cli_out" | awk '{print $1}')
  printf "     desktop: %s (%s) | cli: %s (%s)\n" "$gui_out" "$gui_sz" "$cli_out" "$cli_sz"
done

echo "All ${#TARGETS[@]} targets built successfully."
