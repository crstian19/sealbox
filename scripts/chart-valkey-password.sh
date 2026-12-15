#!/usr/bin/env bash
# On first install there is no Secret for lookup to read, so the chart generates
# the Valkey password. Assert the rendered Secret uses that one value in both
# the connection URL and the password key: a mismatch leaves the bundled Valkey
# on a different password than sealbox was told, or with no password at all.
# The url key carries the password percent-encoded (Sprig urlquery with "+"
# swapped for "%20"), so the url side is decoded before the comparison.
set -euo pipefail

chart="charts/sealbox"
if [ "$#" -gt 0 ]; then
	chart="$1"
fi

# Percent-decode URL userinfo. After urlquery the only "%" left in the value
# is an escape introducer, so "%XX" becomes "\xXX" and printf %b decodes it.
urldecode() {
	printf '%b' "${1//%/'\x'}"
}

secret="$(helm template password-probe "$chart" -s templates/valkey-secret.yaml)"
password="$(printf '%s\n' "$secret" | sed -n 's/^  password: "\(.*\)"$/\1/p')"
url_password="$(printf '%s\n' "$secret" | sed -n 's/^  url: "redis:\/\/:\([^@]*\)@.*$/\1/p')"

if [ -z "$password" ]; then
	echo "chart: valkey-secret.yaml renders no password key" >&2
	exit 1
fi
if [ "$(urldecode "$url_password")" != "$password" ]; then
	echo "chart: valkey url password and password key differ on first install" >&2
	exit 1
fi

configured="$(helm template password-probe "$chart" -s templates/valkey-secret.yaml --set valkey.bundled.password=known-secret)"
if ! printf '%s\n' "$configured" | grep -q '^  password: "known-secret"$'; then
	echo "chart: valkey.bundled.password is not rendered as the password key" >&2
	exit 1
fi
if ! printf '%s\n' "$configured" | grep -q '^  url: "redis://:known-secret@.*:6379/0"$'; then
	echo "chart: valkey.bundled.password is not rendered in the url key" >&2
	exit 1
fi

# A password with URL-special characters must survive the round trip: raw in
# the password key, percent-encoded in the url, decoding back to the original.
special='p@ss:w/rd#1 %+'
special_secret="$(helm template password-probe "$chart" -s templates/valkey-secret.yaml --set "valkey.bundled.password=$special")"
special_password="$(printf '%s\n' "$special_secret" | sed -n 's/^  password: "\(.*\)"$/\1/p')"
if [ "$special_password" != "$special" ]; then
	echo "chart: a special-character password is not rendered raw in the password key" >&2
	exit 1
fi
special_url_password="$(printf '%s\n' "$special_secret" | sed -n 's/^  url: "redis:\/\/:\([^@]*\)@.*$/\1/p')"
if [ "$(urldecode "$special_url_password")" != "$special" ]; then
	echo "chart: the url password does not decode back to valkey.bundled.password" >&2
	exit 1
fi