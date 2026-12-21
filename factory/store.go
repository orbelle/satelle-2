package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Schema    = ledger.Schema
	Delivery  = "delivery"
	Workflows = "workflows"
	// LegacySchema is the v2.1 schema: still readable, upgraded on first write.
	LegacySchema = 2
)

var hostname = sync.OnceValue(func() string {
	h, _ := os.Hostname()
	return h
})

func digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // internal inputs are JSON data types only
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ReservedActors are the names Satelle itself records under. They are
// classified as satelle even if a principal of that name exists, and no
// principal may take one.
var ReservedActors = []string{"satelle", "bootstrap", "adoption"}

// actorKind classifies a recorded actor. Principals are persons or agents;
// any other actor, and always a reserved one, is Satelle itself.
func (s *State) actorKind(actor string) string {
	p, ok := s.Authority[actor]
	switch {
	case slices.Contains(ReservedActors, actor), !ok:
		return ledger.KindSatelle
	case p.Person:
		return ledger.KindPerson
	default:
		return ledger.KindAgent
	}
}

func (s *State) record(actor, op, subject, station, evidence string) {
	s.recordAs(actor, s.actorKind(actor), op, subject, station, evidence)
}

// recordAs records with an actor kind taken before the transaction changed it.
func (s *State) recordAs(actor, kind, op, subject, station, evidence string) {
	s.append(s.event(actor, kind, op, subject, station, evidence))
}

// recordEpoch records an event that ends a lease, still naming its epoch.
func (s *State) recordEpoch(actor, op, subject, station string, epoch uint64, evidence string) {
	e := s.event(actor, s.actorKind(actor), op, subject, station, evidence)
	e.Epoch = epoch
	s.append(e)
}

// event attributes an event to actor and to this transaction's origin; it
// names the epoch of the subject's live lease, if any.
func (s *State) event(actor, kind, op, subject, station, evidence string) Event {
	e := Event{Actor: actor, ActorKind: kind, Session: s.origin.Session, Host: s.origin.Host,
		At: s.wallNow().UTC().Format(time.RFC3339Nano), Operation: op, Subject: subject, Station: station, Evidence: evidence}
	if e.Host == "" {
		e.Host = hostname()
	}
	if it := s.Items[subject]; it != nil && it.Lease != nil {
		e.Epoch = it.Lease.Epoch
	}
	return e
}

// wallNow is the time events are stamped with: the factory's EventClock
// when set (parity suites), else the wall clock.
func (s *State) wallNow() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// newID mints an item ID with the factory's Entropy when set, else crypto/rand.
func (s *State) newID(prefix string) (string, error) {
	return ledger.NewIDFrom(s.entropy, prefix, func(id string) bool { return s.Items[id] != nil })
}

// append chains an already attributed event onto the ledger.
func (s *State) append(e Event) {
	s.Events = ledger.Append(s.Events, e)
	s.Sequence = uint64(len(s.Events))
}

// upgradeLegacy carries an unchained schema 1 or 2 history into schema 3:
// each event gets its actor kind from the current authority and the chain is
// sealed. Times, sessions and hosts were never recorded and stay empty.
func upgradeLegacy(s *State) {
	for i := range s.Events {
		if s.Events[i].ActorKind == "" {
			s.Events[i].ActorKind = s.actorKind(s.Events[i].Actor)
		}
	}
	ledger.Seal(s.Events)
	s.Schema = Schema
}

// A refusal normally rolls the transaction back. A detected fault is different:
// it must be visible to the next worker even though the command failed.
type refusal struct{ error }

func blocked(err error) error { return refusal{err} }

func blankState() *State {
	return &State{
		Schema: Schema, Blank: true,
		Items: map[string]*Item{}, Requests: map[string]*Request{},
		Candidates: map[string]*Candidate{}, Goals: map[string]*Goal{},
	}
}

// Init installs a blank ledger with a fresh hub ID and no workflow,
// repository binding, identity or role.
func Init(dir string) (*Factory, error) {
	s := blankState()
	hub, err := ledger.NewHubID()
	if err != nil {
		return nil, err
	}
	s.HubID = hub
	return createState(dir, s)
}

