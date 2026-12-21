// Package factory hosts explicitly commissioned substrates over the kernel.
// All writers, including the local CLI, use the same transactional commands.
package factory

import (
	"context"
	"io"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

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

// AppliedPolicy is what the ledger keeps of the applied policy revision: the
// commit, the item kinds it declares and the workflows items are placed on.
// The files stay in Git; the revision is the authority (git show).
type AppliedPolicy struct {
	Revision string
	// Branch is the control repository's branch a revision must have landed
	// on, set by the owner at the first apply (default main), never by a
	// candidate revision.
	Branch string
	// Missing maps member -> workflow -> named commands the workflow needs
	// that the member does not declare: such a pair is never placed.
	Missing map[string]map[string][]string `json:",omitempty"`
	// Name and Mode are the factory name and mode of the applied
	// satelle.toml; the working tree's never stand in for them.
	Name, Mode string
	// Kinds maps each item kind a workflow declares to its ID prefix. Kinds
	// it does not declare fall back to ledger.Prefixes.
	Kinds map[string]string
	// Members maps each declared member to its default workflow ("" none).
	Members  map[string]string
	Origins  map[string]string   `json:",omitempty"`
	Needs    map[string][]string `json:",omitempty"`
	Services map[string][]string `json:",omitempty"`
	// Routes maps member -> story category -> workflow, from the applied
	// [members.<m>.workflows] tables: a story that names no workflow is
	// placed by its category before the member's default workflow.
	Routes    map[string]map[string]string `json:",omitempty"`
	Workflows map[string]kernel.Flow
	// Gates supplies fields-only intake on hubs without a Git checkout.
	Gates map[string]kernel.Gate `json:",omitempty"`
	// Shapes are the item kinds' declared shapes (kinds/): placement numbers
	// a story's acceptance criteria from them.
	Shapes map[string]kernel.Shape `json:",omitempty"`
	// Jidoka is the applied repeat-fault limit. Zero Repeat opens nothing.
	Jidoka struct {
		Repeat             int
		Window, Correction string
	} `json:",omitempty"`
	// OpenLimit is the applied [flow] open_limit: how many stories may be
	// open before story new by an agent is deferred. Zero (no key) is no
	// limit; there is no default.
	OpenLimit      int                    `json:",omitempty"`
	OpenDays       int                    `json:",omitempty"`
	OverLimitRoles []string               `json:",omitempty"`
	FlowWindow     string                 `json:",omitempty"`
	StaleAge       string                 `json:",omitempty"`
	StaleAfter     string                 `json:",omitempty"`
	FlowLimits     *kernel.FlowLimits     `json:",omitempty"`
	Kaizen         *kernel.KaizenSettings `json:",omitempty"`
	DropStoryFiles bool                   `json:",omitempty"`
	// Requests are the applied Andon policies. Empty means agents cannot ask.
	Requests kernel.RequestDeclarations `json:",omitempty"`
	// Hooks are the effective hook modes per harness at apply ([hooks.<h>]
	// over the top-level mode, recorded for every harness): they say which
	// harnesses already enforce, so a later apply does not ask for promotion
	// evidence again (SPEC 10.2). Nil (applied before they were recorded)
	// reads as observe for every harness.
	Hooks     map[string]kernel.Hook       `json:",omitempty"`
	Families  map[string]string            `json:",omitempty"`
	Commands  map[string]map[string]string `json:",omitempty"`
	Previous  string                       `json:",omitempty"`
	Kept      []string                     `json:",omitempty"`
	Schedules map[string]kernel.Schedule   `json:",omitempty"`
	GateHosts map[string][]string          `json:",omitempty"`
}

type State struct {
	Schema int
	// Blank marks a kernel ledger (made by init): it runs no v2 compiled
	// substrate. It may hold an applied policy and the items placed on it.
	Blank bool `json:",omitempty"`
	// HubID is minted at init; a replica of another hub is a divergence.
	HubID      string `json:",omitempty"`
	Sequence   uint64
	Config     Config
	Authority  kernel.Authority
	Items      map[string]*Item
	Requests   map[string]*Request
	Candidates map[string]*Candidate
	Goals      map[string]*Goal
	Events     []Event
	// Policy is the applied policy revision of a kernel ledger (SPEC 13); nil
	// until the first satelle policy apply.
	Policy  *AppliedPolicy `json:",omitempty"`
	Pending *PendingApply  `json:",omitempty"`
	// Integrity binds everything beside the events (items and their fields,
	// authority, policy, configuration) to the chain head: sha256 of the
	// head hash and the snapshot without its events and this field. A
	// snapshot rewritten by anything but the store no longer matches it and
	// is refused (SPEC 9.4 store integrity). Empty only in a ledger written
	// before integrity existed and not written since (no store.seal event).
	Integrity string `json:",omitempty"`
	// Seal is the version of the seal Integrity holds (seal.go): absent is
	// seal 1, the digest of the whole state without its events; 2 binds the
	// head hash to the header (the state without Items, Events, Integrity
	// and Manifest) and Manifest (SPEC 7.1 decision 4).
	Seal int `json:",omitempty"`
	// Manifest maps every item ID to its item and stub digests under seal 2,
	// so that a replica verifies the items it holds without the rest.
	Manifest Manifest `json:",omitempty"`
	// Accepted holds advisories an owner accepted, by kernel.Diagnostic.Key.
	Accepted      map[string]Acceptance    `json:",omitempty"`
	DriverLease   *DriverLease             `json:",omitempty"`
	Drivers       map[string]*DriverReport `json:",omitempty"`
	TagPriorities map[string]TagPriority   `json:",omitempty"`
	Traceable     map[string]Traceability  `json:",omitempty"`

	origin Origin // who is writing in this transaction; never stored
	// upgraded marks a schema 2 file upgraded in memory on load: the next
	// transaction records ledger.upgrade. Never stored.
	upgraded bool
	// clock and entropy are the factory's EventClock and Entropy for this
	// transaction. Never stored.
	clock       func() time.Time
	entropy     io.Reader
	obs         ObservationLog
	reduced     *reduction
	scanned     eventScan
	history     *headHistory
	supersedes  supersessionScan
	vouch       *vouch
	manifestIDs []string
	marked      []string

	unknown unknownMembers

	expiries Expiries
	renewing *[]Expiry
}

// Origin is where a command comes from: the host and harness session the
// transport observed. It is recorded on every event, never taken as identity.
type Origin struct {
	Host, Session string
	// Unhosted marks an origin with no host to record: the hub vouches
	// for the token behind the command, and it names none. The entry then
	// records no host, never the hub machine's name. Never sent by a client.
	Unhosted bool `json:"-"`
}

// host is the host an entry of this origin records: its own, none when it
// is unhosted, else this machine's (a local writer's).
func (o Origin) host() string {
	if o.Host != "" || o.Unhosted {
		return o.Host
	}
	return hostname()
}

type Item struct {
	ID string
	// Kind is set for schema 3 kernel items (e.g. story), whose ID carries the
	// kind's prefix. Items of the v2 compiled substrate leave it empty.
	Kind     string `json:",omitempty"`
	Member   string `json:",omitempty"`
	Workflow string `json:",omitempty"`
	// Source and SourceDigest name the story file an item was raised from
	// (repository-relative path, "-" for stdin) and the digest of its
	// content without the written-back id, so a file is raised once.
	Source       string `json:",omitempty"`
	SourceDigest string `json:",omitempty"`
	// Tags and Category label a kernel item, from its file's front matter.
	Tags     []string `json:",omitempty"`
	Category string   `json:",omitempty"`
	// Risk is the story's own risk from its front matter (low, medium or
	// high; "" for none): part of the effective risk (SPEC 22.3).
	Risk        string       `json:",omitempty"`
	Revised     int          `json:",omitempty"`
	FollowUpOf  string       `json:",omitempty"`
	Unconfirmed *Unconfirmed `json:",omitempty"`
	Returned    *InboxReturn `json:",omitempty"`
	Assessing   *Assessing   `json:",omitempty"`
	Assessed    *ItemRisk    `json:",omitempty"`
	// Criteria are the item's acceptance criteria, addressed AC1, AC2, ...,
	// numbered at placement from the section its kind's shape names.
	Criteria []Criterion `json:",omitempty"`
	// Done marks a kernel item finished; for now only a bootstrap story the
	// owner records as already landed (its Revision is the landed commit).
	Done       bool           `json:",omitempty"`
	Rejections map[string]int `json:",omitempty"`
	CheckWait  *CheckWait     `json:",omitempty"`
	// Route is a finished item's route on the workflow version it finished
	// on, kept so later versions never reinterpret it (SPEC 13).
	Route                    []string `json:",omitempty"`
	Repo, Station, Performer string
	Fields                   map[string]string
	// Files is a revision's complete change, relative to its repository.
	Files                                         map[string]string
	Revision, Proposal, ApprovedBy, ApprovalScope string
	Hold                                          *Hold
	Lease                                         *Lease
	Epoch                                         uint64
	Cancelled                                     bool
	Completed                                     []string
	WorkflowScope, UnitRevision, UnitEvidence     string
	// Git is a kernel item's story branch as the hub recorded it (stage 4).
	Git *StoryGit `json:",omitempty"`
	// Run is the last session the driver launched for the item and what is
	// known of its process: the tree is reused only once it is stopped.
	Run          *Run     `json:",omitempty"`
	Superseded   []Run    `json:",omitempty"`
	Cannot       []Cannot `json:",omitempty"`
	SupersededBy string   `json:",omitempty"`
	Supersedes   string   `json:",omitempty"`
	// Andon is set on a request item (kind request): the question, its
	// policy and, once a person answers, the answer.
	Andon *Andon `json:",omitempty"`
	// Train is set on a release train's candidate item (train.go).
	Train *Train `json:",omitempty"`
	Task  *Task  `json:",omitempty"`

	Dispatched   *ActionsRun `json:",omitempty"`
	DispatchedAt string      `json:",omitempty"`

	stub   *Stub
	digest string

	unknown unknownMembers
}

// Andon is one request raised by an agent or a gate. Status is forwarded
// (a person may answer), delegated (the policy settles it), or answered.
type Andon struct {
	Policy, Mode, Role, Kind, Question, Why string
	Options                                 []AndonOption
	Item, Asker                             string
	Status                                  string
	Answer, AnsweredBy, Receipt             string
	Verdict, Screener, Family               string
	Unscreened                              bool
	Revision                                string   `json:",omitempty"`
	Station                                 string   `json:",omitempty"`
	Risk                                    string   `json:",omitempty"`
	Cause                                   string   `json:",omitempty"`
	Evidence                                []string `json:",omitempty"`
	Act                                     []string `json:",omitempty"`
	Acting                                  uint64   `json:",omitempty"`
	Failure                                 string   `json:",omitempty"`
}

// AndonOption is one answer a decision request accepts.
type AndonOption struct {
	ID          string   `toml:"id"`
	Label       string   `toml:"label"`
	Consequence string   `toml:"consequence"`
	Act         []string `toml:"act" json:",omitempty"`
}

// Criterion is one acceptance criterion: its ledger address and text.
type Criterion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Lease struct {
	Owner string
	Epoch uint64
	Until int64 // Unix milliseconds, on the authority's clock
	// Session is the harness session bound to a kernel lease at the first
	// hook event from its worktree (SPEC 8.2); "" until then.
	Session string `json:",omitempty"`
	// Interactive marks a lease taken by satelle open for a person to steer;
	// its session's hooks renew it.
	Interactive bool `json:",omitempty"`
	// Dispatched marks a lease the driver claimed for a session it
	// launches: once expired it is settled with one lapse (Lapse) before
	// the item is claimed again.
	Dispatched bool `json:",omitempty"`
	// Dispatcher is the driver principal that claimed the lease for its
	// owner (Claim.For); only it may exchange its grant for the owner's
	// lease credential (SPEC 17.3, 22.5 decision 3). "" when the owner
	// claimed for itself.
	Dispatcher string `json:",omitempty"`
	Host       string `json:",omitempty"`
	// Train marks a release train's lease (ClaimTrain): the driver holding
	// it works the candidate, and an expired one is simply claimed again.
	Train bool `json:",omitempty"`
}

type Hold struct {
	Station, Obligation, Evidence, Role, Recovery string
	Route                                         string `json:",omitempty"`
}

// Event is the schema 3 ledger event (ledger.Event).
type Event = ledger.Event

// Command is the common local/remote protocol. Identity is always supplied
// separately by the transport, never by a command body.
type Command struct {
	Op, ID, Repo, Station                       string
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
	Origin Origin
	// Clock is the hub's clock for kernel leases; nil means time.Now.
	Clock func() time.Time
	// Guard checks a remote command against the current history under the store lock.
	Guard       func(*State) error
	DriverEpoch uint64
	Request     *CommandRequest
	// Context is the request a hub runs the command for; nil for none. A
	// command whose request has ended before it takes the factory's lock is
	// not run, and one whose client went away is not committed.
	Context context.Context
	// Store is where the ledger lives; nil is the file store at Dir
	// (state.json). Dir still holds blobs and tokens.
	Store LedgerStore
	// EventClock and Entropy replace the wall clock for event times and
	// crypto/rand for minted item IDs, so that one command sequence run
	// against two stores commits byte-identical states (the parity suite in
	// factory/storetest). Nil in production.
	EventClock func() time.Time
	Entropy    io.Reader
	Blobs      blobstore.Store
	// sealAt is the seal version a transaction writes; 0 is SealVersion.
	// Tests set 1 to measure and keep a seal 1 ledger.
	sealAt int
}
