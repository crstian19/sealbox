#!/usr/bin/env bash
# Single source of truth for commit message rules.
#
# Checks, in order:
#   1. trailer check  - runs for EVERY message, including Merge/Revert/fixup!/squash!
#   2. Conventional Commits subject
#   3. English body (Spanish markers rejected)
# Merge/Revert/fixup!/squash! subjects skip only steps 2 and 3.
#
# Usage:
#   lefthook commit-msg:  scripts/check-commit-msg.sh <message-file>
#   CI:                   scripts/check-commit-msg.sh <message-file>
#                         per commit message and for the PR title.
set -euo pipefail

TRAILER_RE='(co-authored-by)'
CONVENTIONAL_RE='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-z0-9._/ -]+\))?!?: .+'

msg_file="${1:?usage: check-commit-msg.sh <message-file>}"

# 1. trailer check first, for every message.
if grep -qiE "$TRAILER_RE" "$msg_file"; then
	echo "✖ Commit mentions an AI tool or model. Remove it (including Co-Authored-By trailers)." >&2
	exit 1
fi

subject=$(head -1 "$msg_file")

# Merge/Revert/fixup!/squash! keep the AI check above but skip 2 and 3.
case "$subject" in
	Merge* | Revert* | fixup!* | squash!*) exit 0 ;;
esac

# 2. Conventional Commits subject.
if ! echo "$subject" | grep -qE "$CONVENTIONAL_RE"; then
	echo "✖ Commit must be Conventional Commits: type(scope): subject" >&2
	exit 1
fi

# 3. English body.
body=$(grep -vE '^(#|Co-authored-by:|Co-Authored-By:|Signed-off-by:)' "$msg_file")
if echo "$body" | grep -qiE '[áéíóúñ¿¡]|\b(añade|arregla|corrige|elimina|actualiza|cambia|mejora|quita|sube|prueba|versión|imagen|fichero|mensaje|además|también|porque|desde|según|aquí|para|con|los|las|del|una|que)\b'; then
	echo "✖ Commit looks Spanish — commit messages must be in English." >&2
	exit 1
fi

exit 0
