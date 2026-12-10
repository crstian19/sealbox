#!/usr/bin/env bash
# Single source of truth for commit message rules.
#
# Checks, in order:
#   1. Conventional Commits subject
#   2. English body (Spanish markers rejected)
# Merge/Revert/fixup!/squash! subjects skip both.
#
# Usage:
#   lefthook commit-msg:  scripts/check-commit-msg.sh <message-file>
#   CI:                   scripts/check-commit-msg.sh <message-file>
#                         per commit message and for the PR title.
set -euo pipefail

# The accent class below must match characters, not bytes: in a C/POSIX locale
# (common on CI runners) grep compares bytes, and the lead byte of any
# non-ASCII character such as "·" or "—" would look Spanish.
export LC_ALL=C.UTF-8

CONVENTIONAL_RE='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-z0-9._/ -]+\))?!?: .+'

msg_file="${1:?usage: check-commit-msg.sh <message-file>}"

subject=$(head -1 "$msg_file")

# Merge/Revert/fixup!/squash! skip the checks below.
case "$subject" in
	Merge* | Revert* | fixup!* | squash!*) exit 0 ;;
esac

# 1. Conventional Commits subject.
if ! echo "$subject" | grep -qE "$CONVENTIONAL_RE"; then
	echo "✖ Commit must be Conventional Commits: type(scope): subject" >&2
	exit 1
fi

# 2. English body.
body=$(grep -vE '^(#|Co-authored-by:|Co-Authored-By:|Signed-off-by:)' "$msg_file")
if echo "$body" | grep -qiE '[áéíóúñ¿¡]|\b(añade|arregla|corrige|elimina|actualiza|cambia|mejora|quita|sube|prueba|versión|imagen|fichero|mensaje|además|también|porque|desde|según|aquí|para|con|los|las|del|una|que)\b'; then
	echo "✖ Commit looks Spanish — commit messages must be in English." >&2
	exit 1
fi

exit 0
