#!/usr/bin/env bash
set -euo pipefail

DIR="${1:-bin/matrix}"
if [[ ! -d "$DIR" ]]; then
  if [[ -f "bin/openbin-desktop" ]]; then
    TARGETS=("bin/openbin-desktop")
  else
    echo "ERROR: directory $DIR does not exist and bin/openbin-desktop not found" >&2
    exit 1
  fi
else
  mapfile -t TARGETS < <(find "$DIR" -maxdepth 1 -type f -name "openbin-desktop-*" | sort)
fi

if [[ "${#TARGETS[@]}" -eq 0 ]]; then
  echo "ERROR: no openbin-desktop binaries found to verify" >&2
  exit 1
fi

FORBIDDEN_PATTERNS=(
  "WebView2Loader.dll"
  "CreateCoreWebView2EnvironmentWithOptions"
  "msedgewebview2.exe"
  "WEBVIEW2_USER_DATA_FOLDER"
  "libwebkitgtk-6.0.so.4"
  "webkit_web_view_new"
  "WKWebView"
)

FAILED=0
for bin in "${TARGETS[@]}"; do
  found=()
  for pat in "${FORBIDDEN_PATTERNS[@]}"; do
    if strings -a "$bin" 2>/dev/null | grep -qF "$pat"; then
      found+=("$pat")
    fi
  done
  if [[ "${#found[@]}" -gt 0 ]]; then
    echo "FAIL: $bin contains forbidden WebView references: ${found[*]}" >&2
    FAILED=1
  else
    echo "PASS: $bin (zero forbidden WebView references)"
  fi
done

HOST_ARCH=""
case "$(uname -m)" in
  x86_64|amd64) HOST_ARCH="linux-amd64" ;;
  aarch64|arm64) HOST_ARCH="linux-arm64" ;;
esac

if command -v ldd >/dev/null 2>&1; then
  for bin in "${TARGETS[@]}"; do
    if [[ "$bin" == "bin/openbin-desktop" || ( -n "$HOST_ARCH" && "$bin" == *"$HOST_ARCH"* ) ]]; then
      if ldd "$bin" 2>&1 | grep -qiE "webkit|javascriptcore|cef"; then
        echo "FAIL: $bin dynamically links a WebView library!" >&2
        FAILED=1
      else
        echo "PASS: $bin dynamic links clean (no WebKit/CEF)"
      fi
    fi
  done
fi

exit "$FAILED"
