name=${0##*/}
echo "$SATELLE_ITEM" >> "$WORLD/ran/$name"
if [ -n "${SATELLE_ACTION:-}" ] && [ -e "$WORLD/state/action-$name" ]; then
	cat "$WORLD/state/action-$name" > "$SATELLE_ACTION"
fi
if [ -n "${SATELLE_WORDING:-}" ] && [ -e "$WORLD/state/wording-$name" ]; then
	cat "$WORLD/state/wording-$name" > "$SATELLE_WORDING"
fi
code=0
for told in "$WORLD/exits/$name".*; do
	if [ -e "$told" ] && mv "$told" "$WORLD/exits/taken.$$" 2>/dev/null; then
		read -r code < "$WORLD/exits/taken.$$"
		break
	fi
done
if [ "$code" != 0 ]; then
	echo "$name was told to exit $code"
	exit "$code"
fi
