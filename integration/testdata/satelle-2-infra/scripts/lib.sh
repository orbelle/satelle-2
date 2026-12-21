# shellcheck shell=sh
# lib.sh: shared by the scripts in this directory. POSIX sh; sourced, never run.
#
# Every script here refuses rather than guesses. It refuses:
#   - a Fly organisation setting (fly/org) that is missing, empty or not an
#     organisation slug, and the 1.x production organisation (DENIED_ORGS
#     below) whatever fly/org or the environment (FLY_ORG) says; sourcing this
#     file resolves ORG, so every script refuses before it calls any CLI;
#   - an existing app whose organisation, as flyctl status reports it, is not
#     ORG: checked before anything on the app changes;
#   - an app that is not on fly/allow-list, the 1.x production app names
#     (DENIED_APPS below) and the retired peer-deployed app (RETIRED_APPS)
#     whatever the allow-list says;
#   - a fly.toml primary_region that is not on fly/regions (the regions Fly
#     offers for new resources), and syd by name, closed to new resources;
#   - an unresolved owner placeholder (__OWNER_SET_ME_...) in what it would use;
#   - an image that is not pinned by digest or by a full 40-hex commit SHA,
#     and the retired satelle-dev image (RETIRED_GHCR_IMAGE below);
#   - a retired SATELLE_DEV_* setting in a server's fly.toml;
#   - in scripts/dns.sh and scripts/cert.sh: the DNS zone apex and the 1.x
#     hosts (DENIED_HOST_LABELS below, owned by satelle-server-infra), and any
#     host not on dns/hosts (or, for dns.sh, in dns/records), whatever those
#     files say;
#   - a missing Fly token, and any Fly token that is not a macaroon (FlyV1 ...),
#     so a person's login session or personal token is never used. flyctl runs
#     with an empty, private HOME, so ~/.fly/config.yml is never read.
# Secret values move only through stdin and the environment, never argv, never
# a file in git, and are never printed.

set -eu

PLACEHOLDER='__OWNER_SET_ME_'
PLACEHOLDER_RE='__OWNER_SET_ME_[A-Z0-9_]+__'
# The 1.x production apps. Refused by name, whatever fly/allow-list says.
DENIED_APPS='satelle-server satelle-vault'
# The 1.x peer-deployed app in the 1.x production organisation: retired at
# cut-over (infra-01), never adopted or reused.
RETIRED_APPS='satelle-hub'
# The 1.x production organisation. Refused by name, whatever fly/org or the
# environment says.
DENIED_ORGS='satelle-server'
SERVER_GHCR_IMAGE=ghcr.io/orbelle/satelle-2-server
RETIRED_GHCR_IMAGE=ghcr.io/orbelle/satelle-dev
# The DNS zone scripts/dns.sh writes to (at Porkbun) and scripts/cert.sh
# certifies hosts in.
DNS_ZONE=satelle.dev
# The 1.x hosts in DNS_ZONE, owned by satelle-server-infra. They, anything
# beneath them, and the zone apex are refused by name, whatever dns/hosts or
# dns/records says.
DENIED_HOST_LABELS='www api vault'
INFRA_ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
HOSTS_FILE="$INFRA_ROOT/dns/hosts"
# shellcheck disable=SC2034 # read by scripts/dns.sh
RECORDS_FILE="$INFRA_ROOT/dns/records"
ALLOW_LIST="$INFRA_ROOT/fly/allow-list"
ORG_FILE="$INFRA_ROOT/fly/org"
# The regions Fly offers for new resources, one per line: the one list.
REGIONS_FILE="$INFRA_ROOT/fly/regions"
INFISICAL_CONF="$INFRA_ROOT/infisical.conf"
INF_PROJECT_NAME=satelle-dev-infra
FLY_HOME=''
FLYCTL=''

refuse() {
	printf '%s: refused: %s\n' "$PROG" "$*" >&2
	exit 1
}
fail() {
	printf '%s: failed: %s\n' "$PROG" "$*" >&2
	exit 1
}
usage() {
	printf 'usage: %s\n' "$USAGE" >&2
	exit 2
}
say() { printf '%s: %s\n' "$PROG" "$*"; }

cleanup() {
	if [ -n "$FLY_HOME" ]; then
		rm -rf "$FLY_HOME"
	fi
}

require_tool() {
	command -v "$1" >/dev/null 2>&1 || refuse "$1 is not installed"
}

