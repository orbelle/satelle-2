name=$(basename "$0")
echo "$SATELLE_ITEM" >> "$WORLD/ran/$name"
until mkdir "$WORLD/exits/lock" 2>/dev/null; do sleep 0.01; done
code=0
if [ -s "$WORLD/exits/$name" ]; then
	read -r code < "$WORLD/exits/$name"
	sed 1d "$WORLD/exits/$name" > "$WORLD/exits/$name.next"
	mv "$WORLD/exits/$name.next" "$WORLD/exits/$name"
fi
rmdir "$WORLD/exits/lock"
if [ "$code" != 0 ]; then
	echo "$name was told to exit $code"
	exit "$code"
fi
