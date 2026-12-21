#!/bin/sh
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
list="$root/scripts/mirrored-images.tsv"

refuse() {
	echo "mirror-images: $*" >&2
	exit 1
}

command -v docker >/dev/null 2>&1 || refuse "docker is not on PATH"
docker buildx imagetools --help >/dev/null 2>&1 || refuse "docker buildx imagetools is not available"

token=${GITHUB_TOKEN:-${GH_TOKEN:-}}
if [ -z "$token" ] && command -v gh >/dev/null 2>&1; then
	token=$(gh auth token 2>/dev/null || true)
fi
[ -n "$token" ] || refuse "no GitHub token: set GITHUB_TOKEN to a token allowed to write packages of orbelle, or sign in with gh auth login --scopes write:packages"
user=${GITHUB_ACTOR:-}
if [ -z "$user" ] && command -v gh >/dev/null 2>&1; then
	user=$(gh api user --jq .login 2>/dev/null || true)
fi
[ -n "$user" ] || refuse "no GitHub user: set GITHUB_ACTOR"
printf '%s' "$token" | docker login ghcr.io -u "$user" --password-stdin >/dev/null || refuse "ghcr.io refused the token"

tab=$(printf '\t')
while IFS="$tab" read -r source mirror digest; do
	[ -n "$source" ] || continue
	echo "mirror-images: $source@$digest -> $mirror"
	docker buildx imagetools create --tag "$mirror" "$source@$digest" || refuse "could not copy $source@$digest to $mirror"
	got=$(docker buildx imagetools inspect "$mirror" --format '{{.Manifest.Digest}}')
	[ "$got" = "$digest" ] || refuse "$mirror has digest $got, not the pinned $digest"
done < "$list"
echo "mirror-images: every image in scripts/mirrored-images.tsv is at its pinned digest on ghcr.io/orbelle"
