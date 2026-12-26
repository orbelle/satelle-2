package engine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpRemoteStarted  = "remote.started"
	OpRemoteJoined   = "remote.joined"
	OpRemoteEnding   = "remote.ending"
	OpRemoteEnded    = "remote.ended"
	OpRemoteFault    = "remote.fault"
	OpRemoteLooked   = "remote.looked"
	OpRemoteSwitched = "remote.switched"

	RemotesFile    = "remotes.toml"
	FromARunning   = "a running setting"
	fromTheApplied = "the applied files"
)

type Remote struct {
	Check   string
	Start   string
	Stop    string
	Key     string
	Secrets []string `json:",omitempty"`
	Most    int
	After   Duration
	Idle    Duration
	Life    Duration
	Silent  Duration
	Every   Duration
	Limit   Duration
	Tries   int
	By      []string `json:",omitempty"`
	Labels  []string `json:",omitempty"`
	Items   *int     `json:",omitempty"`
	Off     bool     `toml:"-" json:",omitempty"`
	Limited bool     `toml:"-" json:",omitempty"`
}

type Switched struct {
	By     string
	At     time.Time
	Reason string `json:",omitempty"`
}

type RemoteRun struct {
	ID      string
	Name    string
	Version string
	By      string
	Reason  string
	Host    string
	Started time.Time
	Joined  time.Time
	Worked  time.Time
	Did     bool
	Took    []uint64
	Gave    bool
	Lapsed  bool
	Ending  time.Time
	Ended   time.Time
	Failed  bool
	Why     string
	Fault   string
}

type RemoteFailures struct {
	Row    int
	Reason string
}

type Ending struct {
	Reason string
	Failed bool
	Idle   bool
}

type remoteEvent struct {
	Name    string `json:",omitempty"`
	Version string `json:",omitempty"`
	Source  string `json:",omitempty"`
	Host    string `json:",omitempty"`
	Reason  string `json:",omitempty"`
	Failed  bool   `json:",omitempty"`
	Off     bool   `json:",omitempty"`
	Gate    uint64 `json:",omitempty"`
}

func (r *RemoteRun) Comes() bool { return r.Ending.IsZero() && r.Joined.IsZero() }

func (r Remote) Left(took int) int {
	if r.Items == nil {
		return math.MaxInt
	}
	return max(0, *r.Items-took)
}

func (a Applied) Sated(r *RemoteRun, event uint64) string {
	def, _ := a.Of(r)
	if def.Left(len(r.Took)) != 0 || slices.Contains(r.Took, event) {
		return ""
	}
	return fmt.Sprintf("it was given its number of items, which is %d", *def.Items)
}

func (a Applied) Remotes() map[string]Remote {
	written := a.set(a.Current).Remotes
	if !a.Running.Taken {
		return written
	}
	remotes := map[string]Remote{}
	for name, r := range written {
		remotes[name] = a.Running.remote(name, r)
	}
	return remotes
}