// Owner is the person running satelle init (SPEC 4.1).
type Owner struct {
	Name, OSUser     string
	Origin           Origin
	RunBy, RunByKind string
}

// OwnerRoles are the roles init grants the person running it: owner and
// operator (SPEC 4.1) and intake, so that the owner can raise the first
// stories (SPEC 18 requires role intake for story new).
var OwnerRoles = []string{"owner", "operator", "intake"}

// InitOwned installs a blank ledger like Init and records the person running
// init as principal owner: a person with roles owner and operator, mapped to
// their OS user. Still no workflow, gate, skill, agent or request policy.
func InitOwned(dir, factoryName string, owner Owner) (*Factory, error) {
	s, err := ownedState(factoryName, owner)
	if err != nil {
		return nil, err
	}
	return createState(dir, s)
}

func ownedState(factoryName string, owner Owner) (*State, error) {
	if strings.TrimSpace(owner.Name) == "" {
		return nil, errors.New("init needs the name of the person running it")
	}
	if slices.Contains(ReservedActors, owner.Name) {
		return nil, fmt.Errorf("the OS user %q is a name Satelle records itself under (%s); run init as another user",
			owner.Name, strings.Join(ReservedActors, ", "))
	}
	s := blankState()
	hub, err := ledger.NewHubID()
	if err != nil {
		return nil, err
	}
	s.HubID, s.origin = hub, owner.Origin
	s.Authority = kernel.Authority{owner.Name: {Roles: OwnerRoles, Person: true, OSUser: owner.OSUser}}
	evidence := map[string]any{"hub": hub, "schema": Schema}
	if owner.RunBy != "" {
		evidence["run_by"], evidence["run_by_kind"] = owner.RunBy, owner.RunByKind
	}
	s.record(owner.Name, "init", factoryName, "", mustJSON(evidence))
	s.record(owner.Name, "principal.add", owner.Name, "", mustJSON(map[string]any{
		"kind": ledger.KindPerson, "roles": OwnerRoles, "os_user": owner.OSUser}))
	return s, nil
}

// Commission is a one-time host operation, not a remote command or a
// permission granted by a workflow.
func (f *Factory) Commission(cfg Config, auth kernel.Authority) error {
	return f.update(func(s *State) error { return provision(s, cfg, auth) })
}

func provision(s *State, cfg Config, auth kernel.Authority) error {
	if !s.Blank {
		return errors.New("already commissioned; use configure for policy changes")
	}
	if len(s.Items) != 0 {
		return errors.New("blank installation already holds items; the v2 substrate cannot adopt them")
	}
	if s.Policy != nil {
		return fmt.Errorf("policy %s is applied; a kernel ledger cannot be commissioned with the v2 substrate", short(s.Policy.Revision))
	}
	// Principals recorded at init stay; the supplied map wins on a name clash.
	if len(auth) != 0 && len(s.Authority) != 0 {
		merged := kernel.Authority{}
		for name, p := range s.Authority {
			merged[name] = p
		}
		for name, p := range auth {
			merged[name] = p
		}
		auth = merged
	}
	if cfg.Substrate != Delivery && cfg.Substrate != Workflows {
		return errors.New("select a substrate explicitly: workflows or delivery")
	}
	if err := verifyBindings(Config{}, cfg); err != nil {
		return err
	}
	s.Blank, s.Config, s.Authority = false, cfg, auth
	s.record("bootstrap", "create", cfg.Name, "", digest(cfg))
	return nil
}

// Create is the explicit one-step API for callers supplying both
// declarations. Like Init it mints the hub ID (SPEC 7).
func Create(dir string, cfg Config, auth kernel.Authority) (*Factory, error) {
	s := blankState()
	hub, err := ledger.NewHubID()
	if err != nil {
		return nil, err
	}
	s.HubID = hub
	if err := provision(s, cfg, auth); err != nil {
		return nil, err
	}
	return createState(dir, s)
}

// integrityOf is the digest State.Integrity must hold for s, under the
// seal s.Seal names.
func integrityOf(s *State) string {
	_, head := ledger.Head(s.Events)
	return integrityAt(s, head)
}

