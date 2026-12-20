package kernel

import "strings"

const (
	OrchestratorRole = "orchestrator"
	IntakeRole       = "intake"
)

type Guard struct {
	Command, Role string
	Person        bool
}

var Guards = []Guard{
	{Command: "park", Role: OrchestratorRole, Person: true},
	{Command: "unpark", Role: OrchestratorRole, Person: true},
	{Command: "resume", Role: OrchestratorRole},
	{Command: "return", Role: OrchestratorRole},
	{Command: "land", Role: OrchestratorRole},
	{Command: "candidate abandon", Role: OrchestratorRole},
	{Command: "policy apply", Role: OrchestratorRole},
	{Command: "story new", Role: IntakeRole},
	{Command: "story confirm", Role: OrchestratorRole},
	{Command: "story cancel", Role: OrchestratorRole},
	{Command: "update", Role: OrchestratorRole},
	{Command: "story close", Role: OwnerRole},
	{Command: "story done", Role: OwnerRole},
	{Command: "principal add", Role: OwnerRole},
	{Command: "advisory accept", Role: OwnerRole},
	{Command: "policy apply --cancel", Role: OwnerRole},
	{Command: "hub token", Role: OwnerRole},
	{Command: "hub seed", Role: OwnerRole},
	{Command: "hub invite", Role: OwnerRole},
	{Command: "hub members", Role: OwnerRole},
}

func LeastRole(role string) []string {
	var out []string
	for _, g := range Guards {
		if g.Role == role {
			out = append(out, g.Command)
		}
	}
	return out
}

func GuardRule(command string) string {
	for _, g := range Guards {
		if g.Role == OwnerRole && strings.HasPrefix(g.Command, command+" ") {
			return "satelle " + command
		}
	}
	return "satelle " + command + " *"
}
