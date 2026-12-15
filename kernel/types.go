// Package kernel interprets factory declarations. It has no repository,
// provider, scheduling or delivery policy.
package kernel

// Flow is a directed graph. A station may have a normal and a failure route.
// Required nodes must be reachable from Start. Terminal nodes have no Next.
type Flow struct {
	Start    string
	Required []string
	Stations map[string]Station
}

type Station struct {
	Next, Failure string
	Role          string
	// Action selects a capability supplied by the substrate.
	Action string
	Checks []Check
	// Exact names offered by the host's pre-action hook. Empty denies all.
	Tools []string `json:",omitempty"`
}

// Check evaluates a string field. Operators: present, equal, matches.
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
}