// integrityAt is the digest of s (without its events) bound to head, the
// hash of the chain's last event, under s.Seal: seal 2 over its header and
// the manifest of its items, seal 1 over the whole state.
func integrityAt(s *State, head string) string {
	if SealHasManifest(s.Seal) {
		return sealOf(s.Seal, head, headerJSON(s), ManifestOf(s.Items))
	}
	c := *s
	c.Events, c.Integrity = nil, ""
	return snapshotDigest(head, &c)
}

// The trial's schema-3 snapshots predate the Jidoka and Requests structs.
// JSON omitempty still emits zero structs, so their addition changed the
// sealed bytes. Accept the earlier encoding ONLY for an otherwise identical
// state with neither declaration. The next write uses the current encoding.
func trialSeal(s *State) bool {
	if s.Policy == nil || s.Policy.Gates != nil || !reflect.ValueOf(s.Policy.Jidoka).IsZero() ||
		!reflect.ValueOf(s.Policy.Requests).IsZero() {
		return false
	}
	c := *s
	c.Events, c.Integrity = nil, ""
	// Shadow the two fields with omitted pointers. Keep Accepted after Policy
	// in the canonical key order, including any advisory acknowledgements.
	type trialPolicy struct {
		*AppliedPolicy
		Jidoka, Requests *struct{} `json:",omitempty"`
	}
	old := struct {
		*stateFields
		Policy   trialPolicy
		Accepted map[string]Acceptance `json:",omitempty"`
	}{(*stateFields)(&c), trialPolicy{AppliedPolicy: c.Policy}, c.Accepted}
	_, head := ledger.Head(s.Events)
	return s.Integrity == snapshotDigest(head, old)
}

