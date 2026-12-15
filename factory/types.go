// Package factory hosts explicitly commissioned substrates over the kernel.
// All writers, including the local CLI, use the same transactional commands.
package factory

import "github.com/orbelle/satelle/v2/kernel"

type Config struct {
	Name      string
	Substrate string                 `json:",omitempty"`
	Workflows map[string]kernel.Flow `json:",omitempty"`
	// The remaining workflow and forge settings belong to the delivery pack.
	Flow kernel.Flow
	// Repositories maps logical names to local disposable forge directories.
	Repositories map[string]string
	Own          string
	// Named authority policies are independent evidence scopes.
	Policies     map[string]Policy
	Delivery     map[string]Gate
	LeaseSeconds int
}

// Gate narrows the underlying capability and opts a station into unattended
// dispatch. Absence permits only an explicit, authorised command.
type Gate struct {
	Role      string
	Automatic bool
}

type Policy struct {
	Mode, PerformerRole, ReviewerRole, Version string
	// Optional reversible correction: supply this missing intake field.
	Field, Value string
}

type State struct {
	Schema     int
	Blank      bool `json:",omitempty"`
	Sequence   uint64
	Config     Config
	Authority  kernel.Authority
	Items      map[string]*Item
	Requests   map[string]*Request
	Candidates map[string]*Candidate
	Goals      map[string]*Goal
	Events     []Event
}

type Item struct {
	ID, Repo, Station, Performer string
	Fields                       map[string]string
	// Files is a revision's complete change, relative to its repository.
	Files                                         map[string]string
	Revision, Proposal, ApprovedBy, ApprovalScope string
	Hold                                          *Hold
	Lease                                         *Lease
	Epoch                                         uint64
	Cancelled                                     bool
	Completed                                     []string
	WorkflowScope, UnitRevision, UnitEvidence     string
}

type Lease struct {
	Owner string
	Epoch uint64
	Until int64 // Unix milliseconds, on the authority's clock
}

type Hold struct {
	Station, Obligation, Evidence, Role, Recovery string
	Route                                         string `json:",omitempty"`
}

type Event struct {
	Sequence                                     uint64
	Actor, Operation, Subject, Station, Evidence string
}

// Command is the common local/remote protocol. Identity is always supplied
// separately by the transport, never by a command body.
type Command struct {
	Op, ID, Repo, Station                       string
	Tool                                        string `json:",omitempty"`
	Epoch                                       uint64
	Fields, Files                               map[string]string
	Evidence, Revision, Policy, Answer, Receipt string
	Items, Options                              []string
}

type Result struct {
	ID, Message  string
	LeaseSeconds int64      `json:",omitempty"`
	Item         *Item      `json:",omitempty"`
	Request      *Request   `json:",omitempty"`
	Candidate    *Candidate `json:",omitempty"`
	Goal         *Goal      `json:",omitempty"`
}

// Factory is a handle, not an in-memory cache of the ledger.
type Factory struct {
	Dir    string
	Runner Runner
}
