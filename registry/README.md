# OpenBin.Store Open Registry

This directory stores **public, human-reviewable application declarations** for [OpenBin.Store](https://openbin.store).

## Admission Rules (Strict Zero-WebView)

1. **No embedded WebView / Electron / Tauri / Wails / CEF**: Any app that embeds a webview in its main UI or any auxiliary pane is rejected. Opening the user's external default browser is allowed.
2. **Dual-mode frameworks are allowed only when shipped purely native**: e.g. MyGo apps built with `-tags mygo_nowebview` or Slint native GPU builds.
3. **Any programming language is welcome**: Rust, Go, C, C++, Swift, Zig, C#, etc.
4. **GUI apps require real screenshots** (no AI-generated mockups) before final publication; CLI tools live in the dedicated `cli` category.
5. **Licensing**: Metadata declarations in `registry/` are licensed under **CC BY 4.0**. Third-party software names, trademarks, binaries, and screenshots remain the property of their respective owners.

## Submitting an App

Add a JSON manifest under `registry/apps/<slug>.json` conforming to `schema/app-manifest.schema.json` and open a pull request.
