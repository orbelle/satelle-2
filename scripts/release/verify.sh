#!/bin/sh
set -eu

if [ $# -lt 2 ]; then
  echo "usage: COMMIT=SHA [HUB_APP=APP WANT_COMMANDS=N] verify.sh RECORD APP=URL..." >&2
  exit 2
fi
if [ -z "${COMMIT:-}" ]; then
  echo "verify: COMMIT is not set, so nothing is checked" >&2
  exit 2
fi
record=$1
shift
if [ ! -f "$record" ]; then
  echo "verify: no deploy record at $record, so nothing is checked" >&2
  exit 1
fi
tries=${VERIFY_TRIES:-30}
pause=${VERIFY_PAUSE:-10}

for pair in "$@"; do
  app=${pair%%=*}
  url=${pair#*=}
  if grep -qx "skipped $app" "$record"; then
    echo "verify: skipped $app: it was not deployed, as it is not provisioned in Fly"
    continue
  fi
  if ! grep -q "^deployed $app " "$record"; then
    echo "verify: $app is neither deployed nor skipped in $record" >&2
    exit 1
  fi
  commit=none
  n=0
  while [ "$n" -lt "$tries" ]; do
    n=$((n + 1))
    if body=$(curl -fsS --max-time 10 "$url/healthz"); then
      commit=$(printf '%s' "$body" | jq -r '.commit // "none"' 2> /dev/null) || commit=none
    else
      commit=unreachable
    fi
    [ "$commit" = "$COMMIT" ] && break
    [ "$n" -lt "$tries" ] && sleep "$pause"
  done
  if [ "$commit" != "$COMMIT" ]; then
    echo "verify: $app ($url/healthz) names commit $commit, not $COMMIT" >&2
    exit 1
  fi
  echo "verify: $app ($url/healthz) names commit $COMMIT"
  if [ "$app" = "${HUB_APP:-}" ]; then
    if body=$(curl -fsS --max-time 10 "$url/v1/hub"); then
      commands=$(printf '%s' "$body" | jq -r '.commands // 0' 2> /dev/null) || commands=0
    else
      commands=unreachable
    fi
    if [ "$commands" != "${WANT_COMMANDS:-}" ]; then
      echo "verify: $app ($url/v1/hub) reports command set $commands, but the build at $COMMIT has command set ${WANT_COMMANDS:-}" >&2
      exit 1
    fi
    echo "verify: $app ($url/v1/hub) reports command set $commands"
  fi
done
