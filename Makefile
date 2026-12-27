SHELL := /bin/bash

.PHONY: help build build-matrix verify-no-webview test generate-sdk

help:
	@echo "HelloNewAPP public client & registry targets:"
	@echo "  make build              Build host hellonewapp-desktop (no WebView), hellonewapp CLI, and hna alias"
	@echo "  make build-matrix       Cross-compile 7 desktop/CLI targets"
	@echo "  make verify-no-webview  Audit desktop binaries for zero WebView references"
	@echo "  make test               Run unit tests, boundary tests, and registry JSON checks"
	@echo "  make generate-sdk       Regenerate pkg/hellonewappsdk/client.gen.go from api/openapi.yaml"

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -tags mygo_nowebview,mygo_noinspector -ldflags "-s -w" -o bin/hellonewapp-desktop ./desktop/cmd/hellonewapp-desktop
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/hellonewapp ./desktop/cmd/hellonewapp
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/hna ./desktop/cmd/hna

build-matrix:
	./scripts/build-matrix.sh

verify-no-webview:
	./scripts/verify-no-webview.sh

test:
	go vet -tags mygo_nowebview,mygo_noinspector ./...
	go test -race -count=1 ./...
	python3 -c 'import glob, json; [json.load(open(p)) for p in glob.glob("registry/**/*.json", recursive=True) + glob.glob("schema/*.json")]; print("Registry & schema JSON valid.")'

generate-sdk:
	./scripts/generate-sdk.sh