func (a Applied) OffBySetting() (names []string) {
	for name, r := range a.Remotes() {
		if r.Off {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func KeptOff(names ...string) string {
	var keys, on []string
	for _, name := range names {
		keys, on = append(keys, RemoteOn(name)), append(on, RemoteOn(name)+"=true")
	}
	are, them := "is", "it"
	if len(names) > 1 {
		are, them = "are", "them"
	}
	return fmt.Sprintf("%s %s false, and only satelle setting %s REASON switches %s on", strings.Join(keys, " and "), are, strings.Join(on, " "), them)
}

func (a Applied) Of(r *RemoteRun) (Remote, string) {
	set := a.set(r.Version)
	return set.Remotes[r.Name], set.Source
}

func (a Applied) Labels(s State, id string) []string {
	r := s.Remotes[id]
	if r == nil {
		return nil
	}
	def, _ := a.Of(r)
	return def.Labels
}

func (a Applied) MachineLabels(name string) []string { return a.set(a.Current).Machines[name] }

func (s State) OpenRemotes() (open []*RemoteRun) {
	for _, r := range s.Remotes {
		if r.Ended.IsZero() {
			open = append(open, r)
		}
	}
	slices.SortFunc(open, func(a, b *RemoteRun) int { return cmp.Or(a.Started.Compare(b.Started), cmp.Compare(a.ID, b.ID)) })
	return open
}

func (s State) OpenOf(name string) (n int) {
	for _, r := range s.OpenRemotes() {
		if r.Name == name {
			n++
		}
	}
	return n
}

func (a Applied) mayRemote(s *Set, name string, by Actor) error {
	r := s.Remotes[name]
	switch {
	case by.Kind == ledger.KindSatelle:
	case len(r.By) != 0 && !slices.ContainsFunc(r.By, by.is):
		return refuse("remote %s is started and stopped by %s, and %s is not one", name, strings.Join(r.By, " or "), by.Name)
	case len(r.By) == 0 && by.Kind == ledger.KindPerson && !a.madeBy(by.Maker).StaffOf(s).Named(by.Name):
		return refuse("remote %s is started and stopped by the people of this factory, and %s is not one", name, by.Name)
	}
	return nil
}

func MayRemote(applied Applied, name string, by Actor) error {
	return applied.mayRemote(applied.set(applied.Current), name, by)
}

func MayStop(applied Applied, r *RemoteRun, by Actor) error {
	set := applied.set(applied.Current)
	if _, ok := set.Remotes[r.Name]; !ok {
		set = applied.set(r.Version)
	}
	return applied.mayRemote(set, r.Name, by)
}

func MaySwitch(applied Applied, by Actor) error {
	names := slices.Sorted(maps.Keys(applied.Remotes()))
	if len(names) == 0 {
		return refuse("the applied workflows name no remote")
	}
	for _, name := range names {
		if err := MayRemote(applied, name, by); err != nil {
			return err
		}
	}
	return nil
}

func (b *Book) StartRemote(id, name, reason string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		applied, state := b.f.applied, b.f.state
		def, ok := applied.Remotes()[name]
		switch failed := state.Failures[name]; {
		case !ok:
			return entry{}, refuse("%q is not an applied remote", name)
		case state.Off:
			return entry{}, refuse("remotes are switched off")
		case def.Off:
			return entry{}, refuse("remote %s is off: %s", name, KeptOff(name))
		case id == "" || state.Remotes[id] != nil:
			return entry{}, refuse("a new remote needs an ID of its own, and %q is not one", id)
		case def.Most == 0:
			return entry{}, refuse("%s is not set, so no machine of remote %s is started", RemoteLimit(name), name)
		case state.OpenOf(name) >= def.Most:
			return entry{}, refuse("remote %s has %d of %d machines", name, state.OpenOf(name), def.Most)
		case by.Kind == ledger.KindSatelle && failed.Row >= def.Tries:
			return entry{}, refuse("remote %s failed %d times in a row: %s", name, failed.Row, failed.Reason)
		}
		if err := MayRemote(applied, name, by); err != nil {
			return entry{}, err
		}
		return entry{OpRemoteStarted, id, name, remoteEvent{Name: name, Version: applied.Current, Source: applied.set(applied.Current).Source, Reason: reason}}, nil
	})
}

func (b *Book) onRemote(id string, by Actor, right string, build func(r *RemoteRun) (entry, error)) error {
	return b.record(by, right, func() (entry, error) {
		r := b.f.state.Remotes[id]
		if r == nil {
			return entry{}, refuse("there is no remote %s", id)
		}
		if !r.Ended.IsZero() {
			return entry{}, refuse("remote %s has ended", id)
		}
		return build(r)
	})
}

func (b *Book) JoinRemote(id, host string, by Actor) error {
	return b.onRemote(id, by, "", func(r *RemoteRun) (entry, error) {
		if !r.Comes() {
			return entry{}, refuse("remote %s has joined already, or is being stopped", id)
		}
		return entry{OpRemoteJoined, id, r.Name, remoteEvent{Host: host}}, nil
	})
}

func (b *Book) EndRemote(id string, end Ending, by Actor) error {
	return b.onRemote(id, by, RightChange, func(r *RemoteRun) (entry, error) {
		if !r.Ending.IsZero() {
			return entry{}, refuse("remote %s is being stopped already", id)
		}
		if err := MayStop(b.f.applied, r, by); err != nil {
			return entry{}, err
		}
		if end.Idle {
			for _, it := range b.f.state.Items {
				if it.held(r.Host) {
					return entry{}, refuse("remote %s works on %s", id, it.ID)
				}
			}
		}
		return entry{OpRemoteEnding, id, r.Name, remoteEvent{Reason: end.Reason, Failed: end.Failed}}, nil
	})
}

func (b *Book) Looks(a Action, worker string, by Actor) error {
	return b.recordAll(by, "", func() ([]entry, error) {
		r := b.f.hands[worker]
		if r == nil || slices.Contains(r.Took, a.seq) {
			return nil, nil
		}
		if def, _ := b.f.applied.Of(r); def.Items == nil {
			return nil, nil
		}
		if why := b.f.applied.Sated(r, a.seq); why != "" {
			return nil, refuse("remote %s does not look at gate %s of %s: %s", r.ID, a.Gate, a.Item, why)
		}
		return []entry{{OpRemoteLooked, r.ID, r.Name, remoteEvent{Gate: a.seq}}}, nil
	})
}

func (b *Book) RemoteEnded(id string, by Actor) error {
	return b.onRemote(id, by, "", func(r *RemoteRun) (entry, error) {
		if r.Ending.IsZero() {
			return entry{}, refuse("remote %s is not being stopped", id)
		}
		return entry{OpRemoteEnded, id, r.Name, remoteEvent{Reason: r.Why, Failed: r.Failed}}, nil
	})
}

func (b *Book) RemoteFault(id, reason string, by Actor) error {
	return b.onRemote(id, by, "", func(r *RemoteRun) (entry, error) {
		if r.Fault != "" {
			return entry{}, refuse("the fault of remote %s is recorded already", id)
		}
		return entry{OpRemoteFault, id, r.Name, remoteEvent{Reason: reason}}, nil
	})
}

func (b *Book) SwitchRemotes(on bool, reason string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		if err := MaySwitch(b.f.applied, by); err != nil {
			return entry{}, err
		}
		if on != b.f.state.Off {
			said := "remotes are switched off already"
			if on {
				said = "remotes are switched on already"
				if names := b.f.applied.OffBySetting(); len(names) != 0 {
					said += ": " + KeptOff(names...)
				}
			}
			return entry{}, refuse("%s", said)
		}
		return entry{OpRemoteSwitched, "", "", remoteEvent{Off: !on, Reason: reason}}, nil
	})
}

