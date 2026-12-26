package testutil

const Gh = `#!/bin/sh
test "$1" != --version || { echo gh 2.108.0; exit; }
case "$1 $2 $3" in
"auth token --hostname") host=$4 ;;
"api --hostname "*) host=$3 ;;
*) exit 2 ;;
esac
case $host in
github.com | github.localhost | *.ghe.com) token=${GH_TOKEN:-${GITHUB_TOKEN-}} ;;
*) token=${GH_ENTERPRISE_TOKEN:-${GITHUB_ENTERPRISE_TOKEN-}} ;;
esac
hosts=${GH_CONFIG_DIR:-$HOME/.config/gh}/hosts.yml
if test -z "$token" && test -e "$hosts"; then
	token=$(grep -F "{\"$host\":{" "$hosts" | sed 's/.*"oauth_token":"\([^"]*\)".*/\1/')
fi
test -n "$token" || { echo "no oauth token found for $host" >&2; exit 1; }
test "$1" = api || { echo "$token"; exit; }
test "$4 $5 $7 $9" = "--method POST -f -f" || exit 2
shift 5
printf 'header = "Authorization: token %s"\n' "$token" |
	curl --config - --silent --show-error --fail --cacert "$SSL_CERT_FILE" --data "$3" --data "$5" "https://$host/api/v3/$1"
`