# listed_apps prints the apps fly/allow-list names, one per line.
listed_apps() {
	sed -e 's/#.*//' "$ALLOW_LIST" | awk 'NF { print $1 }'
}

app_kind() {
	sed -e 's/#.*//' "$ALLOW_LIST" | awk -v a="$1" '$1 == a { print (NF > 1 ? $2 : "server"); exit }'
}

listed_apps_of() {
	for listed in $(listed_apps); do
		[ "$(app_kind "$listed")" != "$1" ] || printf '%s\n' "$listed"
	done
}

kind_script() {
	case $1 in
	site) printf 'scripts/deploy-site.sh' ;;
	*) printf 'scripts/deploy.sh' ;;
	esac
}

kind_image() {
	printf '@running'
}

# check_org SLUG WHERE refuses the 1.x production organisation and anything
# that is not a Fly organisation slug.
check_org() {
	for denied in $DENIED_ORGS; do
		[ "$1" != "$denied" ] || refuse "organisation $1 ($2) is the 1.x production organisation: Satelle 2 never targets it, whatever fly/org or the environment says"
	done
	case $1 in
	'' | -* | *- | *[!a-z0-9-]*) refuse "the Fly organisation setting is invalid: '$1' ($2) is not a Fly organisation slug" ;;
	esac
}

# resolve_org sets ORG from fly/org (one slug on one line), or refuses. A
# FLY_ORG in the environment may only repeat it.
resolve_org() {
	[ -f "$ORG_FILE" ] || refuse "the Fly organisation setting is missing: no fly/org (it names the organisation, satelle-2)"
	orgs=$(sed -e 's/#.*//' -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' "$ORG_FILE" | grep -v '^$' || true)
	[ -n "$orgs" ] || refuse "the Fly organisation setting is missing: fly/org names no organisation (it names satelle-2)"
	n=$(printf '%s\n' "$orgs" | wc -l | tr -d '[:space:]')
	[ "$n" = 1 ] || refuse "the Fly organisation setting is invalid: fly/org names $n organisations, not one"
	check_org "$orgs" fly/org
	if [ -n "${FLY_ORG:-}" ]; then
		check_org "$FLY_ORG" "FLY_ORG in the environment"
		[ "$FLY_ORG" = "$orgs" ] || refuse "FLY_ORG in the environment ($FLY_ORG) is not the organisation fly/org names ($orgs)"
	fi
	ORG=$orgs
}

# app_org JSON prints the organisation slug in flyctl status --json output.
app_org() {
	printf '%s' "$1" | jq -r '(.Organization.Slug // .Organization.slug // .organization.slug // .organization.Slug // empty)' 2>/dev/null || true
}

# check_app_org JSON refuses unless the app's reported organisation is ORG.
check_app_org() {
	got=$(app_org "$1")
	[ -n "$got" ] || refuse "flyctl status --app $APP --json reports no organisation; nothing changed"
	for denied in $DENIED_ORGS; do
		[ "$got" != "$denied" ] || refuse "$APP is in organisation $got, the 1.x production organisation: this repository never touches it; nothing changed"
	done
	[ "$got" = "$ORG" ] || refuse "$APP is in organisation $got, not $ORG (fly/org); nothing changed"
}

# verify_app_org refuses unless APP exists and is in ORG. Run it before
# anything that changes the app (deploy, secrets, an image push).
verify_app_org() {
	st=$(fly_cli status --app "$APP" --json 2>/dev/null) ||
		refuse "could not read the status of $APP (create it first with scripts/provision.sh); nothing changed"
	check_app_org "$st"
	say "org      $APP is in organisation $ORG (flyctl status)"
}

# resolve_app APP|@only sets APP, APP_DIR and CONFIG, or refuses.
resolve_app() {
	[ -f "$ALLOW_LIST" ] || refuse "no allow-list at fly/allow-list"
	app=$1
	want_kind=${2:-server}
	if [ "$app" = "@only" ]; then
		only_kind=$want_kind
		[ "$only_kind" != any ] || only_kind=server
		n=$(listed_apps_of "$only_kind" | wc -l | tr -d '[:space:]')
		[ "$n" = 1 ] || refuse "@only needs exactly one $only_kind app in fly/allow-list (it lists $n)"
		app=$(listed_apps_of "$only_kind")
	fi
	case $app in
	'' | -* | *[!a-z0-9-]*) refuse "'$app' is not a Fly app name" ;;
	esac
	for denied in $DENIED_APPS; do
		[ "$app" != "$denied" ] || refuse "$app is a 1.x production app; this repository never touches it, whatever fly/allow-list says"
	done
	for retired in $RETIRED_APPS; do
		[ "$app" != "$retired" ] || refuse "$app is the legacy peer-deployed app in the 1.x production organisation, retired at cut-over: Satelle 2 never adopts or reuses it, whatever fly/allow-list says"
	done
	listed_apps | grep -Fxq -- "$app" || refuse "app $app is not on the allow-list (fly/allow-list)"
	APP_KIND=$(app_kind "$app")
	case $APP_KIND in
	server | site) ;;
	*) refuse "fly/allow-list gives $app the kind '$APP_KIND': an app is a server (the default) or a site" ;;
	esac
	if [ "$want_kind" != any ] && [ "$want_kind" != "$APP_KIND" ]; then
		refuse "$app is a $APP_KIND app, and this script is for the $want_kind: $APP_KIND apps are deployed with $(kind_script "$APP_KIND"); nothing was read or changed"
	fi
	APP=$app
	APP_DIR="$INFRA_ROOT/fly/apps/$APP"
	CONFIG="$APP_DIR/fly.toml"
	[ -f "$CONFIG" ] || refuse "no fly/apps/$APP/fly.toml"
	grep -Eq "^app[[:space:]]*=[[:space:]]*\"$APP\"" "$CONFIG" || refuse "fly/apps/$APP/fly.toml does not declare app = \"$APP\""
}

