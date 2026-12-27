#!/usr/bin/env bash
set -euo pipefail

mkdir -p pkg/hellonewappsdk
OAPI_GEN="$(command -v oapi-codegen || echo "$(go env GOPATH)/bin/oapi-codegen")"
"$OAPI_GEN" -config api/codegen/sdk.cfg.yaml api/openapi.yaml
echo "Generated pkg/hellonewappsdk/client.gen.go"
