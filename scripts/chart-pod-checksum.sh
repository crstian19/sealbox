#!/usr/bin/env bash
# The pods take their environment from the ConfigMap through envFrom, which
# does not update a running pod. The deployment therefore carries a checksum of
# every values section the ConfigMap renders, and a change to any of them rolls
# the pods. This asserts it section by section: a section that feeds the
# ConfigMap but not the checksum passes the lint, the unit tests and the
# schema, and then quietly keeps the old value in the pod's environment until
# some unrelated change rolls it.
set -euo pipefail

chart="charts/sealbox"
if [ "$#" -gt 0 ]; then
	chart="$1"
fi

template="templates/deployment.yaml"
release="checksum-probe"

# checksum prints the pod-template checksum the deployment renders with the
# extra helm arguments.
checksum() {
	helm template "$release" "$chart" -s "$template" "$@" |
		sed -n 's/^ *checksum\/config: //p'
}

base="$(checksum)"
if [ -z "$base" ]; then
	echo "chart: the deployment renders no checksum/config annotation" >&2
	exit 1
fi

# One section the ConfigMap renders, with a value that belongs to it.
sections=(
	"auth --set auth.sessionTTL=25h"
	"audit --set audit.recordIP=true"
	"blob --set blob.janitorInterval=7m"
	"brand --set brand.defaultLang=es"
	"config --set config.maxViews=7"
	"metrics --set metrics.port=9101"
	"service --set service.port=8081"
	"valkey --set valkey.allowEviction=true"
)

status=0
for entry in "${sections[@]}"; do
	read -r name flag value <<<"$entry"
	if [ "$(checksum "$flag" "$value")" = "$base" ]; then
		echo "chart: $name feeds the ConfigMap but not the pod checksum, so changing it does not roll the pods" >&2
		status=1
	fi
done
exit "$status"