# offered_regions prints the regions on fly/regions, one per line.
offered_regions() {
	sed -e 's/#.*//' -e 's/[[:space:]]//g' "$REGIONS_FILE" | grep -v '^$' || true
}

# resolve_region sets REGION to CONFIG's primary_region, or refuses one that is
# missing, syd (closed to new resources), or not on fly/regions. The app's
# volume, IPs and machine are all placed in it.
resolve_region() {
	REGION=$(sed -n 's/^primary_region[[:space:]]*=[[:space:]]*"\([a-z0-9]*\)".*/\1/p' "$CONFIG" | head -n 1)
	[ -n "$REGION" ] || refuse "fly/apps/$APP/fly.toml sets no primary_region"
	[ -f "$REGIONS_FILE" ] || refuse "no fly/regions (the regions Fly offers for new resources)"
	[ "$REGION" != syd ] || refuse "fly/apps/$APP/fly.toml: primary_region syd is closed to new resources at Fly (no new volume, IP or machine can be placed there; only the 1.x machines already in syd keep running): use a region on fly/regions"
	offered_regions | grep -Fxq -- "$REGION" || refuse "fly/apps/$APP/fly.toml: primary_region $REGION is not on fly/regions, the regions Fly offers for new resources ($(offered_regions | tr '\n' ' ' | sed 's/ *$//'))"
}

# toml_string KEY FILE prints the first KEY = "value" in FILE (flat keys only).
toml_string() {
	sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*\"\([^\"]*\)\".*/\1/p" "$2" | head -n 1
}

# refuse_placeholders FILE... refuses when any file holds an owner placeholder.
refuse_placeholders() {
	if grep -HnE -- "$PLACEHOLDER_RE" "$@" >&2; then
		refuse "unresolved owner placeholders (listed above): the owner supplies these values first (README.md, What the owner provides)"
	fi
}