func snapshotDigest(head string, fold any) string {
	b, err := json.Marshal(fold)
	if err != nil {
		panic(err) // JSON data types only
	}
	h := sha256.New()
	h.Write([]byte(head))
	h.Write(b)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// sealed reports whether the chain records that this ledger's snapshot is
// bound to it; from then on a missing digest is tampering, not age.
func sealed(s *State) bool { return sealedWith(s) > 0 }

// sealedWith is the highest seal version the chain's store.seal events
// record (one without a version is seal 1), 0 when none.
func sealedWith(s *State) int {
	return s.scanEvents().seal
}

type eventScan struct {
	n      int
	last   string
	seal   int
	anchor int
}

func (s *State) scanEvents() eventScan {
	sc := s.scanned
	if sc.n > len(s.Events) || sc.n > 0 && s.Events[sc.n-1].Hash != sc.last {
		sc = eventScan{}
	}
	for i := sc.n; i < len(s.Events); i++ {
		e := s.Events[i]
		switch e.Operation {
		case OpSeal:
			var ev struct{ Seal int }
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil || ev.Seal == 0 {
				ev.Seal = 1
			}
			sc.seal = max(sc.seal, ev.Seal)
		case OpObserveAnchor:
			if json.Unmarshal([]byte(e.Evidence), new(Anchor)) == nil {
				sc.anchor = i + 1
			}
		}
	}
	sc.n = len(s.Events)
	if sc.n > 0 {
		sc.last = s.Events[sc.n-1].Hash
	}
	s.scanned = sc
	return sc
}

// seal records store.seal once, the first time a ledger is written by a
// store that keeps the integrity digest (at creation, or the first write to
// a ledger written before it existed), and once more when a ledger sealed
// with an earlier seal is first written by a binary that knows seal 2: that
// transaction sets State.Seal and seals its state with seal 2.
func seal(s *State) { sealWith(s, SealVersion) }

func sealWith(s *State, version int) {
	switch {
	case !sealed(s):
		ev := map[string]any{
			"covers": "items and their fields, authority, policy and configuration, bound to the chain head on every write"}
		if version >= 2 {
			ev["seal"] = version
		}
		s.record("satelle", OpSeal, s.HubID, "", mustJSON(ev))
	case max(s.Seal, 1) < version:
		s.record("satelle", OpSeal, s.HubID, "", mustJSON(map[string]any{"seal": version}))
	default:
		return
	}
	if version >= 2 {
		s.Seal = version
	}
}

// checkIntegrity refuses a snapshot whose folded state no longer matches the
// digest the store wrote with it (SPEC 9.4), under either seal: seal 1 over
// the whole state, seal 2 over each item's manifest entry and the header
// and manifest, naming an item whose digest no longer matches.
func checkIntegrity(s *State) error {
	const repair = "the store refuses it; restore state.json from a backup (satelle doctor --fix arrives with doctor)"
	_, head := ledger.Head(s.Events)
	switch {
	case s.Integrity == "" && sealed(s):
		return fmt.Errorf("state.json: the integrity digest is missing from a sealed ledger: the file was rewritten outside Satelle (tampering); %s", repair)
	case s.Integrity == "":
		return nil
	case s.Seal != 0 && !SealHasManifest(s.Seal):
		return fmt.Errorf("state.json: seal %d is not one this binary knows (1, 2 or %d): the file was changed outside Satelle (tampering) or written by a newer Satelle; %s", s.Seal, SealVersion, repair)
	case max(s.Seal, 1) < sealedWith(s):
		return fmt.Errorf("state.json: the chain records seal %d but the state claims seal %d: the file was changed outside Satelle (tampering); %s", sealedWith(s), max(s.Seal, 1), repair)
	case SealHasManifest(s.Seal):
		if err := checkManifestSeal(s, head, true); err != nil {
			return fmt.Errorf("state.json: %v (the integrity digest, seal %d, bound to event %d): the file was changed outside Satelle (tampering); %s", err, s.Seal, s.Sequence, repair)
		}
	case s.Integrity != integrityOf(s) && !trialSeal(s):
		return fmt.Errorf("state.json: items, authority or policy do not match the integrity digest bound to event %d: the file was changed outside Satelle (tampering); %s", s.Sequence, repair)
	}
	return nil
}

func createState(dir string, s *State) (*Factory, error) {
	var store LedgerStore = NewFileStore(dir)
	if useSQLite(dir) {
		if exists, err := HasLedger(dir); err != nil {
			return nil, err
		} else if exists {
			return nil, fmt.Errorf("factory %s already exists: %w", dir, ErrStaleHead)
		}
		db, err := sharedSQLite(dir)
		if err != nil {
			return nil, err
		}
		store = db
	}
	if err := createIn(store, s); err != nil {
		return nil, err
	}
	return &Factory{Dir: dir}, nil
}

// createIn commits a new ledger's whole chain and its sealed state to an
// empty store: a commit after the zero head.
func createIn(store LedgerStore, s *State) error {
	seal(s)
	if err := validateState(s); err != nil {
		return err
	}
	return store.Commit(Head{}, s.Events, sealedState(s))
}

// InitOwnedIn installs a blank ledger like InitOwned in an empty store. The
// factory it returns writes through store.
func InitOwnedIn(store LedgerStore, factoryName string, owner Owner) (*Factory, error) {
	s, err := ownedState(factoryName, owner)
	if err != nil {
		return nil, err
	}
	if err := createIn(store, s); err != nil {
		return nil, err
	}
	return &Factory{Store: store}, nil
}

func Open(dir string) (*Factory, error) {
	f := &Factory{Dir: dir}
	if _, err := f.Snapshot(); err != nil {
		return nil, err
	}
	return f, nil
}

func ReadSnapshot(dir string) (*State, error) {
	if hasSQLite(dir) {
		return readSQLite(dir)
	}
	return ReadStateFile(dir)
}

func ReadStateFile(dir string) (*State, error) {
	file, err := hostfs.OpenSnapshot(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("state.json: %w", err)
	}
	if schema, ok := schemaOf(b); ok && schema > Schema {
		return nil, &NewerSchemaError{Ledger: schema, Build: Schema}
	}
	var s State
	if err := s.decode(b); errors.Is(err, errTrailingData) {
		return nil, errors.New("state.json: trailing data")
	} else if err != nil {
		return nil, fmt.Errorf("state.json: %w", err)
	}
	s.obs = fileLog{filepath.Join(dir, "observations")}
	return &s, nil
}

// Snapshot reads and validates the ledger. A schema 2 ledger is upgraded in
// memory only; the file changes at the next write (see update).
// It reads through the factory's store: the full State at its head.
func (f *Factory) Snapshot() (*State, error) {
	store := f.ledger()
	s, _, err := loadFull(store)
	if err != nil {
		return f.attach(s), err
	}
	s, err = withExpiries(store, s)
	return f.attach(s), err
}

// Viewed is the verified State at the head as this process's LedgerView
// holds it, with the lease expiries overlaid: shared and read-only, it
// costs a head probe while the head has not moved and, after it moved,
// only what moved (a commit this process made is installed in the view
// as it commits). For a reader that needs a few items and the header, not
// a State of its own to change: Snapshot loads and verifies the whole
// state.
func (f *Factory) Viewed() (*State, error) {
	s, err := View(f).Current()
	if err != nil {
		return nil, err
	}
	return withExpiries(f.ledger(), s)
}

func validateState(s *State) error {
	if err := validateFold(s, s.Items); err != nil {
		return err
	}
	if err := ledger.Verify(s.Events); err != nil {
		return fmt.Errorf("state.json: %w", err)
	}
	return nil
}

func validateFold(s *State, items map[string]*Item) error {
	if s.Schema != Schema {
		return fmt.Errorf("state.json: schema %d, need %d; preview adoption first", s.Schema, Schema)
	}
	if s.Items == nil || s.Requests == nil || s.Candidates == nil || s.Goals == nil {
		return errors.New("state.json: missing collection")
	}
	if uint64(len(s.Events)) != s.Sequence {
		return errors.New("state.json: incomplete event history")
	}
	for id, it := range items {
		if it == nil || it.ID != id || id == "" {
			return fmt.Errorf("state.json: invalid item %q", id)
		}
		if it.Kind != "" {
			if err := ledger.CheckPrefix(it.Kind, s.Prefix(it.Kind), id); err != nil {
				return fmt.Errorf("state.json: %w", err)
			}
		}
	}
	if s.Blank {
		// A kernel ledger has no v2 configuration. It holds the principals,
		// the applied policy (if any) and kernel items: unplaced until a
		// policy places them, then on a station of their workflow.
		if !reflect.DeepEqual(s.Config, Config{}) || len(s.Requests)+len(s.Candidates)+len(s.Goals) != 0 {
			return errors.New("state.json: blank installation contains configuration or delivery work")
		}
		if s.Policy != nil && s.Policy.Revision == "" {
			return errors.New("state.json: applied policy has no revision")
		}
		for id, it := range items {
			if it.Kind == "" || it.Repo != "" || it.Lease != nil && (!active(it) || it.Hold != nil) {
				return fmt.Errorf("state.json: kernel ledger holds invalid work %q", id)
			}
			if it.Station == "" {
				continue
			}
			if s.Policy == nil {
				return fmt.Errorf("state.json: item %s is placed but no policy is applied", id)
			}
			if !active(it) {
				continue // finished: its placement is history, not read against today's graph
			}
			flow, ok := s.Policy.Workflows[it.Workflow]
			if _, declared := flow.Stations[it.Station]; !ok || !declared || flow.Kind != it.Kind {
				return fmt.Errorf("state.json: item %s: station %s/%s is not in the applied policy", id, it.Workflow, it.Station)
			}
		}
		return nil
	}
	if s.Policy != nil {
		return errors.New("state.json: a v2 compiled ledger cannot hold an applied policy")
	}
	if strings.TrimSpace(s.Config.Name) == "" || len(s.Authority) == 0 {
		return errors.New("name and independent authority required")
	}
	if s.Config.LeaseSeconds < 0 || s.Config.LeaseSeconds > 86400 {
		return errors.New("LeaseSeconds must be between 0 (default) and 86400")
	}
	switch s.Config.Substrate {
	case Workflows:
		return validateWorkflows(s, items)
	case Delivery, "": // Existing provisioned schema-2 delivery ledgers predate this field.
		if s.Config.Workflows != nil {
			return errors.New("delivery cannot silently ignore repository workflows")
		}
	default:
		return fmt.Errorf("unknown substrate %q", s.Config.Substrate)
	}
	if err := validateStory(s.Config); err != nil {
		return err
	}
	if err := validatePolicies(s.Config); err != nil {
		return err
	}
	for op := range s.Config.Delivery {
		if _, ok := deliveryRoles[op]; !ok {
			return fmt.Errorf("config.Delivery[%q]: unknown gate; use build, integrate, validate, release or close", op)
		}
	}
	for id, g := range s.Goals {
		if g == nil || g.ID != id || id == "" || len(g.Requirements) == 0 {
			return fmt.Errorf("state.json: invalid objective %q", id)
		}
	}
	for id, c := range s.Candidates {
		if c == nil || c.ID != id || id == "" || len(c.Items) == 0 {
			return fmt.Errorf("state.json: invalid candidate %q", id)
		}
	}
	for id, r := range s.Requests {
		if r == nil || r.ID != id || id == "" {
			return fmt.Errorf("state.json: invalid request %q", id)
		}
	}
	for id, it := range items {
		if it == nil || it.ID != id || id == "" {
			return fmt.Errorf("state.json: invalid item %q", id)
		}
		if _, ok := s.Config.Repositories[it.Repo]; !ok && (it.Hold == nil || it.Hold.Obligation != "commission") {
			return fmt.Errorf("item %s: repository %q no longer declared", id, it.Repo)
		}
		if _, ok := s.Config.Flow.Stations[it.Station]; !ok {
			return fmt.Errorf("item %s: station %q no longer declared", id, it.Station)
		}
		if it.Hold != nil {
			if _, ok := s.Config.Flow.Stations[it.Hold.Station]; !ok {
				return fmt.Errorf("item %s: recovery station %q missing", id, it.Hold.Station)
			}
		}
	}
	return nil
}

// Lock a stable inode, not the state file (which is atomically replaced).
func (f *Factory) locked(create bool, fn func() error) error {
	if err := refuseJoined(f.Dir); err != nil {
		return err
	}
	return lockDir(f.Dir, create, fn)
}

func lockDir(dir string, create bool, fn func() error) error {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), flags, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := hostfs.Lock(lock); err != nil {
		return err
	}
	held, err := lock.Stat()
	if err != nil {
		return err
	}
	if named, err := os.Stat(filepath.Join(dir, "lock")); err != nil || !os.SameFile(held, named) {
		return errors.New("the ledger was moved while this command waited for its lock; run it again")
	}
	return fn()
}

