#!/usr/bin/env bash
set -euo pipefail

mkdir -p pkg/openbinsdk
OAPI_GEN="$(command -v oapi-codegen || echo "$(go env GOPATH)/bin/oapi-codegen")"
"$OAPI_GEN" -config api/codegen/sdk.cfg.yaml api/openapi.yaml
echo "Generated pkg/openbinsdk/client.gen.go"
