#!/usr/bin/env bash
# Set AppStream <release> version/date from the Flatpak build stamp.
# Usage: flatpak/patch-metainfo.sh [version] [date]
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
metainfo="${root}/flatpak/eu.p1ka.gworx.metainfo.xml"

ver="${1:-${VERSION:-}}"
if [[ -z "$ver" && -f "${root}/.flatpak-version" ]]; then
	ver="$(tr -d '[:space:]' <"${root}/.flatpak-version")"
fi
if [[ -z "$ver" ]]; then
	ver="dev"
fi

date="${2:-${RELEASE_DATE:-}}"
if [[ -z "$date" && -f "${root}/.flatpak-release-date" ]]; then
	date="$(tr -d '[:space:]' <"${root}/.flatpak-release-date")"
fi
if [[ -z "$date" ]]; then
	date="$(date -u +%Y-%m-%d)"
fi

if [[ ! -f "$metainfo" ]]; then
	echo "patch-metainfo: missing ${metainfo}" >&2
	exit 1
fi

tmp="$(mktemp)"
sed "s/<release version=\"[^\"]*\" date=\"[^\"]*\"/<release version=\"${ver}\" date=\"${date}\"/" \
	"$metainfo" >"$tmp"
mv "$tmp" "$metainfo"