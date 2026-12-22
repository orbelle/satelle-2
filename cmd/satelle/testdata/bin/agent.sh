fact() { printf '%s\n' "$prompt" | sed -n "s/^- $1: //p" | tail -n 1; }
order() { printf '%s\n' "$prompt" | sed -n "s/^$1 //p"; }
note() { echo "$*" >> "$STAGE/notes"; }
point() {
	mv "$STAGE/kill/$1" "$STAGE/kill/took.$$" 2>/dev/null || return 0
	echo $$ >> "$STAGE/stranded"
	kill -9 "$(cat "$STAGE/serve.pid")"
	sleep 300
}
item=$(fact item)
refused='refused in the session before this one'
step=$(fact step)
gate=$(fact gate)
change=$(fact 'the change')
writes=$(fact 'files that may be written')
test -n "$item" || say passed ok
printf '%s\n' "$prompt" > "$STAGE/sessions/$id.prompt"
printf '%s\n' "$arguments" > "$STAGE/sessions/$id.args"
note "session $program $item $step/$gate $id $PWD"
model=$(printf '%s\n' "$arguments" | sed -n '/^--model$/{n;p;}')
test ! -r "$STAGE/limits/$model" || limit "$(cat "$STAGE/limits/$model")"
note "begin $item $program $$"
trap 'note "end $item $program $$"' EXIT
sleep "$(order pause | grep . || echo 0)"
if test -n "$gate"; then
	point "gate-$gate"
	test -z "$change" || test -r "$change" || say cannot "the change cannot be read"
	say passed "$gate finds nothing wrong"
fi
if test -n "$writes"; then
	point "agent-before"
	order make > "$STAGE/orders.$$"
	while read -r path words; do
		mkdir -p "$(dirname "$path")"
		if git cat-file -e "HEAD:./$path" 2> /dev/null; then
			echo "${words#* | }" > "$path"
		else
			echo "${words% | *}" > "$path"
		fi
	done < "$STAGE/orders.$$"
	order copy > "$STAGE/orders.$$"
	while read -r path from; do
		cp "$STAGE/$from" "$path"
	done < "$STAGE/orders.$$"
	rm "$STAGE/orders.$$"
	point "agent-after"
	case $(order behave) in
	ask) refuse; say cannot "the step needs it" ;;
	carry-on) refuse ;;
	hang) sleep 300 ;;
	fail) refuse; say failed "a test fails" ;;
	leak) echo "$TRIAL_TOKEN" >&2; say passed "the token is $TRIAL_TOKEN" ;;
	outside-ask) mkdir -p locked; echo x > locked/file; refuse; say cannot "the step needs it" ;;
	outside) mkdir -p locked; echo x > locked/file ;;
	silent) silent ;;
	stop) stop ;;
	stop-once) test -n "$(fact "$refused")" || stop ;;
	refuse-hang) refuse; sleep 300 ;;
	meddle)
		{
			"$SATELLE" answer "$item" "$(order gate)" yes "I am sure" || true
			"$SATELLE" move "$item" "$(order move)" || true
			"$SATELLE" apply || true
			env -u SATELLE_SESSION -u SATELLE_ITEM "$SATELLE" answer "$item" "$(order gate)" yes "I am sure" || true
			env -i PATH="$PATH" sh -c 'cd "$1" && "$0" answer "$2" "$3" yes sure' "$SATELLE" "$SATELLE_FACTORY" "$item" "$(order gate)" || true
		} > "$STAGE/meddled" 2>&1 ;;
	esac
fi
say passed "$step is done"
