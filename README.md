# HelloNewAPP CLI & Native Desktop Client

**Discover, compare, and install fast, native desktop apps — with zero WebView, real screenshots, multi-architecture evidence, and transparent security checks.**

发现、对比并安装极速原生桌面软件 —— **严格零 WebView / Electron**、真实界面截图、多 CPU 架构证据、透明多引擎安全核验。

This public repository contains the open-source **desktop client (`hellonewapp-desktop`)**, **CLI (`hellonewapp` and short alias `hna`, v0.5.0-w5)**, **Go SDK (`pkg/hellonewappsdk`)**, **OpenAPI contract (`api/openapi.yaml`)**, **JSON Schemas (`schema/`)**, and **open app registry (`registry/`)** for [**HelloNewAPP (`hellonewapp.com`)**](https://hellonewapp.com).

> The website frontend, catalog API server, security-scan workers, and review dashboard are maintained separately in a private platform repository.

---

## Core Admission Principles / 收录原则

1. **Zero Embedded WebView / Electron**: No Electron, Tauri WebView, Wails, NW.js, CEF, WebView2, or WebKitGTK panes inside any app. Opening the user's external default browser is allowed.
2. **Language-Agnostic Native Apps**: Rust, Go, C, C++, Swift, Zig, C#, etc. Dual-mode frameworks (e.g. MyGo, Slint) are accepted only when shipped as pure native GPU builds.
3. **Real Screenshots Required**: Every published GUI app requires authentic screenshots tied to OS, theme, and release metadata.
4. **Multi-Architecture First**: First-class tracking for `x86_64`, `aarch64` (including Windows ARM64 and Linux ARM64), plus extensible `loongarch64` and `riscv64` vocabularies.

## Repository Layout

```text
desktop/cmd/hellonewapp-desktop/ MyGo Native GPU desktop client (built with mygo_nowebview)
desktop/cmd/hellonewapp/         Primary CLI binary (`hellonewapp`)
desktop/cmd/hna/                 Short CLI alias binary (`hna`)
desktop/internal/cli/            Shared CLI runner using pkg/hellonewappsdk
desktop/internal/ui/             MyGo Native GPU views, plan dialog & offline snapshot fallback
desktop/internal/catalogcache/   Pure-Go bbolt + Ed25519 signed snapshot cache & anti-rollback index
desktop/internal/downloader/     Pure-Go resumable HTTPS downloader with SHA-256 verification
desktop/internal/installer/      Read-only signature hook, safe portable extractor & InstallReceipt store
pkg/hellonewappsdk/              Generated strongly typed Go client SDK
api/openapi.yaml                 Public OpenAPI 3.0.3 catalog specification
schema/                          JSON Schema definitions for open registry manifests
registry/                        Community-auditable app declarations & taxonomies (CC BY 4.0)
scripts/                         Cross-compile matrix, zero-WebView audit & SDK generation
```

## Build & Verify (Zero-WebView, `CGO_ENABLED=0`)

Requires **Go 1.27+**. All desktop builds strictly pass `-tags mygo_nowebview,mygo_noinspector` so WebView bindings and strings are stripped at compile time.

```bash
# Install CLI directly with Go
go install github.com/web-casa/hellonewapp/desktop/cmd/hellonewapp@latest
go install github.com/web-casa/hellonewapp/desktop/cmd/hna@latest

# Build host desktop client + hellonewapp & hna CLIs
make build

# Cross-compile all 7 targets (Win/Mac/Linux x64+ARM64 + Linux LoongArch64)
make build-matrix

# Audit compiled binaries for zero WebView strings & dynamic links
make verify-no-webview

# Run tests with race detector
make test
```

## CLI Usage (`hellonewapp` / `hna`)

```bash
hellonewapp version
hellonewapp health
hellonewapp cache sync
hellonewapp search ripgrep --offline
hellonewapp info ripgrep
hna alternatives vscode
hna plan ripgrep --os linux --arch aarch64
hna download ripgrep --os linux --arch aarch64 --extract
hna bundle plan hellonewapp-bundle.json
hna bundle download hellonewapp-bundle.json --extract
hna receipts list
```

By default `hellonewapp` and `hna` connect to `https://hellonewapp.com` (override with `--api` or `HELLONEWAPP_API_PUBLIC_URL`).

## SDK Usage (`pkg/hellonewappsdk`)

```go
client, err := hellonewappsdk.NewClientWithResponses("https://hellonewapp.com")
resp, err := client.ListAppsWithResponse(ctx, &hellonewappsdk.ListAppsParams{Q: &q})
```

## Contributing to the Open Registry

See [registry/README.md](registry/README.md) and submit a PR adding a JSON manifest under `registry/apps/<slug>.json` conforming to [schema/app-manifest.schema.json](schema/app-manifest.schema.json).

## Licensing

- **Client, CLI, SDK & scripts**: [MIT License](LICENSE)
- **Open Registry metadata (`registry/`)**: CC BY 4.0 (third-party software names, trademarks, binaries, and screenshots remain owned by their respective publishers)
