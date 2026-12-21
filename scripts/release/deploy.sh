#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start deploy "$@"

need_tool docker "checking the tools" "$BOTH"
FLYCTL=$(command -v flyctl || command -v fly || true)
[ -n "$FLYCTL" ] || refuse "checking the tools" "$BOTH" "flyctl is not installed"
require_built
for kind in server site; do
	ref=$(built_value "${kind}_image")
	want=$(built_value "${kind}_id")
	app=$SERVER_APP
	[ "$kind" = server ] || app=$SITE_APP
	[ "$ref" = "$(image "$app")" ] || refuse "reading the build" "$app" "$DIR/built names $ref, not $(image "$app")"
	got=$(docker image inspect --format '{{.Id}}' "$ref" 2>/dev/null || true)
	[ -n "$got" ] && [ "$got" = "$want" ] || refuse "reading the build" "$app" "$ref is not the image build.sh built ($want): it is built once and never rebuilt"
done

scratch
if [ -z "${FLY_API_TOKEN:-}" ]; then
	command -v infisical >/dev/null 2>&1 ||
		refuse "reading FLY_API_TOKEN" "$BOTH" "FLY_API_TOKEN is not set and infisical is not installed: install it and run infisical login, or export FLY_API_TOKEN"
	FLY_API_TOKEN=$(infisical secrets-manager secrets get FLY_API_TOKEN --projectId "$INFISICAL_PROJECT_ID" --env "$INFISICAL_ENV" --domain "$INFISICAL_DOMAIN" --plain --silent --expand=false 2>/dev/null) ||
		refuse "reading FLY_API_TOKEN" "$BOTH" "could not read FLY_API_TOKEN from Infisical project $INFISICAL_PROJECT_ID ($INFISICAL_ENV): run infisical login, or export INFISICAL_TOKEN for a machine identity"
	case $FLY_API_TOKEN in
	'' | *'not found'*) refuse "reading FLY_API_TOKEN" "$BOTH" "FLY_API_TOKEN is absent or empty in Infisical project $INFISICAL_PROJECT_ID ($INFISICAL_ENV): run infisical login as an identity that can read it" ;;
	esac
fi
case $FLY_API_TOKEN in
'FlyV1 '?*) ;;
*) refuse "reading FLY_API_TOKEN" "$BOTH" "FLY_API_TOKEN is not a Fly macaroon token (FlyV1 ...): a personal token or login session is never used" ;;
esac
unset FLY_ACCESS_TOKEN || true
export FLY_API_TOKEN
mkdir -p "$SCRATCH/docker" "$SCRATCH/home" "$SCRATCH/run"

printf '%s' "$FLY_API_TOKEN" | DOCKER_CONFIG="$SCRATCH/docker" docker login "$REGISTRY" --username x --password-stdin >"$SCRATCH/login.log" 2>&1 ||
	fail "signing in to $REGISTRY" "$BOTH" "$(last_line "$SCRATCH/login.log")"

for pair in "server $SERVER_APP" "site $SITE_APP"; do
	kind=${pair% *}
	app=${pair#* }
	say "pushing $(image "$app")"
	DOCKER_CONFIG="$SCRATCH/docker" docker push "$(image "$app")" >"$SCRATCH/$kind-push.log" 2>&1 ||
		fail "pushing the $kind image" "$app" "$(last_line "$SCRATCH/$kind-push.log")"
	digest=$(sed -n 's/.*digest: \(sha256:[0-9a-f]\{64\}\).*/\1/p' "$SCRATCH/$kind-push.log" | tail -n 1)
	[ -n "$digest" ] || fail "pushing the $kind image" "$app" "docker push reported no digest"
	eval "${kind}_ref=\$REGISTRY/\$app@\$digest"
done

rm -f "$DIR/deployed"
for pair in "server $SERVER_APP" "site $SITE_APP"; do
	kind=${pair% *}
	app=${pair#* }
	eval "ref=\$${kind}_ref"
	say "swapping $app to $ref"
	(cd "$SCRATCH/run" && HOME="$SCRATCH/home" FLY_NO_UPDATE_CHECK=1 "$FLYCTL" deploy --app "$app" --image "$ref") >"$SCRATCH/$kind-deploy.log" 2>&1 ||
		fail "swapping in the $kind image" "$app" "$(last_line "$SCRATCH/$kind-deploy.log")"
	printf '%s_ref=%s\n' "$kind" "$ref" >>"$DIR/deployed"
done
say "deployed $COMMIT to $BOTH"