# resolve_image REF|@pinned sets IMAGE to a pinned reference, or refuses.
# @pinned reads fly/apps/APP/image, the reviewed pin in git.
resolve_image() {
	ref=$1
	if [ "$ref" = "@pinned" ]; then
		if [ ! -f "$APP_DIR/image" ] && [ "${APP_KIND:-server}" = server ]; then
			refuse "fly/apps/$APP/image does not exist: a satelle-2 release reaches $APP only through scripts/release-deploy.sh, by digest, so this repository pins none; a deploy of this repository's config (size, env, secrets) keeps the image the app runs: scripts/deploy.sh $APP @running; nothing was read or changed"
		fi
		[ -f "$APP_DIR/image" ] || refuse "no fly/apps/$APP/image to read @pinned from"
		refuse_placeholders "$APP_DIR/image"
		ref=$(sed -e 's/#.*//' -e 's/[[:space:]]//g' "$APP_DIR/image" | grep -v '^$' | head -n 1 || true)
	fi
	[ -n "$ref" ] || refuse "no image reference"
	case $ref in
	*"$PLACEHOLDER"*) refuse "the image reference is an unresolved placeholder" ;;
	esac
	if ! printf '%s\n' "$ref" | grep -Eq '(@sha256:[0-9a-f]{64}|:[0-9a-f]{40})$'; then
		refuse "image $ref is not pinned: give a digest (@sha256:<64 hex>) or a full 40-hex commit SHA tag; a moving tag (:main, :latest, a version, a short SHA) is refused"
	fi
	name=$(printf '%s\n' "$ref" | sed -E 's/(@sha256:[0-9a-f]{64}|:[0-9a-f]{40})$//')
	if [ "${APP_KIND:-server}" = site ]; then
		[ "$name" = "registry.fly.io/$APP" ] ||
			refuse "image repository $name is not registry.fly.io/$APP: the site runs only the satelle-site image satelle-2 builds and pushes there"
		IMAGE=$ref
		return 0
	fi
	case $name in
	"registry.fly.io/$APP" | "$SERVER_GHCR_IMAGE") ;;
	"$RETIRED_GHCR_IMAGE") refuse "image repository $name is the retired satelle-dev image: its binary reads SATELLE_DEV_* settings, which the server's fly.toml no longer holds; pin registry.fly.io/$APP or $SERVER_GHCR_IMAGE, built from satelle-server.Dockerfile" ;;
	*) refuse "image repository $name is neither registry.fly.io/$APP nor $SERVER_GHCR_IMAGE" ;;
	esac
	# shellcheck disable=SC2034 # read by the scripts that source this file
	IMAGE=$ref
}

# shellcheck disable=SC2034
choose_image() {
	RUNNING=0
	if [ "$1" = @running ]; then
		[ "$2" = 0 ] || refuse "--first deploys onto an app with no machine, so there is no running image to keep: name the image satelle-2 pushed; nothing was read or changed"
		RUNNING=1
		IMAGE="<the image $APP runs>"
		return 0
	fi
	[ "$2" = 1 ] || refuse "$1 would change the image $APP runs: a satelle-2 release is swapped in only by scripts/release-deploy.sh, and $(kind_script "$APP_KIND") applies fly.toml, secrets and first deploys only; apply this repository's config on the image the machines run with $(kind_script "$APP_KIND") $APP @running; nothing was read or changed"
	resolve_image "$1"
}

digest_of() {
	printf '%s\n' "$1" | sed -n 's/.*@\(sha256:[0-9a-f]\{64\}\)$/\1/p'
}

machine_field() {
	printf '%s' "$MACHINES_JSON" | jq -r --argjson i "$1" ".[\$i]$2 // empty"
}

# shellcheck disable=SC2034
select_machine() {
	MACHINE_STATE=$(machine_field "$1" .state)
	MACHINE_ID=$(machine_field "$1" .id)
	MACHINE_IMAGE=$(machine_field "$1" .config.image)
	MACHINE_DIGEST=$(machine_field "$1" .image_ref.digest)
}

machine_digest() {
	d=$(digest_of "$MACHINE_IMAGE")
	[ -n "$d" ] || d=$MACHINE_DIGEST
	printf '%s\n' "$d"
}

keep_running_image() {
	[ "$MACHINES" -ge 1 ] || refuse "$APP has no machine, so there is no running image to keep: the first deploy is --first with the image satelle-2 pushed; nothing changed"
	select_machine 0
	keep=$(machine_digest)
	printf '%s\n' "$keep" | grep -Eqx 'sha256:[0-9a-f]{64}' ||
		refuse "machine $MACHINE_ID reports no image digest (image '$MACHINE_IMAGE'), so the image it runs cannot be kept by digest: look with fly machine status $MACHINE_ID --app $APP; nothing changed"
	repo=$(printf '%s\n' "$MACHINE_IMAGE" | sed -E -e 's/@sha256:[0-9a-f]{64}$//' -e 's|^(([^/]*/)*[^/:]*):[^/]*$|\1|')
	[ -n "$repo" ] || refuse "machine $MACHINE_ID reports no image repository; nothing changed"
	first_image=$MACHINE_IMAGE
	i=1
	while [ "$i" -lt "$MACHINES" ]; do
		select_machine "$i"
		[ "$(machine_digest)" = "$keep" ] ||
			refuse "the machines of $APP run different images ($first_image and $MACHINE_IMAGE on $MACHINE_ID), so there is no one running image to keep: satelle-2's deploy on main settles the image; nothing changed"
		i=$((i + 1))
	done
	resolve_image "$repo@$keep"
	say "running  $first_image: kept as $IMAGE (on $MACHINES machine(s))"
}

