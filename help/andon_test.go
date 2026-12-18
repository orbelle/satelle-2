package help

import (
	"strings"
	"testing"
)

func TestAC6HelpAndonShowsAnActionRequestWithAnActRaisedInsteadOfATypedCommand(t *testing.T) {
	topic, ok := Lookup("andon")
	if !ok {
		t.Fatal("no help andon")
	}
	for _, want := range []string{
		"kind = \"action\"",
		"act = [\"principal\", \"add\", \"driver\", \"--kind\", \"agent\", \"--roles\", \"driver\"]",
		"evidence = [",
		"raises an action request that carries the act, instead of asking a person to type a command",
		"Requests tab of satelle tui",
		"a approves, d denies",
	} {
		if !strings.Contains(topic.Body, want) {
			t.Errorf("help andon lacks %q", want)
		}
	}
}
