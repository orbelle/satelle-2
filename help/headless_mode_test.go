package help

import (
	"strings"
	"testing"
)

func TestAC5HelpWorkflowsSaysTheDriverRunsHeadlessClaudeInModeAutoAndWhy(t *testing.T) {
	topic, ok := Lookup("workflows")
	if !ok {
		t.Fatal("no topic workflows")
	}
	for _, want := range []string{
		"the driver runs every headless claude performer",
		"in --permission-mode auto, whatever mode the launch names",
		"a headless claude session runs no command in any other mode",
		"including the substrate story that",
		"auto or bypassPermissions",
		"satelle show (mode:) and the session log say the driver replaced it",
	} {
		if !strings.Contains(strings.Join(strings.Fields(topic.Body), " "), want) {
			t.Errorf("help workflows lacks %q", want)
		}
	}
}
