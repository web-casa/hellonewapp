#!/usr/bin/env bash
set -euo pipefail

DIR="${1:-bin/matrix}"
if [[ ! -d "$DIR" ]]; then
  if [[ -f "bin/hellonewapp-desktop" ]]; then
    TARGETS=("bin/hellonewapp-desktop")
  else
    echo "ERROR: directory $DIR does not exist and bin/hellonewapp-desktop not found" >&2
    exit 1
  fi
else
  mapfile -t TARGETS < <(find "$DIR" -maxdepth 1 -type f -name "hellonewapp-desktop-*" | sort)
fi

if [[ "${#TARGETS[@]}" -eq 0 ]]; then
  echo "ERROR: no hellonewapp-desktop binaries found to verify" >&2
  exit 1
fi

# Exact runtime/loader/framework identifiers that are completely eliminated under
# -tags mygo_nowebview across ELF, PE, and Mach-O targets (avoiding the dead
# init() literal "WKWebView" retained by mygo v1.0.0-beta.16/internal/darwin/webkit.go:21
# while strictly verifying WebKit.framework and WKWebViewConfiguration are gone).
FORBIDDEN_PATTERNS=(
  "WebView2Loader.dll"
  "CreateCoreWebView2EnvironmentWithOptions"
  "msedgewebview2.exe"
  "WEBVIEW2_USER_DATA_FOLDER"
  "libwebkitgtk"
  "libwebkit2gtk"
  "webkit_web_view_new"
  "WebKit.framework"
  "WKWebViewConfiguration"
  "Chromium Embedded Framework"
  "libcef.so"
)

FAILED=0
for bin in "${TARGETS[@]}"; do
  found=()
  # Direct byte scan via LC_ALL=C grep -a -F avoids strings|grep SIGPIPE under pipefail.
  for pat in "${FORBIDDEN_PATTERNS[@]}"; do
    if LC_ALL=C grep -a -F "$pat" "$bin" >/dev/null 2>&1; then
      found+=("$pat")
    fi
  done
  if ! LC_ALL=C grep -a -F "mygo_nowebview" "$bin" >/dev/null 2>&1; then
    echo "FAIL: $bin is missing the positive mygo_nowebview build-tag guard string" >&2
    FAILED=1
  fi
  if [[ "${#found[@]}" -gt 0 ]]; then
    echo "FAIL: $bin contains forbidden WebView references: ${found[*]}" >&2
    FAILED=1
  else
    echo "PASS: $bin (zero forbidden WebView loader/framework references, mygo_nowebview verified)"
  fi
done

HOST_ARCH=""
case "$(uname -m)" in
  x86_64|amd64) HOST_ARCH="linux-amd64" ;;
  aarch64|arm64) HOST_ARCH="linux-arm64" ;;
esac

if command -v ldd >/dev/null 2>&1; then
  for bin in "${TARGETS[@]}"; do
    if [[ "$bin" == "bin/hellonewapp-desktop" || ( -n "$HOST_ARCH" && "$bin" == *"$HOST_ARCH"* ) ]]; then
      ldd_out="$(ldd "$bin" 2>&1 || true)"
      if printf '%s\n' "$ldd_out" | grep -iE "webkit|javascriptcore|cef" >/dev/null 2>&1; then
        echo "FAIL: $bin dynamically links a WebView library!" >&2
        FAILED=1
      else
        echo "PASS: $bin dynamic links clean (no WebKit/CEF)"
      fi
    fi
  done
fi

exit "$FAILED"