# check_settings refuses settings in CONFIG that the server would reject.
check_settings() {
	retired=$(sed -n 's/^[[:space:]]*\(SATELLE_DEV_[A-Za-z0-9_]*\)[[:space:]]*=.*/\1/p' "$CONFIG" | tr '\n' ' ' | sed 's/ *$//')
	[ -z "$retired" ] ||
		refuse "fly/apps/$APP/fly.toml sets $retired: the SATELLE_DEV_* settings are retired and satelle-server refuses to start while any is set; rename each to its SATELLE_SERVER_* form"
	for key in SATELLE_SERVER_BASE_URL SATELLE_SERVER_OIDC_ISSUER; do
		v=$(toml_string "$key" "$CONFIG")
		case $v in
		https://?*) ;;
		*) refuse "$key in fly/apps/$APP/fly.toml must be an https:// URL" ;;
		esac
	done
	base=$(toml_string SATELLE_SERVER_BASE_URL "$CONFIG")
	case ${base#https://} in
	*/*) refuse "SATELLE_SERVER_BASE_URL must be an origin with no path or trailing slash (SPEC 17.3)" ;;
	esac
	site_url=$(toml_string SATELLE_SERVER_SITE_URL "$CONFIG")
	[ -z "$site_url" ] || check_origin SATELLE_SERVER_SITE_URL "$site_url"
	# The issuer is compared exactly with the discovery document's "issuer",
	# never normalised (docs/HOSTING.md), so a trailing slash would never match.
	case $(toml_string SATELLE_SERVER_OIDC_ISSUER "$CONFIG") in
	*/) refuse "SATELLE_SERVER_OIDC_ISSUER must have no trailing slash: it is the issuer exactly as the provider's discovery document states it" ;;
	esac
	for key in SATELLE_SERVER_OIDC_CLIENT_ID SATELLE_SERVER_OIDC_NAMESPACE SATELLE_SERVER_OWNER_EMAIL SATELLE_SERVER_OWNER_PRINCIPAL; do
		[ -n "$(toml_string "$key" "$CONFIG")" ] || refuse "$key is empty in fly/apps/$APP/fly.toml"
	done
	# The owner: the first sign-in whose ID token carries this email with
	# email_verified true binds to this principal. One @, a dot inside the
	# domain, all lower case, no space: the address as the provider reports it.
	email=$(toml_string SATELLE_SERVER_OWNER_EMAIL "$CONFIG")
	case $email in
	*@*@* | *[A-Z]* | *[[:space:]]* | *@.* | *. | *.@*) refuse "SATELLE_SERVER_OWNER_EMAIL ($email) is not a well-formed lower-case email address" ;;
	?*@?*.?*) ;;
	*) refuse "SATELLE_SERVER_OWNER_EMAIL ($email) is not a well-formed lower-case email address" ;;
	esac
	principal=$(toml_string SATELLE_SERVER_OWNER_PRINCIPAL "$CONFIG")
	case $principal in
	[a-z0-9]*) case $principal in *[!a-z0-9._-]*) refuse "SATELLE_SERVER_OWNER_PRINCIPAL ($principal) is not a lower-case principal name" ;; esac ;;
	*) refuse "SATELLE_SERVER_OWNER_PRINCIPAL ($principal) is not a lower-case principal name" ;;
	esac
	factory=$(toml_string SATELLE_SERVER_FACTORY "$CONFIG")
	case $factory in
	'' | *[!a-z0-9-]*) refuse "SATELLE_SERVER_FACTORY ($factory) in fly/apps/$APP/fly.toml must be the factory's slug: 1 to 63 lower-case letters, digits and hyphens" ;;
	esac
	[ "${#factory}" -le 63 ] || refuse "SATELLE_SERVER_FACTORY ($factory) in fly/apps/$APP/fly.toml is longer than 63 characters"
}

