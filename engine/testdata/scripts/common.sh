name=${0##*/}
echo "$SATELLE_ITEM" >> "$WORLD/ran/$name"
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