func (f *folder) remote(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	var v remoteEvent
	if err := json.Unmarshal([]byte(e.Evidence), &v); err != nil {
		return err
	}
	s := &f.state
	switch e.Operation {
	case OpRemoteSwitched:
		if s.Off = v.Off; !v.Off {
			s.Switched = Switched{}
			clear(s.Failures)
		} else {
			s.Switched = Switched{e.Actor, at, v.Reason}
		}
		return nil
	case OpRemoteStarted:
		s.Remotes[e.Subject] = &RemoteRun{ID: e.Subject, Name: v.Name, Version: v.Version, By: e.Actor, Reason: v.Reason, Started: at}
		if e.ActorKind != ledger.KindSatelle {
			delete(s.Failures, v.Name)
		}
		return nil
	}
	r := s.Remotes[e.Subject]
	if r == nil {
		return errors.New("there is no such remote")
	}
	switch e.Operation {
	case OpRemoteJoined:
		r.Host, r.Joined = v.Host, at
		f.hands[r.Host] = r
	case OpRemoteEnding:
		r.Ending, r.Why, r.Failed = at, v.Reason, v.Failed
		if r.Failed {
			s.Failures[r.Name] = RemoteFailures{s.Failures[r.Name].Row + 1, r.Why}
		} else if r.Did {
			delete(s.Failures, r.Name)
		}
	case OpRemoteFault:
		r.Fault = v.Reason
	case OpRemoteLooked:
		if !slices.Contains(r.Took, v.Gate) {
			r.Took = append(r.Took, v.Gate)
		}
	case OpRemoteEnded:
		r.Ended = at
		delete(f.hands, r.Host)
	}
	return nil
}

func (f *folder) offInFile(set *Set, by string, at time.Time) {
	if set == nil {
		return
	}
	off := map[string]Switched{}
	for name, r := range set.Remotes {
		if !r.Off {
			continue
		}
		since, ok := f.state.ByFile[name]
		if !ok {
			since = Switched{By: by, At: at}
		}
		off[name] = since
	}
	f.state.ByFile = off
}

