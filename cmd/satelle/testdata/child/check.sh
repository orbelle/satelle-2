set -eu
for file in tests/*.sh; do
	sh "$file" || { echo "$file fails"; exit 1; }
done
test -n "${INTEGRATION:-}" || exit 0
sum=0
for file in parts/*; do
	sum=$((sum + $(cat "$file")))
done
test "$sum" -le 10 || { echo "the parts add up to $sum, and only 10 fit"; exit 1; }
