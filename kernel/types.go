// Package kernel interprets factory declarations. It has no repository,
// provider, scheduling or delivery policy.
package kernel

// Flow is a directed graph. A station may have a normal and a failure route.
// Required nodes must be reachable from Start. Terminal nodes have no Next.
type Flow struct {
	Name     string `json:",omitempty"`
	Kind     string `json:",omitempty"`
	Prefix   string `json:",omitempty"`
	Version  int    `json:",omitempty"`
	Mode     Mode   `json:",omitempty"`
	Start    string
	Required []string
	Stations map[string]Station
	Migrate  Migration `json:",omitzero"`
	Risk     FlowRisk  `toml:"risk" json:",omitzero"`
	Recovery bool      `json:",omitempty"`
}

type Migration struct {
	From map[string]struct{ Stations map[string]string }
}

type Station struct {
	Next    string
	Failure string `toml:"return"` // Rework can target any station, including this one.
	Role    string
	Agent   string `json:",omitempty"`
	// Task and Risk let the driver select the performer from the agent pool
	// (SPEC 8.2) when no agent is pinned.
	Task     string   `json:",omitempty"`
	Risk     string   `json:",omitempty"`
	Skill    string   `json:",omitempty"`
	Worktree bool     `json:",omitempty"`
	Scope    Scope    `json:",omitzero"`
	Commands []string `json:",omitempty"`
	Outputs  []string `json:",omitempty"`
	Reads    []string `json:",omitempty"`
	Gates    []string `json:",omitempty"`
	Rounds   int      `json:",omitempty"`
	Extract  string   `json:",omitempty"`
	Command  string   `json:",omitempty"`
	Actions  string   `json:",omitempty"`
	// Settle, at a post-land run station, says when a passing command
	// moves the candidate on: unset, at once; "upgrade" (SettleUpgrade),
	// once the driver that runs the installed executable records
	// driver.upgraded for its digest (SPEC 22.1 decision 5).
	Settle   string    `json:",omitempty"`
	Wait     string    `json:",omitempty"`
	Terminal bool      `json:",omitempty"`
	Mode     Mode      `json:",omitempty"`
	Select   Selection `json:",omitzero"`
	Lock     string    `json:",omitempty"`
	// Action selects a capability supplied by the substrate.
	Action   string
	Category string  `json:",omitempty"`
	Checks   []Check `toml:"-"`
	// Tools is the v2.1 per-station tool grant, retired with its hook
	// operation (appendix I: exact tool names per station are dropped). It is
	// still decoded so a v2.1 ledger stays readable; nothing reads it.
	Tools []string `json:",omitempty" toml:"-"`
}

type Scope struct {
	Write, Deny []string
}

type Selection struct {
	Kind, Station string
	// Workflow names the supplying workflow whose station items are
	// selected from. Empty selects from the one workflow of Kind that
	// declares Station; validate refuses it when more than one does.
	Workflow string `json:",omitempty"`
	Min, Max int
	MaxWait  string `toml:"max_wait"`
}

// Check evaluates a string field. Operators: present, equal, matches, in.
type Check struct{ Field, Op, Value string }

// Authority is supplied by the environment, independently of the workflow.
// A workflow can require one of these roles but cannot assign one.
type Authority map[string]Principal
type Principal struct {
	Roles  []string
	Person bool
	// OSUser maps a local operating-system user to this principal. Locally
	// this is attribution, not authentication (SPEC 15.4).
	OSUser string `json:",omitempty"`
	// SuperAdmin marks a principal the server's super-admin settings
	// registered with role owner (sto_59ef3821 AC3): the factory lists the
	// admin, and only here is the admin's account bound to it at sign-in.
	SuperAdmin bool `json:",omitempty"`
}
