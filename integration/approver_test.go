package integration

import "strings"

const approvedFunc = `approved() {
	ap_p="$1"
	ap_f=$(printf '%s\n' "$1" | sed -n 's/^Prompt file: //p')
	case "$1" in /*) ap_f=$1 ;; esac
	if [ -n "$ap_f" ] && [ -f "$ap_f" ]; then ap_p=$(cat "$ap_f"); fi
	echo APPROVED
	case "$ap_p" in
	*"You are the approver"*)
		ap_g=$(printf '%s\n' "$ap_p" | sed -n 's/^Workflow .* gate \([^ ]*\) (approval) round .*/\1/p' | head -n 1)
		printf '%s\n' "$ap_p" | sed -n '/^Frozen criteria/,/^Diff /p' | sed -n 's/^\(AC[0-9][0-9]*\): .*/\1/p' |
			awk -v g="$ap_g" '!s[$0]++ { print $0 " gate:" g " the approved station" }' ;;
	esac
}
`

func withApproved(script string) string {
	shebang, rest, _ := strings.Cut(script, "\n")
	return shebang + "\n" + approvedFunc + rest
}

func approvedFor(prompt string) []byte {
	out := "APPROVED\n"
	if !strings.Contains(prompt, "You are the approver") {
		return []byte(out)
	}
	gate := ""
	for line := range strings.SplitSeq(prompt, "\n") {
		if rest, ok := strings.CutPrefix(line, "Workflow "); ok && gate == "" {
			if _, after, ok := strings.Cut(rest, " gate "); ok {
				gate, _, _ = strings.Cut(after, " ")
			}
		}
	}
	_, block, _ := strings.Cut(prompt, "Frozen criteria")
	block, _, _ = strings.Cut(block, "\nDiff ")
	seen := map[string]bool{}
	for line := range strings.SplitSeq(block, "\n") {
		id, _, ok := strings.Cut(line, ": ")
		if ok && strings.HasPrefix(id, "AC") && !seen[id] {
			seen[id] = true
			out += id + " gate:" + gate + " the approved station\n"
		}
	}
	return []byte(out)
}
