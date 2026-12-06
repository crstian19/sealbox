#!/usr/bin/env bash
set -euo pipefail
KC="${HOME}/bin/kubeconform"
if [ ! -x "$KC" ]; then
  KC="$(command -v kubeconform)" || { echo "kubeconform not found" >&2; exit 1; }
fi
helm template test charts/sealbox | "$KC" \
  -strict \
  -summary \
  -schema-location default \
  -schema-location 'https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'