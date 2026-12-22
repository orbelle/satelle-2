name=${0##*/}
note() { echo "$*" >> "$STAGE/notes"; }
point() {
	mv "$STAGE/kill/$1" "$STAGE/kill/took.$$" 2>/dev/null || return 0
	echo $$ >> "$STAGE/stranded"
	kill -9 "$(cat "$STAGE/serve.pid")"
	sleep 300
}
note "begin $SATELLE_ITEM $name$SATELLE_GATE $$"
trap 'note "end $SATELLE_ITEM $name$SATELLE_GATE $$"' EXIT
