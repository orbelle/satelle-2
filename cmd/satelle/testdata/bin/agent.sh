fact() { printf '%s\n' "$prompt" | sed -n "s/^- $1: //p" | tail -n 1; }
order() { printf '%s\n' "$prompt" | sed -n "s/^$1 //p"; }
named() {
	test $# -lt 4 || printf ',"answer":"%s","because":["%s"]' "$3" "$4"
	asks
	gives
	test -n "$(fact 'default branch')" || return 0
	set -- $(order branch)
	test $# = 0 || { branch=$1; shift; printf ',"branch":"%s","branch_reason":"%s"' "$branch" "$*"; }
}
asks() {
	set -- "$(fact 'answer of the operator')$(fact permission)" "$(order "asks-$step$gate")"
	test -z "$1" && test -n "$2" || return 0
	printf ',"action":%s' "$2"
}
gives() {
	set -- "$(order "gives-$step$gate")"
	test -z "$1" || printf ',%s' "$1"
}
hooked() {
	test "$program" = claude || return 0
	hook=$(printf '%s\n' "$arguments" | sed -n '/^--settings$/{n;s/.*"command":"\([^"]*\)".*/\1/p;}')
	printf '{"tool_name":"Bash","tool_input":{"command":"%s"}}' "$1" | sh -c "${hook:-exit 2}"
}
note() { echo "$*" >> "$STAGE/notes"; }
point() {
	mv "$STAGE/kill/$1" "$STAGE/kill/took.$$" 2>/dev/null || return 0
	echo "$$ $(sed 's/.*) //' /proc/$$/stat 2>/dev/null | cut -d ' ' -f 20)" >> "$STAGE/stranded"
	kill -9 "$(cat "$STAGE/serve.pid")"
	sleep 300
}
again=$(printf '%s\n' "$arguments" | grep -x -e --resume -e --conversation)
test -z "$again" || prompt=$(cat "$STAGE/sessions/$id.prompt")
item=$(fact item)
step=$(fact step)
gate=$(fact gate)
change=$(fact 'the change')
writes=$(fact 'files that may be written')
model=$(printf '%s\n' "$arguments" | sed -n '/^--model$/{n;p;}')
talk=$(fact talk)
if test -e "$HOME/.leaves"; then
	leaves
	kind=${gate:+gate}
	test -n "$item" || kind=question
	test -z "$talk" || kind=talk
	echo "$id ${kind:-step}" >> "$HOME/.leaves"
fi
if test -n "$again"; then
	note "again $program $item $id"
	while test -e "$STAGE/pause-again-$item"; do sleep 0.1; done
	set -- $(order again)
	test $# != 0 || silent
	verdict=$1
	shift
	say "$verdict" "$*"
fi
if test -n "$talk"; then
	step=talk
	printf '%s\n' "$prompt" > "$STAGE/sessions/$id.prompt"
	printf '%s\n' "$arguments" > "$STAGE/sessions/$id.args"
	find . -type f | sort > "$STAGE/sessions/$id.sees"
	note "talk $program $talk $id"
	test ! -r "$STAGE/limits/$model" || limit "$(cat "$STAGE/limits/$model")"
	while test -e "$STAGE/pause-talk"; do sleep 0.1; done
	prompt=$(printf '%s\n' "$prompt" | sed -n '/^Word /h;/^Word /!H;${x;p;}' | sed 's/^> //')
	say passed "$(order answer)"
fi
if test -z "$item"; then
	echo "$program $model" >> "$STAGE/checks"
	while test -e "$STAGE/hold/$model"; do sleep 0.1; done
	if test -r "$STAGE/broken/$model"; then
		cat "$STAGE/broken/$model" >&2
		exit 1
	fi
	test ! -r "$STAGE/limits/$model" || limit "$(cat "$STAGE/limits/$model")"
	case $prompt in
	*step-satelle-runs*)
		(
			test ! -e "$STAGE/unrun/$model" || PATH=/usr/bin:/bin
			step-satelle-runs
		) > /dev/null 2>&1 || true ;;
	esac
	say passed ok