// update runs fn as one factory transaction through the factory's store
// (see transact). The file store holds its lock for the whole transaction.
func (f *Factory) update(fn func(*State) error) error {
	store := f.ledger()
	if fs, ok := store.(*FileStore); ok {
		if err := refuseJoined(fs.Dir); err != nil {
			return err
		}
	}
	if f.Context != nil {
		// A command whose client has gone is not run at all.
		if err := f.Context.Err(); err != nil {
			return err
		}
	}
	if x, ok := store.(exclusive); ok {
		return x.exclusive(func(held LedgerStore) error { return f.transact(held, fn) })
	}
	if x, ok := store.(SerializedContext); ok && f.Context != nil {
		return x.SerializeContext(f.Context, func() error { return f.transact(store, fn) })
	}
	if x, ok := store.(Serialized); ok {
		return x.Serialize(func() error { return f.transact(store, fn) })
	}
	return f.transact(store, fn)
}

// Publishing is retryable across a crash between the external effect and
// the ledger commit. A conflicting artifact can never be overwritten.
func publishOnce(path string, data []byte) error {
	return install(path, data, true)
}

func install(path string, data []byte, once bool) error {
	_, err := installed(path, data, once)
	return err
}

func installed(path string, data []byte, once bool) (os.FileInfo, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".satelle-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = hostfs.Sync(tmp)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(tmp.Name())
	if err != nil {
		return nil, err
	}
	if once {
		err = os.Link(tmp.Name(), path)
		if errors.Is(err, os.ErrExist) {
			published, statErr := os.Lstat(path)
			if statErr != nil || !published.Mode().IsRegular() {
				return nil, fmt.Errorf("expected a regular publication at %s", path)
			}
			existing, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil, readErr
			}
			if !bytes.Equal(data, existing) {
				return nil, fmt.Errorf("publication conflict at %s", path)
			}
			info, err = published, nil
		}
	} else {
		err = hostfs.Replace(tmp.Name(), path)
	}
	if err != nil {
		return nil, err
	}
	return info, hostfs.SyncDir(dir)
}