check_origin() {
	case $2 in
	https://?*) ;;
	*) refuse "$1 in fly/apps/$APP/fly.toml must be an https:// origin (SPEC 17.4.2), not '$2'" ;;
	esac
	case ${2#https://} in
	*/* | *'?'* | *'#'* | *@*) refuse "$1 in fly/apps/$APP/fly.toml must be an origin only, with no userinfo, path, query, fragment or trailing slash (SPEC 17.4.2), not '$2'" ;;
	esac
}

check_site_settings() {
	server_url=$(toml_string SATELLE_SITE_SERVER_URL "$CONFIG")
	[ -n "$server_url" ] || refuse "SATELLE_SITE_SERVER_URL is not set in fly/apps/$APP/fly.toml: the site stops without it"
	check_origin SATELLE_SITE_SERVER_URL "$server_url"
	[ "$(toml_string strategy "$CONFIG")" = rolling ] ||
		refuse "fly/apps/$APP/fly.toml: [deploy] strategy must be \"rolling\", so a failed release leaves the previous one serving"
	! grep -Eq '^[[:space:]]*\[\[?mounts' "$CONFIG" || refuse "fly/apps/$APP/fly.toml mounts a volume: the site is stateless and has none"
	[ ! -e "$APP_DIR/secrets" ] || refuse "fly/apps/$APP/secrets exists: the site takes no secrets"
}

# infisical_setting KEY prints KEY's value from infisical.conf.
infisical_setting() {
	sed -n "s/^$1=//p" "$INFISICAL_CONF" | sed -e 's/[[:space:]]*#.*//' -e 's/[[:space:]]*$//' | head -n 1
}

# require_infisical reads infisical.conf (this repository's own project) or
# refuses. The CLI authenticates as whoever ran "infisical login" on this
# machine, or as a machine identity whose access token is INFISICAL_TOKEN in
# the environment; no credential is ever passed on a command line here.
require_infisical() {
	[ -f "$INFISICAL_CONF" ] || refuse "no infisical.conf"
	INF_PROJECT=$(infisical_setting INFISICAL_PROJECT_ID)
	INF_ENV=$(infisical_setting INFISICAL_ENV)
	INF_DOMAIN=$(infisical_setting INFISICAL_DOMAIN)
	case $INF_PROJECT in
	'' | *"$PLACEHOLDER"*) refuse "INFISICAL_PROJECT_ID in infisical.conf is unset: the owner copies the $INF_PROJECT_NAME project's ID from Infisical (Project Settings) into infisical.conf (needed for $1)" ;;
	*[!A-Za-z0-9-]*) refuse "INFISICAL_PROJECT_ID in infisical.conf is not a project ID" ;;
	esac
	[ -n "$INF_ENV" ] || refuse "INFISICAL_ENV in infisical.conf is empty"
	[ -n "$INF_DOMAIN" ] || refuse "INFISICAL_DOMAIN in infisical.conf is empty"
	require_tool infisical
}

# secret_get NAME sets SECRET_VALUE from the Infisical project, or refuses.
secret_get() {
	require_infisical "$1"
	SECRET_VALUE=$(infisical secrets-manager secrets get "$1" --projectId "$INF_PROJECT" --env "$INF_ENV" --domain "$INF_DOMAIN" --plain --silent --expand=false 2>/dev/null) ||
		refuse "could not read $1 from Infisical ($INF_ENV): run infisical login, or export INFISICAL_TOKEN for a machine identity"
	case $SECRET_VALUE in
	'' | '*not found*') refuse "$1 is absent or empty in Infisical project $INF_PROJECT_NAME ($INF_ENV)" ;;
	esac
}

# require_fly_token [org] sets up flyctl with a macaroon token only, or
# refuses. Default: the app-scoped deploy token, FLY_API_TOKEN from the
# environment, else from Infisical. org: an organisation-scoped token for
# creating the app, from the environment only (never stored).
require_fly_token() {
	unset FLY_ACCESS_TOKEN || true
	if [ "${1:-}" = org ]; then
		hint="fly tokens create org $ORG --expiry 1h"
		[ -n "${FLY_API_TOKEN:-}" ] ||
			refuse "FLY_API_TOKEN is not set: ${FLY_TOKEN_FOR:-creating $APP} needs an organisation-scoped macaroon for $ORG in the environment ($hint); it is never read from Infisical"
	else
		hint="the one deploy token reaching every app on fly/allow-list (README.md, One deploy token)"
		given=${FLY_API_TOKEN:-}
		if [ -z "$given" ]; then
			secret_get FLY_API_TOKEN
			given=$SECRET_VALUE
			SECRET_VALUE=''
		fi
		FLY_API_TOKEN=$given
		given=''
	fi
	case $FLY_API_TOKEN in
	'FlyV1 '?*) ;;
	*) refuse "FLY_API_TOKEN is not a Fly macaroon token (FlyV1 ...): a personal token or login session is never used; the owner creates it: $hint" ;;
	esac
	export FLY_API_TOKEN
	FLYCTL=$(command -v flyctl || command -v fly || true)
	[ -n "$FLYCTL" ] || refuse "flyctl is not installed"
	FLY_HOME=$(mktemp -d "${TMPDIR:-/tmp}/satelle-2-infra-fly.XXXXXX")
	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM
}

