#!/bin/sh
PROG=release-deploy.sh
USAGE='release-deploy.sh [--dry-run] vX.Y.Z|DIR'
# shellcheck source=scripts/lib.sh
. "$(dirname -- "$0")/lib.sh"

RELEASE_REPO=orbelle/satelle-2
RECORD_NAME=release.json
HEALTHZ_TRIES=12

DRY_RUN=0
if [ "${1:-}" = --dry-run ]; then
	DRY_RUN=1
	shift
fi
[ $# -eq 1 ] || usage
SOURCE=$1
TAG=''
DIR=''
case $SOURCE in
v[0-9]*)
	printf '%s\n' "$SOURCE" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' ||
		refuse "$SOURCE is not a satelle-2 release tag (vX.Y.Z); nothing was read or changed"
	TAG=$SOURCE
	;;
*)
	[ -d "$SOURCE" ] || refuse "$SOURCE is neither a release tag (vX.Y.Z) nor a directory holding $RECORD_NAME and the image archives it names; nothing was read or changed"
	DIR=$(CDPATH='' cd -- "$SOURCE" && pwd)
	;;
esac

ORDER=''
for kind in server site; do
	for a in $(listed_apps_of "$kind"); do
		resolve_app "$a" any
		refuse_placeholders "$CONFIG"
		resolve_region
		if [ "$kind" = site ]; then check_site_settings; else check_settings; fi
		ORDER="$ORDER $a"
	done
done
[ -n "$ORDER" ] || refuse "fly/allow-list lists no app to deploy a release to"

say "org      $ORG (fly/org)"
if [ -n "$TAG" ]; then
	say "release  $TAG of $RELEASE_REPO: gh release download $TAG --repo $RELEASE_REPO fetches $RECORD_NAME and the image archives it names"
else
	say "release  the record $DIR/$RECORD_NAME and the image archives beside it"
fi
say "order    the server first, then the site:$ORDER; an app not provisioned in Fly is skipped and named"
say "plan     0. read the record: the commit C (40 hex), the version, and per image its kind (server or site), archive and sha256"
say "         1. check every archive against the record's sha256 before anything is pushed"
say "         2. per app: flyctl status --app APP --json (organisation $ORG, else stop; not provisioned: skip it, naming it)"
say "         3. docker load the archive, tag it registry.fly.io/APP:C and docker push it, keeping the digest the registry reports"
say "         4. flyctl deploy --app APP --config fly/apps/APP/fly.toml --image registry.fly.io/APP@sha256:<digest> --yes"
say "         5. GET https://APP.fly.dev/healthz on every started machine (Fly-Force-Instance-Id) must name C; else stop, deploying nothing after"

SUM=''
if command -v sha256sum >/dev/null 2>&1; then
	SUM=sha256sum
elif command -v shasum >/dev/null 2>&1; then
	SUM='shasum -a 256'
fi

file_sha256() {
	[ -n "$SUM" ] || refuse "neither sha256sum nor shasum is installed, so no archive can be checked; nothing changed"
	$SUM "$1" | awk '{ print $1 }'
}