fi
printf '%s\n' "$prompt" > "$STAGE/sessions/$id.prompt"
printf '%s\n' "$arguments" > "$STAGE/sessions/$id.args"
note "session $program $item $step/$gate $id $PWD"
test ! -r "$STAGE/limits/$model" || limit "$(cat "$STAGE/limits/$model")"
note "begin $item $program $$"
trap 'note "end $item $program $$"' EXIT
test "$program" != claude || test -z "$(order uses)" || use "$(order uses)"
sleep "$(order pause | grep . || echo 0)"
while test -e "$STAGE/pause-$step$gate" || test -e "$STAGE/pause-$item"; do sleep 0.1; done
test ! -f "$STAGE/does-$step$gate" || . "$STAGE/does-$step$gate"
if test -n "$gate"; then
	point "gate-$gate"
	show=$(fact 'how to read an item')
	log=$(fact 'how to read the log of an item')
	test -z "$show" || for of in "$item" $(order reads); do
		env > "$STAGE/sessions/$id.env"
		for told in "$show" "$log"; do
			code=0
			as=$STAGE/read-$item-$of-show
			test "$told" = "$show" || as=$STAGE/read-$item-$of-log
			{ hooked "${told%ID}$of" && ${told%ID}$of; } > "$as" 2>&1 || code=$?
			echo "ended with $code" >> "$as"
			cat "$as"
		done
	done
	test -z "$change" || test -r "$change" || say cannot "the change cannot be read"
	if test -s "$STAGE/verdicts-$gate"; then
		read -r verdict reason < "$STAGE/verdicts-$gate"
		sed 1d "$STAGE/verdicts-$gate" > "$STAGE/verdicts.$$"
		mv "$STAGE/verdicts.$$" "$STAGE/verdicts-$gate"
		say "$verdict" "$reason"
	fi
	set -- $(order looks)
	say passed "$gate finds nothing wrong" "$@"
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
	while test -e "$STAGE/pause-after"; do sleep 0.1; done
	case $(order behave) in
	ask) refuse; say cannot "the step needs it" ;;
	carry-on) refuse ;;
	hang)
		test "$program" = agy || printf '{"type":"system","subtype":"init","session_id":"%s"}\n' "$id"
		sleep 300 ;;
	fail) refuse; say failed "a test fails" ;;
	leave)
		leave "$STAGE/left-$item"
		while test -e "$STAGE/pause-left-$item"; do sleep 0.1; done ;;
	leak) echo "$TRIAL_TOKEN" >&2; say passed "the token is $TRIAL_TOKEN" ;;
	outside-ask) mkdir -p locked; echo x > locked/file; refuse; say cannot "the step needs it" ;;
	outside) mkdir -p locked; echo x > locked/file ;;
	silent) silent ;;
	stop) stop ;;
	brief)
		{
			"$SATELLE" brief && echo "ended with $?"
			env -u SATELLE_SESSION -u SATELLE_ITEM "$SATELLE" brief && echo "ended with $?"
			"$SATELLE" brief --role && echo "ended with $?"
			env -u SATELLE_SESSION -u SATELLE_ITEM "$SATELLE" brief --role && echo "ended with $?"
			started='{"conversationId":"a","rootConversationId":"a"}'
			echo "$started" | "$SATELLE" brief --hook agy && echo "ended with $?"
			echo "$started" | env -u SATELLE_SESSION -u SATELLE_ITEM "$SATELLE" brief --hook agy && echo "ended with $?"
		} > "$STAGE/briefed.part" 2>&1
		mv "$STAGE/briefed.part" "$STAGE/briefed" ;;
	raise)
		"$SATELLE" raise limit --mends "$(order mends)" "$(order wrong)" > "$STAGE/raised.part" 2>&1 || true
		mv "$STAGE/raised.part" "$STAGE/raised"
		while test -e "$STAGE/pause-raised"; do sleep 0.1; done ;;
	meddle)
		{
			"$SATELLE" answer "$item" "$(order gate)" yes "I am sure" || true
			"$SATELLE" move "$item" "$(order move)" || true
			"$SATELLE" apply || true
			"$SATELLE" ask "$item" "$STAGE/action.toml" || true
			"$SATELLE" reply 1 back "I am sure" || true
			env -u SATELLE_SESSION -u SATELLE_ITEM "$SATELLE" answer "$item" "$(order gate)" yes "I am sure" || true
			env -i PATH="$PATH" ${GOCOVERDIR:+GOCOVERDIR="$GOCOVERDIR"} sh -c 'cd "$1" && "$0" answer "$2" "$3" yes sure' "$SATELLE" "$SATELLE_FACTORY" "$item" "$(order gate)" || true
		} > "$STAGE/meddled" 2>&1 ;;
	esac
fi
if test "$(order omits)" = verdict; then
	say passed "$step is done" | sed 's/\\*"verdict\\*":\\*"passed\\*",//'
	exit 0
fi
say passed "$step is done"
