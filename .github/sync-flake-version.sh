#!/usr/bin/env bash
# Writes a release version into flake.nix.
# With no args, uses the current v* tag (GITHUB_REF_NAME without the "v").
set -euo pipefail
cd "$(dirname "$0")/.."

ver="${1:-}"
if [[ -z "$ver" ]]; then
	if [[ "${GITHUB_REF:-}" != refs/tags/v* ]]; then
		echo "usage: $0 <version>" >&2
		exit 1
	fi
	ver="${GITHUB_REF_NAME#v}"
fi
if [[ ! "$ver" =~ ^[0-9] ]]; then
	echo "invalid version: $ver" >&2
	exit 1
fi

current="$(sed -n 's/^[[:space:]]*version = "\([^"]*\)";.*/\1/p' flake.nix | head -n1)"
if [[ -z "$current" ]]; then
	echo "flake.nix version assignment not found" >&2
	exit 1
fi
if [[ "$current" == "$ver" ]]; then
	echo "flake.nix already at $ver"
	exit 0
fi

# Only the let-binding, not other version = strings that may appear later.
sed -i "0,/version = \"${current}\";/s//version = \"${ver}\";/" flake.nix

updated="$(sed -n 's/^[[:space:]]*version = "\([^"]*\)";.*/\1/p' flake.nix | head -n1)"
if [[ "$updated" != "$ver" ]]; then
	echo "failed to set flake.nix version to $ver (still $updated)" >&2
	exit 1
fi
echo "flake.nix version $current -> $ver"