read_record() {
	RECORD=$1/$RECORD_NAME
	[ -f "$RECORD" ] || refuse "no $RECORD_NAME in the release ($1): the release record names the commit, the version and each image archive's sha256; nothing was pushed or deployed"
	jq -e 'type == "object"' "$RECORD" >/dev/null 2>&1 || refuse "$RECORD_NAME is not a JSON object; nothing was pushed or deployed"
	COMMIT=$(jq -r '.commit // empty' "$RECORD")
	printf '%s\n' "$COMMIT" | grep -Eqx '[0-9a-f]{40}' ||
		refuse "$RECORD_NAME names commit '$COMMIT', not a full 40-hex commit SHA; nothing was pushed or deployed"
	VERSION=$(jq -r '.version // empty' "$RECORD")
	printf '%s\n' "$VERSION" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' ||
		refuse "$RECORD_NAME names version '$VERSION', not vX.Y.Z; nothing was pushed or deployed"
	[ -z "$TAG" ] || [ "$VERSION" = "$TAG" ] ||
		refuse "$RECORD_NAME of release $TAG names version $VERSION; nothing was pushed or deployed"
	jq -e '(.images | type) == "array" and (.images | length) > 0' "$RECORD" >/dev/null 2>&1 ||
		refuse "$RECORD_NAME names no images; nothing was pushed or deployed"
	IMAGES=$(jq -r '.images[] | [(.kind // ""), (.archive // ""), (.sha256 // "")] | join(" ")' "$RECORD")
	seen=''
	while read -r k f s; do
		case $k in
		server | site) ;;
		*) refuse "$RECORD_NAME names an image of kind '$k': an image is for the server or the site; nothing was pushed or deployed" ;;
		esac
		case " $seen " in
		*" $k "*) refuse "$RECORD_NAME names more than one $k image; nothing was pushed or deployed" ;;
		esac
		seen="$seen $k"
		case $f in
		'' | */* | .*) refuse "$RECORD_NAME names the $k archive '$f': an archive is a file name beside the record; nothing was pushed or deployed" ;;
		esac
		printf '%s\n' "$s" | grep -Eqx '[0-9a-f]{64}' ||
			refuse "$RECORD_NAME gives the $k archive $f the sha256 '$s', not 64 hex; nothing was pushed or deployed"
		[ -n "$(listed_apps_of "$k")" ] ||
			refuse "$RECORD_NAME names a $k image, and fly/allow-list lists no $k app; nothing was pushed or deployed"
	done <<EOF
$IMAGES
EOF
	for a in $ORDER; do
		case " $seen " in
		*" $(app_kind "$a") "*) ;;
		*) refuse "$RECORD_NAME names no $(app_kind "$a") image, so $a has none to deploy; nothing was pushed or deployed" ;;
		esac
	done
	say "record   $VERSION at commit $COMMIT"
}

image_of() {
	ARCHIVE=$(printf '%s\n' "$IMAGES" | awk -v k="$1" '$1 == k { print $2; exit }')
	WANT=$(printf '%s\n' "$IMAGES" | awk -v k="$1" '$1 == k { print $3; exit }')
}

verify_archives() {
	for a in $ORDER; do
		image_of "$(app_kind "$a")"
		f=$RELDIR/$ARCHIVE
		[ -f "$f" ] || fail "$a: step verify: the archive $ARCHIVE the record names is not in the release; nothing was pushed or deployed"
		got=$(file_sha256 "$f")
		[ "$got" = "$WANT" ] ||
			fail "$a: step verify: the archive $ARCHIVE has sha256 $got, not $WANT as $RECORD_NAME records; nothing was pushed or deployed"
		say "verify   $a: $ARCHIVE sha256 $got, as the record names"
	done
}

if [ "$DRY_RUN" = 1 ]; then
	if [ -n "$DIR" ]; then
		require_tool jq
		RELDIR=$DIR
		read_record "$DIR"
		verify_archives
	fi
	say "dry run: nothing pushed or deployed, no token read, no network used"
	exit 0
fi

require_tool jq
require_tool curl
require_tool docker
[ -z "$TAG" ] || require_tool gh
require_fly_token
WORK=''
DOCKER_HOME=''
release_cleanup() {
	cleanup
	[ -z "$WORK" ] || rm -rf "$WORK"
	[ -z "$DOCKER_HOME" ] || rm -rf "$DOCKER_HOME"
}
trap release_cleanup EXIT
WORK=$(mktemp -d "${TMPDIR:-/tmp}/satelle-2-infra-release.XXXXXX")
WORK_ERR=$WORK/flyctl.err

if [ -n "$TAG" ]; then
	mkdir "$WORK/release"
	gh release download "$TAG" --repo "$RELEASE_REPO" --dir "$WORK/release" >/dev/null ||
		fail "step download: gh release download $TAG --repo $RELEASE_REPO failed; nothing was pushed or deployed"
	RELDIR=$WORK/release
else
	RELDIR=$DIR
fi
read_record "$RELDIR"
verify_archives

DOCKER_HOME=$(mktemp -d "${TMPDIR:-/tmp}/satelle-2-infra-docker.XXXXXX")
LOGGED_IN=0

registry_login() {
	[ "$LOGGED_IN" = 0 ] || return 0
	printf '%s' "$FLY_API_TOKEN" | DOCKER_CONFIG="$DOCKER_HOME" docker login registry.fly.io --username x --password-stdin >/dev/null ||
		fail "$APP: step login: docker login to registry.fly.io failed; nothing was pushed to $APP, and the apps after it were not deployed"
	LOGGED_IN=1
}

app_status() {
	if st=$(fly_cli status --app "$APP" --json 2>"$WORK_ERR"); then
		check_app_org "$st"
		return 0
	fi
	if grep -qi 'could not find app\|app not found' "$WORK_ERR"; then
		return 1
	fi
	fail "$APP: step status: flyctl status --app $APP failed ($(head -n 1 "$WORK_ERR")); it and the apps after it were not deployed"
}

push_image() {
	image_of "$APP_KIND"
	loaded=$(DOCKER_CONFIG="$DOCKER_HOME" docker load --input "$RELDIR/$ARCHIVE") ||
		fail "$APP: step load: docker load of $ARCHIVE failed; nothing was pushed to $APP, and the apps after it were not deployed"
	src=$(printf '%s\n' "$loaded" | sed -n -e 's/^Loaded image: //p' -e 's/^Loaded image ID: //p' | tail -n 1)
	[ -n "$src" ] || fail "$APP: step load: docker load of $ARCHIVE named no image; nothing was pushed to $APP, and the apps after it were not deployed"
	TAGGED=registry.fly.io/$APP:$COMMIT
	DOCKER_CONFIG="$DOCKER_HOME" docker tag "$src" "$TAGGED" ||
		fail "$APP: step tag: docker tag $src $TAGGED failed; nothing was pushed to $APP, and the apps after it were not deployed"
	registry_login
	pushed=$(DOCKER_CONFIG="$DOCKER_HOME" docker push "$TAGGED") ||
		fail "$APP: step push: docker push $TAGGED failed; $APP was not deployed, and the apps after it were not deployed"
	digest=$(printf '%s\n' "$pushed" | sed -n 's/.*digest: \(sha256:[0-9a-f]\{64\}\).*/\1/p' | tail -n 1)
	[ -n "$digest" ] ||
		fail "$APP: step push: the registry reported no sha256 digest for $TAGGED, so it cannot be deployed by digest; $APP and the apps after it were not deployed"
	resolve_image "registry.fly.io/$APP@$digest"
	say "pushed   $APP: $TAGGED as $IMAGE"
}

