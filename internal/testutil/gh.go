package testutil

const Gh = `#!/bin/sh
test "$1" != --version || { echo gh 2.108.0; exit; }
test "$1 $2 $3" = "auth token --hostname" || exit 2
case $4 in
github.com | github.localhost | *.ghe.com) token=${GH_TOKEN:-${GITHUB_TOKEN-}} ;;
*) token=${GH_ENTERPRISE_TOKEN:-${GITHUB_ENTERPRISE_TOKEN-}} ;;
esac
hosts=${GH_CONFIG_DIR:-$HOME/.config/gh}/hosts.yml
if test -z "$token" && test -e "$hosts"; then
	token=$(grep -F "{\"$4\":{" "$hosts" | sed 's/.*"oauth_token":"\([^"]*\)".*/\1/')
fi
test -n "$token" || { echo "no oauth token found for $4" >&2; exit 1; }
echo "$token"
`