func (f *folder) holders(id string) map[string]int {
	it := f.item(id)
	if it == nil || len(f.hands) == 0 {
		return nil
	}
	pieces := map[string]int{}
	for _, a := range it.Open {
		if f.hands[a.Worker] != nil {
			pieces[a.Worker]++
		}
	}
	return pieces
}

func (f *folder) worked(e ledger.Event, before map[string]int) {
	after := f.holders(e.Subject)
	for host, r := range f.hands {
		had, has := before[host], after[host]
		if had == 0 && has == 0 {
			continue
		}
		r.Worked, _ = time.Parse(time.RFC3339Nano, e.At)
		r.Did = r.Did || EndsWork(e) && has == 0
		r.Gave = r.Gave || EndsWork(e) && has < had
		r.Lapsed = r.Lapsed || e.Operation == OpLapsed && has < had
	}
}

func (r *RemoteRun) Says() string {
	switch {
	case !r.Ending.IsZero() && r.Fault != "":
		return "is being stopped: " + r.Why + ". Its stop failed, and is tried again: " + r.Fault
	case !r.Ending.IsZero():
		return "is being stopped: " + r.Why
	case r.Comes():
		return "is coming"
	}
	return "has joined"
}

func (r *RemoteRun) Ran(now time.Time) string {
	ran := now.Sub(r.Started).Truncate(time.Minute)
	if ran < time.Minute {
		return "less than a minute"
	}
	return strings.TrimSuffix(ran.String(), "0s")
}

type RemoteStanding struct {
	Name    string
	Open    int
	Most    int
	From    string `json:",omitempty"`
	Failed  int    `json:",omitempty"`
	Rests   bool   `json:",omitempty"`
	Reason  string `json:",omitempty"`
	On      bool
	Setting *Switched `json:",omitempty"`
	Person  *Switched `json:",omitempty"`
}

func (s Switched) says() string {
	text := "by " + s.By + " at " + s.At.UTC().Format(time.RFC3339)
	if s.Reason != "" {
		text += ": " + strings.TrimSuffix(s.Reason, ".")
	}
	return text
}

func (r RemoteStanding) String() string {
	var off []string
	if r.Setting != nil {
		off = append(off, RemoteOn(r.Name)+" is false, "+r.Setting.says())
	}
	if r.Person != nil {
		off = append(off, "switched off "+r.Person.says())
	}
	text := r.Name + " is on, and"
	if !r.On {
		text = r.Name + " is off: " + strings.Join(off, "; ") + ". It"
	}
	if r.Most == 0 {
		text += fmt.Sprintf(" has %d machines, and %s is not set, so none is started", r.Open, RemoteLimit(r.Name))
	} else {
		text += fmt.Sprintf(" has %d of %d machines by %s", r.Open, r.Most, r.From)
	}
	if r.Failed != 0 {
		text += fmt.Sprintf(", and failed %d times in a row", r.Failed)
	}
	if r.Rests && r.Setting == nil {
		text += ", so none is started by itself until a person starts one or switches remotes on"
	}
	if r.Reason != "" {
		text += ": " + r.Reason
	}
	return text
}

func (a Applied) mostFrom(r Remote) string {
	switch {
	case r.Most == 0:
		return ""
	case r.Limited:
		return RemotesFile
	case a.Running.Taken:
		return FromARunning
	}
	return fromTheApplied
}

func (a Applied) RemoteStandings(s State) (all []RemoteStanding) {
	for _, name := range slices.Sorted(maps.Keys(a.Remotes())) {
		def, failed := a.Remotes()[name], s.Failures[name]
		r := RemoteStanding{Name: name, Open: s.OpenOf(name), Most: def.Most, From: a.mostFrom(def), Failed: failed.Row, Rests: failed.Row >= def.Tries, Reason: failed.Reason, On: !s.Off && !def.Off}
		if def.Off {
			since := s.ByFile[name]
			if v, set := a.Running.Of(RemoteOn(name), ""); set && a.Running.Taken {
				since = v.Switched
			}
			r.Setting = &since
		}
		if s.Off {
			r.Person = &s.Switched
		}
		all = append(all, r)
	}
	return all
}
