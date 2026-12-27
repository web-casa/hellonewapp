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

echo "Building HelloNewAPP desktop & CLI matrix (CGO_ENABLED=0, mygo_nowebview,mygo_noinspector)..."
for pair in "${TARGETS[@]}"; do
  os="${pair%/*}"
  arch="${pair#*/}"
  ext=""
  extra_ld=""
  if [[ "$os" == "windows" ]]; then
    ext=".exe"
    extra_ld="-H windowsgui"
  fi
  gui_out="${OUT_DIR}/hellonewapp-desktop-${os}-${arch}${ext}"
  cli_out="${OUT_DIR}/hellonewapp-${os}-${arch}${ext}"
  hna_out="${OUT_DIR}/hna-${os}-${arch}${ext}"
  echo "  -> ${os}/${arch}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
    -trimpath \
    -tags mygo_nowebview,mygo_noinspector \
    -ldflags "-s -w ${extra_ld}" \
    -o "$gui_out" ./desktop/cmd/hellonewapp-desktop
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
    -trimpath \
    -ldflags "-s -w" \
    -o "$cli_out" ./desktop/cmd/hellonewapp
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
    -trimpath \
    -ldflags "-s -w" \
    -o "$hna_out" ./desktop/cmd/hna
  gui_sz=$(du -h "$gui_out" | awk '{print $1}')
  cli_sz=$(du -h "$cli_out" | awk '{print $1}')
  hna_sz=$(du -h "$hna_out" | awk '{print $1}')
  printf "     desktop: %s (%s) | cli: %s (%s) | alias: %s (%s)\n" "$gui_out" "$gui_sz" "$cli_out" "$cli_sz" "$hna_out" "$hna_sz"
done

echo "All ${#TARGETS[@]} targets built successfully."