# fly_cli runs flyctl with a private, empty HOME: only FLY_API_TOKEN authenticates.
fly_cli() {
	HOME=$FLY_HOME FLY_NO_UPDATE_CHECK=1 "$FLYCTL" "$@"
}

# app_secrets [required] prints the secret names fly/apps/APP/secrets lists,
# one per line (none when APP has no secrets file). A line is NAME, or NAME
# followed by the word optional: such a name may be staged, but deploy.sh does
# not yet require it on the app. With "required", only the names deploy.sh
# requires.
app_secrets() {
	[ -f "$APP_DIR/secrets" ] || return 0
	sed -e 's/#.*//' "$APP_DIR/secrets" | awk -v req="${1:-}" 'NF == 0 { next } req == "required" && $2 == "optional" { next } { print $1 }'
}

# --- Managed Postgres (scripts/postgres.sh) ------------------------------------

PG_DIR="$INFRA_ROOT/fly/postgres"

# pg_setting KEY prints KEY's value from PG_FILE (KEY=value lines).
pg_setting() {
	sed -n "s/^$1=//p" "$PG_FILE" | sed -e 's/[[:space:]]*#.*//' -e 's/[[:space:]]*$//' | head -n 1
}

# listed_clusters prints the clusters fly/postgres records, one per line.
listed_clusters() {
	[ -d "$PG_DIR" ] || return 0
	for f in "$PG_DIR"/*; do
		[ -f "$f" ] && basename "$f"
	done
}

# resolve_cluster NAME|@only sets PG_FILE and the PG_* settings from
# fly/postgres/NAME, or refuses: a cluster not recorded there, a setting
# missing or malformed, or an organisation that is not fly/org's.
resolve_cluster() {
	c=$1
	if [ "$c" = "@only" ]; then
		n=$(listed_clusters | wc -l | tr -d '[:space:]')
		[ "$n" = 1 ] || refuse "@only needs exactly one cluster in fly/postgres (it records $n)"
		c=$(listed_clusters)
	fi
	case $c in
	'' | -* | *[!a-z0-9-]*) refuse "'$c' is not a cluster name" ;;
	esac
	PG_FILE="$PG_DIR/$c"
	[ -f "$PG_FILE" ] || refuse "cluster $c is not recorded in fly/postgres"
	PG_ID=$(pg_setting id)
	PG_NAME=$(pg_setting name)
	PG_ORG=$(pg_setting organisation)
	PG_REGION=$(pg_setting region)
	PG_PLAN=$(pg_setting plan)
	PG_MAJOR=$(pg_setting postgres)
	PG_DATABASE=$(pg_setting database)
	PG_USER=$(pg_setting user)
	PG_ROLE=$(pg_setting role)
	PG_URL_SECRET=$(pg_setting url_secret)
	PG_ADMIN_URL_SECRET=$(pg_setting admin_url_secret)
	for kv in "id=$PG_ID" "name=$PG_NAME" "organisation=$PG_ORG" "region=$PG_REGION" "plan=$PG_PLAN" \
		"postgres=$PG_MAJOR" "database=$PG_DATABASE" "user=$PG_USER" "role=$PG_ROLE" \
		"url_secret=$PG_URL_SECRET" "admin_url_secret=$PG_ADMIN_URL_SECRET"; do
		[ -n "${kv#*=}" ] || refuse "fly/postgres/$c sets no ${kv%%=*}"
	done
	[ "$PG_NAME" = "$c" ] || refuse "fly/postgres/$c names the cluster $PG_NAME, not $c"
	case $PG_ID in
	*[!a-z0-9]*) refuse "fly/postgres/$c: id $PG_ID is not a cluster id" ;;
	esac
	case $PG_MAJOR in
	*[!0-9]*) refuse "fly/postgres/$c: postgres $PG_MAJOR is not a major version" ;;
	esac
	for v in "$PG_DATABASE" "$PG_USER" "$PG_ROLE" "$PG_PLAN" "$PG_REGION"; do
		case $v in
		*[!a-z0-9_-]*) refuse "fly/postgres/$c: '$v' is not a lower-case identifier" ;;
		esac
	done
	for v in "$PG_URL_SECRET" "$PG_ADMIN_URL_SECRET"; do
		case $v in
		*[!A-Z0-9_]*) refuse "fly/postgres/$c: '$v' is not a secret name" ;;
		esac
	done
	check_org "$PG_ORG" "fly/postgres/$c"
	PG_LEDGER_POOL=$(pg_setting ledger_pool)
	case $PG_LEDGER_POOL in
	'' | *[!0-9]* | 0*) refuse "fly/postgres/$c: ledger_pool '$PG_LEDGER_POOL' is not a positive whole number (one server machine's ledger pool)" ;;
	esac
	[ "$PG_ORG" = "$ORG" ] || refuse "cluster $c is in organisation $PG_ORG (fly/postgres/$c), not $ORG (fly/org)"
}

# --- DNS and certificates (scripts/dns.sh, scripts/cert.sh) -------------------

# check_host FQDN WHERE refuses the zone apex, the 1.x hosts (and anything
# beneath them), and anything that is not a lower-case host name in DNS_ZONE.
check_host() {
	h=$1
	[ "$h" != "$DNS_ZONE" ] ||
		refuse "$h ($2) is the apex of $DNS_ZONE, a 1.x record owned by satelle-server-infra: this repository never touches it, whatever dns/hosts or dns/records says"
	for l in $DENIED_HOST_LABELS; do
		case $h in
		"$l.$DNS_ZONE" | *".$l.$DNS_ZONE")
			refuse "$h ($2) is a 1.x record ($l.$DNS_ZONE, owned by satelle-server-infra): this repository never touches it, whatever dns/hosts or dns/records says" ;;
		esac
	done
	case $h in
	'' | .* | *. | *..* | *[!a-z0-9._-]*) refuse "'$h' ($2) is not a lower-case host name" ;;
	esac
	case $h in
	?*".$DNS_ZONE") ;;
	*) refuse "$h ($2) is not in the zone $DNS_ZONE" ;;
	esac
}

# dns_hosts prints dns/hosts as "HOST APP" lines, each checked, or refuses.
dns_hosts() {
	[ -f "$HOSTS_FILE" ] || refuse "no host allow-list at dns/hosts"
	sed -e 's/#.*//' -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/[[:space:]][[:space:]]*/ /g' "$HOSTS_FILE" | grep -v '^$' || true
}

