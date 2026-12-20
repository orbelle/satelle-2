package integration

import "strings"

const approvedFunc = `approved() {
	ap_p="$1"
	ap_f=$(printf '%s\n' "$1" | sed -n 's/^Prompt file: //p')
	case "$1" in /*) ap_f=$1 ;; esac
	if [ -n "$ap_f" ] && [ -f "$ap_f" ]; then ap_p=$(cat "$ap_f"); fi
	echo APPROVED
	case "$ap_p" in
	*"An approval is APPROVED"*)
		ap_e=$(printf '%s\n' "$ap_p" | sed -n 's/^Check \([^:]*\): pass .*/gate:\1/p' | head -n 1)
		[ -n "$ap_e" ] || ap_e=$(printf '%s\n' "$ap_p" | sed -n 's|^+++ b/\(.*\)$|\1:1|p' | head -n 1)
		printf '%s\n' "$ap_p" | sed -n '/^Frozen criteria/,/^Diff /p' | sed -n 's/^\(AC[0-9][0-9]*\): .*/\1/p' |
			awk -v e="$ap_e" '!s[$0]++ { print $0 " " e " the approved change" }' ;;
	esac
}
`

func withApproved(script string) string {
	shebang, rest, _ := strings.Cut(script, "\n")
	return shebang + "\n" + approvedFunc + rest
}

func approvedFor(prompt string) []byte {
	out := "APPROVED\n"
	if !strings.Contains(prompt, "An approval is APPROVED") {
		return []byte(out)
	}
	evidence := ""
	for line := range strings.SplitSeq(prompt, "\n") {
		if rest, ok := strings.CutPrefix(line, "Check "); ok && evidence == "" {
			if name, result, ok := strings.Cut(rest, ": "); ok && strings.HasPrefix(result, "pass ") {
				evidence = "gate:" + name
			}
		}
	}
	for line := range strings.SplitSeq(prompt, "\n") {
		if file, ok := strings.CutPrefix(line, "+++ b/"); ok && evidence == "" {
			evidence = file + ":1"
		}
	}
	_, block, _ := strings.Cut(prompt, "Frozen criteria")
	block, _, _ = strings.Cut(block, "\nDiff ")
	seen := map[string]bool{}
	for line := range strings.SplitSeq(block, "\n") {
		id, _, ok := strings.Cut(line, ": ")
		if ok && strings.HasPrefix(id, "AC") && !seen[id] {
			seen[id] = true
			out += id + " " + evidence + " the approved change\n"
		}
	}
	return []byte(out)
}