healthz_commits() {
	MACHINES_JSON=$(fly_cli machines list --app "$APP" --json) ||
		fail "$APP: step healthz: could not list the machines of $APP after the deploy; the apps after it were not deployed"
	started=$(printf '%s' "$MACHINES_JSON" | jq -r '.[] | select(.state == "started") | .id')
	[ -n "$started" ] ||
		fail "$APP: step healthz: no machine of $APP is started after the deploy; the apps after it were not deployed"
	for m in $started; do
		try=1
		while :; do
			res=$(curl -q -sS --max-time 10 -H "Fly-Force-Instance-Id: $m" -w '\n%{http_code}' "https://$APP.fly.dev/healthz" 2>/dev/null || true)
			code=$(printf '%s\n' "$res" | tail -n 1)
			named=$(printf '%s\n' "$res" | sed '$d' | jq -r '.commit // empty' 2>/dev/null || true)
			if [ "$code" = 200 ] && [ "${#named}" -ge 7 ]; then
				case $COMMIT in
				"$named"*) break ;;
				esac
			fi
			[ "$try" -lt "$HEALTHZ_TRIES" ] ||
				fail "$APP: step healthz: machine $m answers /healthz with HTTP ${code:-none} naming commit '${named:-none}', not $COMMIT; the apps after it were not deployed"
			try=$((try + 1))
			sleep 5
		done
		say "healthz  $APP machine $m names commit $named of $COMMIT"
	done
}

DEPLOYED=''
SKIPPED=''
for a in $ORDER; do
	resolve_app "$a" any
	if ! app_status; then
		say "skip     $APP: not provisioned in Fly (no app $APP in organisation $ORG); nothing pushed or deployed to it"
		SKIPPED="$SKIPPED $APP"
		continue
	fi
	say "org      $APP is in organisation $ORG (flyctl status)"
	push_image
	fly_cli deploy --app "$APP" --config "$CONFIG" --image "$IMAGE" --wait-timeout 300 --yes ||
		fail "$APP: step deploy: flyctl deploy --image $IMAGE failed: look with fly status --app $APP; the apps after it were not deployed"
	healthz_commits
	DEPLOYED="$DEPLOYED $APP"
done
[ -n "$DEPLOYED" ] || fail "no app on fly/allow-list is provisioned in Fly (skipped:$SKIPPED), so release $VERSION was deployed nowhere"
say "deployed $VERSION (commit $COMMIT) to$DEPLOYED${SKIPPED:+; skipped, not provisioned:$SKIPPED}"