# check_hosts_file refuses a dns/hosts line that is not "HOST APP" with HOST
# allowed by check_host and APP allowed by resolve_app, or a host listed twice.
check_hosts_file() {
	lines=$(dns_hosts)
	[ -n "$lines" ] || refuse "dns/hosts lists no host"
	while read -r h a extra; do
		[ -n "$h" ] || continue
		[ -n "$a" ] && [ -z "$extra" ] || refuse "dns/hosts: '$h${a:+ $a}${extra:+ $extra}' is not HOST APP"
		check_host "$h" dns/hosts
		resolve_app "$a" any
	done <<EOF
$lines
EOF
	dup=$(printf '%s\n' "$lines" | cut -d' ' -f1 | sort | uniq -d)
	[ -z "$dup" ] || refuse "dns/hosts lists $dup more than once"
}

# host_app HOST prints the app dns/hosts maps HOST to, or nothing.
host_app() {
	dns_hosts | awk -v h="$1" '$1 == h { print $2; exit }'
}

machine_checks() {
	ck_json=$(fly_cli status --app "$APP" --json 2>/dev/null || true)
	ck_line=$(printf '%s' "$ck_json" | jq -r '(.Machines // []) as $m | [($m | length), ([$m[] | select(.state == "started")] | length), ([$m[] | select(.state == "started" and ((.checks // []) | length) == 0)] | length), ([$m[] | .checks[]?] | length), ([$m[] | .checks[]? | select(.status == "passing")] | length)] | map(tostring) | join(" ")' 2>/dev/null || true)
	[ -n "$ck_line" ] || ck_line='0 0 0 0 0'
	read -r CK_ALL CK_STARTED CK_BARE CK_TOTAL CK_PASSING <<EOF
$ck_line
EOF
}

checks_summary() {
	printf '%s\n' "$CK_STARTED of $CK_ALL machine(s) started, $CK_BARE started with no check, $CK_PASSING/$CK_TOTAL checks passing"
}

every_machine_passing() {
	machine_checks
	[ "$CK_ALL" -ge "$1" ] && [ "$CK_STARTED" -eq "$CK_ALL" ] && [ "$CK_BARE" -eq 0 ] &&
		[ "$CK_TOTAL" -gt 0 ] && [ "$CK_PASSING" -eq "$CK_TOTAL" ]
}

# Every script that sources this file targets fly/org's organisation, or stops
# here, before it parses anything else or calls any CLI.
resolve_org
