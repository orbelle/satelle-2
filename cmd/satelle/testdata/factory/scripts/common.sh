name=${0##*/}
note() { echo "$*" >> "$STAGE/notes"; }
point() {
	mv "$STAGE/kill/$1" "$STAGE/kill/took.$$" 2>/dev/null || return 0
	echo "$$ $(sed 's/.*) //' /proc/$$/stat 2>/dev/null | cut -d ' ' -f 20)" >> "$STAGE/stranded"
	kill -9 "$(cat "$STAGE/serve.pid")"
	sleep 300
}
note "begin $SATELLE_ITEM $name$SATELLE_GATE $$"
trap 'note "end $SATELLE_ITEM $name$SATELLE_GATE $$"' EXIT
