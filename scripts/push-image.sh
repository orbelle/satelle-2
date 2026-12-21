#!/bin/sh
set -eu

image=ghcr.io/orbelle/satelle-2-server

refuse() {
	echo "push-image: $*" >&2
	exit 1
}

root=$(git rev-parse --show-toplevel 2>/dev/null) || refuse "run it inside a checkout of satelle-2"
cd "$root"
[ -z "$(git status --porcelain)" ] || refuse "the tree has changes: commit or remove them, since the image must be built from a commit of main and nothing else"
git fetch --quiet origin main || refuse "could not fetch origin main"
commit=$(git rev-parse --verify 'HEAD^{commit}')
git merge-base --is-ancestor "$commit" refs/remotes/origin/main || refuse "$commit is not on origin/main: push-image builds only a landed commit of main"

command -v docker >/dev/null 2>&1 || refuse "docker is not on PATH"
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

source=$(git remote get-url origin | sed -e 's|^git@github.com:|https://github.com/|' -e 's|\.git$||')
docker build -f satelle-server.Dockerfile --build-arg COMMIT="$commit" \
	--label "org.opencontainers.image.source=$source" \
	--label "org.opencontainers.image.revision=$commit" \
	-t "$image:$commit" . || refuse "satelle-server.Dockerfile did not build at $commit"
printf '%s' "$token" | docker login ghcr.io -u "$user" --password-stdin >/dev/null || refuse "ghcr.io refused the token"
docker push "$image:$commit" || refuse "$image:$commit was not pushed: the token must be allowed to write the package"
echo "push-image: pushed $(docker inspect --format '{{index .RepoDigests 0}}' "$image:$commit")"
