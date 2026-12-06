#!/usr/bin/env bash
#
# Print the next amate release tag.
#
# Every push to main is released. The patch number goes up by default, and
# a manual run of the Release workflow can ask for a minor or major bump
# instead:
#
#   next-version.sh          v0.3.4 -> v0.3.5
#   next-version.sh minor    v0.3.4 -> v0.4.0
#   next-version.sh major    v0.3.4 -> v1.0.0
#
# The first release is v0.1.0.
#
set -euo pipefail

bump="${1:-patch}"

latest="$(git tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n1 || true)"
if [[ -z "$latest" ]]; then
	echo "v0.1.0"
	exit 0
fi

IFS=. read -r major minor patch <<<"${latest#v}"
case "$bump" in
patch) patch=$((patch + 1)) ;;
minor) minor=$((minor + 1)); patch=0 ;;
major) major=$((major + 1)); minor=0; patch=0 ;;
*)
	echo "next-version: unknown bump '$bump' (patch, minor or major)" >&2
	exit 1
	;;
esac

echo "v${major}.${minor}.${patch}"
