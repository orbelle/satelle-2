#!/bin/sh
set -eu

if [ $# -lt 2 ]; then
  echo "usage: COMMIT=SHA deploy.sh RECORD APP..." >&2
  exit 2
fi
if [ -z "${COMMIT:-}" ]; then
  echo "deploy: COMMIT is not set, so nothing is pushed or swapped" >&2
  exit 2
fi
record=$1
shift
registry=${FLY_REGISTRY:-registry.fly.io}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
: > "$work/record"

for app in "$@"; do
  if flyctl machines list --app "$app" --json > "$work/machines" 2> "$work/err"; then
    machines=$(jq 'length' < "$work/machines") || {
      echo "deploy: find $app in Fly: flyctl machines list did not answer a JSON list, so nothing is pushed or swapped" >&2
      exit 1
    }
    if [ "$machines" -gt 0 ]; then
      echo "deploy $app" >> "$work/record"
      continue
    fi
    why="the app has no machines"
  elif grep -qiE 'app not found|could not find app' "$work/err"; then
    why="no app named $app exists"
  else
    echo "deploy: find $app in Fly: $(head -n 1 "$work/err"), so nothing is pushed or swapped" >&2
    exit 1
  fi
  echo "skipped $app" >> "$work/record"
  echo "deploy: skipped $app: not provisioned in Fly ($why); nothing pushed or swapped for it, and it waits for satelle-2-infra's first deploy of $app"
done

grep '^deploy ' "$work/record" | while read -r _ app; do
  image=$registry/$app:$COMMIT
  docker push "$image" >&2 || {
    echo "deploy: push $app: $image was not pushed, so nothing is swapped" >&2
    exit 1
  }
  ref=$(docker inspect --format '{{index .RepoDigests 0}}' "$image") || {
    echo "deploy: push $app: $image has no digest, so nothing is swapped" >&2
    exit 1
  }
  echo "$app $ref" >> "$work/refs"
  echo "deploy: pushed $ref"
done

: > "$record"
grep '^skipped ' "$work/record" >> "$record" || true
[ -f "$work/refs" ] || exit 0
while read -r app ref; do
  flyctl deploy --app "$app" --image "$ref" || {
    echo "deploy: swap $app: $ref was not deployed to $app, so no later app is swapped" >&2
    exit 1
  }
  echo "deployed $app $ref" >> "$record"
  echo "deploy: swapped $ref into $app"
done < "$work/refs"
