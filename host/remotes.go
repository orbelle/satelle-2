package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const settling = 2 * again

const (
	willStart   = "start"
	willBegin   = "begin"
	willCheck   = "check"
	willJoin    = "join"
	willHold    = "hold"
	willRelease = "release"
	willEnd     = "end"
	willStop    = "stop"
)

type mind struct {
	busy   bool
	begun  bool
	gone   string
	held   time.Time
	away   time.Time
	looked time.Time
	tried  time.Time
}

type remotes struct {
	mu     sync.Mutex
	minds  map[string]mind
	sought sync.Map
}

func (r *remotes) mind(id string) mind {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.minds[id]
}

func (r *remotes) keep(id string, change func(*mind)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.minds == nil {
		r.minds = map[string]mind{}
	}
	m := r.minds[id]
	change(&m)
	r.minds[id] = m
}

func (r *remotes) forget(which func(id string, m mind) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.minds, func(id string, m mind) bool { return !m.busy && which(id, m) })
}

type awaited struct {
	item   string
	visit  int
	why    string
	since  time.Time
	labels []string
	late   bool
	more   int
	spares bool
}

type arrival struct {
	labels []string
	takes  int
}

type scene struct {
	now     time.Time
	applied engine.Applied
	state   engine.State
	waits   []awaited
	hosts   []cloud.Host
	holds   map[string][]string
	leased  map[string]bool
	mind    func(id string) mind
}

type deed struct {
	does   string
	id     string
	name   string
	host   string
	items  []string
	ending engine.Ending
}

func wrong(r engine.Remote, most, limit string) string {
	called := map[string]string{"Most": most, "Limit": limit}
	v := reflect.ValueOf(r)
	for _, key := range reflect.VisibleFields(v.Type()) {
		value := v.FieldByIndex(key.Index)
		if value.Kind() != reflect.Slice && value.Kind() != reflect.Bool && value.Kind() != reflect.Pointer && key.Name != "Key" && (value.IsZero() && key.Name != "Most" || value.CanInt() && value.Int() < 0) {
			return "." + cmp.Or(called[key.Name], strings.ToLower(key.Name)) + " is missing, or is not more than nothing"
		}
	}
	if r.Items != nil && *r.Items < 1 {
		return fmt.Sprintf(".items is %d, and it must be at least 1", *r.Items)
	}
	if r.Life <= r.Limit {
		return fmt.Sprintf(".life is %s, and it must be longer than %s, which is %s: the script stop needs that time", r.Life, limit, r.Limit)
	}
	return ""
}

func (c Config) onlyRemotes(secret string) (only bool) {
	for _, r := range c.Repositories {
		if slices.Contains(r.Secrets, secret) {
			return false
		}
	}
	for _, r := range c.Remotes {
		only = only || r.Key == secret || slices.Contains(r.Secrets, secret)
	}
	return only
}

func offNow(applied engine.Applied, state engine.State, name string) string {
	switch {
	case state.Off:
		return "remotes are switched off"
	case applied.Remotes()[name].Off:
		return engine.RemoteOn(name) + " is false"
	}
	return ""
}

func (s scene) decide() (deeds []deed) {
	var coming []arrival
	for _, r := range s.state.OpenRemotes() {
		def, _ := s.applied.Of(r)
		m := s.mind(r.ID)
		looks := !m.busy && s.now.Sub(m.looked) >= time.Duration(def.Every)
		if !r.Ending.IsZero() {
			if !m.busy && s.now.Sub(m.tried) >= time.Duration(def.Every) {
				deeds = append(deeds, deed{does: willStop, id: r.ID})
			}
			continue
		}
		d, waits := s.lives(r, def, m)
		if waits {
			coming = append(coming, arrival{def.Labels, def.Left(len(r.Took))})
		}
		switch {
		case d.does != "":
			d.id = r.ID
			deeds = append(deeds, d)
		case looks && !m.begun && r.Comes():
			deeds = append(deeds, deed{does: willBegin, id: r.ID})
		case looks:
			deeds = append(deeds, deed{does: willCheck, id: r.ID, items: s.holds[r.Host]})
		}
	}
	if s.state.Off {
		return deeds
	}
	for _, name := range slices.Sorted(maps.Keys(s.applied.Remotes())) {
		def := s.applied.Remotes()[name]
		if def.Off {
			continue
		}
		waits := slices.Clone(s.waits)
		if !s.follows(name) {
			waits = s.waited(def)
		}
		for _, c := range coming {
			if i := slices.IndexFunc(waits, func(w awaited) bool { return w.fits(c.labels) }); i >= 0 {
				waits = covered(waits, i, c.takes)
			}
		}
		waits = taken(waits, def)
		for open := s.state.OpenOf(name); len(waits) != 0 && open < def.Most && s.state.Failures[name].Row < def.Tries; open++ {
			w := waits[0]
			deeds = append(deeds, deed{does: willStart, name: name,
				ending: engine.Ending{Reason: fmt.Sprintf("%s waits since %s, and no machine takes it: %s", w.item, w.since.UTC().Format(time.RFC3339), w.why)}})
			waits, coming = covered(waits, 0, def.Left(0)), append(coming, arrival{def.Labels, def.Left(0)})
		}
	}
	return deeds
}

func covered(waits []awaited, i, takes int) []awaited {
	if waits[i].more < takes {
		return slices.Delete(waits, i, i+1)
	}
	waits[i].more -= takes
	return waits
}

func (s scene) follows(name string) bool {
	var newest *engine.RemoteRun
	for _, r := range s.state.Remotes {
		if r.Name == name && (newest == nil || cmp.Or(r.Started.Compare(newest.Started), cmp.Compare(r.ID, newest.ID)) > 0) {
			newest = r
		}
	}
	return newest != nil && s.applied.Sated(newest, 0) != ""
}

func (s scene) asks(r *engine.RemoteRun) bool {
	for _, id := range s.state.Live {
		for _, open := range s.state.Items[id].Open {
			if open.Asked && slices.Contains(r.Took, open.Event()) {
				return true
			}
		}
	}
	return false
}

func (s scene) waited(def engine.Remote) []awaited {
	return slices.DeleteFunc(slices.Clone(s.waits), func(w awaited) bool { return s.now.Sub(w.since) < time.Duration(def.After) })
}

func (w awaited) fits(labels []string) bool { return engine.Fits(w.labels, labels, w.late) }

func taken(waits []awaited, def engine.Remote) []awaited {
	return slices.DeleteFunc(waits, func(w awaited) bool { return !w.fits(def.Labels) })
}

func (s scene) lives(r *engine.RemoteRun, def engine.Remote, m mind) (d deed, comes bool) {
	i := slices.IndexFunc(s.hosts, func(h cloud.Host) bool { return h.Remote() == r.ID })
	serves := i >= 0 && s.hosts[i].Serves
	works := len(s.holds[r.Host]) != 0 || s.leased[r.Host]
	past := func(of engine.Duration, since time.Time) bool { return s.now.Sub(since) >= time.Duration(of) }
	ends := func(failed bool, format string, args ...any) (deed, bool) {
		return deed{does: willEnd, ending: engine.Ending{Failed: failed, Reason: fmt.Sprintf(format, args...)}}, false
	}
	kept := !m.held.IsZero() && m.held.Before(s.now)
	sated := s.applied.Sated(r, 0) != ""
	fresh := !sated && !r.Comes() && !works && r.Worked.IsZero() && s.now.Sub(r.Joined) < settling
	off := offNow(s.applied, s.state, r.Name)
	places := false
	if serves {
		o, ok := offered(s.hosts[i])
		places = ok && o.Cannot == ""
	}
	switch {
	case sated && !works && !s.asks(r):
		if d, comes = ends(false, "it finished its number of items, which is %d", *def.Items); r.Lapsed && !r.Gave {
			d, comes = ends(true, "it finished none of its number of items, which is %d", *def.Items)
		}
		d.ending.Idle = true
		return d, comes
	case past(def.Life-def.Limit, r.Started):
		return ends(!r.Did, "its life of %s is over", def.Life)
	case r.Comes() && places:
		return deed{does: willJoin, host: s.hosts[i].Worker()}, true
	case r.Comes() && past(def.Silent, r.Started):
		return ends(true, "it was not ready for work in %s", def.Silent)
	case !r.Comes() && !serves && !m.away.IsZero() && past(def.Silent, m.away):
		return ends(true, "it did not answer for %s", def.Silent)
	case m.gone != "" && !serves:
		return ends(true, "it is not there any more: %s", m.gone)
	case off != "" && !works && (r.Comes() || kept):
		d, comes = ends(false, "%s", off)
		d.ending.Idle = true
		return d, comes
	}
	since := r.Joined
	if r.Worked.After(since) {
		since = r.Worked
	}
	idle := !r.Comes() && !works && (off != "" || !fresh && past(def.Idle, since))
	switch {
	case idle && kept:
		d, comes = ends(!r.Did && len(taken(s.waited(def), def)) != 0, "it had no work for %s", def.Idle)
		d.ending.Idle = true
		return d, comes
	case idle:
		return deed{does: willHold}, false
	case !m.held.IsZero():
		return deed{does: willRelease}, false
	}
	return deed{}, r.Comes() || fresh
}

func (f *Factory) hires() bool {
	hires := false
	if j, err := f.joined(); j != nil && err == nil {
		f.Book.View(func(applied engine.Applied, state engine.State) {
			hires = len(applied.Remotes()) != 0 || len(state.OpenRemotes()) != 0
		})
	}
	f.role.mu.Lock()
	defer f.role.mu.Unlock()
	f.role.hires = hires
	return hires
}

func (f *Factory) keptBack(h cloud.Host) (why string, over bool) {
	id := h.Remote()
	if id == "" {
		return "", false
	}
	held := !f.remotes.mind(id).held.IsZero()
	f.Book.View(func(applied engine.Applied, state engine.State) {
		r := state.Remotes[id]
		switch {
		case r == nil:
		case !r.Ended.IsZero():
			over = true
		case !r.Ending.IsZero():
			why = "it is being stopped: " + r.Why
		case offNow(applied, state, r.Name) != "":
			why = offNow(applied, state, r.Name) + ", and it gets no new work"
		case held:
			why = "it had no work for long, and is about to be stopped"
		}
	})
	return why, over
}

func (f *Factory) seeks(ctx context.Context, a engine.Action, who, why string) {
	short, spares := false, false
	if who == "" {
		short, spares = f.short(ctx, a)
	}
	if !short {
		f.remotes.sought.Delete(pieceOf(a))
		return
	}
	if awaits := a.Awaits(); awaits != "" {
		why = "it waits for " + awaits + ": " + why
	}
	now := awaited{item: a.Item, visit: a.Visit, why: why, since: time.Now(), labels: a.Labels, late: f.isLate(a), spares: spares}
	if was, ok := f.remotes.sought.Load(pieceOf(a)); ok && was.(awaited).visit == a.Visit {
		now.since = was.(awaited).since
	}
	f.remotes.sought.Store(pieceOf(a), now)
}

func (f *Factory) remoteHelps(a engine.Action) bool {
	if run := f.runOf(a.Item); run != nil && run.Machine != "" {
		return false
	}
	return a.Look == nil && !a.Prime && !f.applies(a) && f.role.hiring()
}

type hindmost struct {
	names, full []string
	carries     bool
	sends       bool
	carrySends  bool
	lacks       []string
	unready     []string
}

func (b *hindmost) adds(name string, carries bool) {
	b.names, b.carries = append(b.names, name), b.carries || carries
}

func (b *hindmost) refused(remote string, is refusing, carries bool) {
	switch {
	case is == sending:
		b.sends, b.carrySends = true, b.carrySends || carries
	case remote == "":
	case is == wanting:
		b.lacks = append(b.lacks, remote)
	case is == perhaps:
		b.unready = append(b.unready, remote)
	}
}

func (f *Factory) awaitsOther(a engine.Action, target string, late bool, behind hindmost) (why string) {
	if behind.carrySends || behind.sends && !behind.carries {
		why, _ = f.unsent(a, target)
		return why
	}
	if target == "" || !f.remoteHelps(a) {
		return ""
	}
	if _, failed := f.unsent(a, target); failed {
		return ""
	}
	late = late && !behind.carries
	f.Book.View(func(applied engine.Applied, state engine.State) {
		var lacks []string
		for _, id := range behind.lacks {
			if r := state.Remotes[id]; r != nil {
				lacks = append(lacks, r.Name)
			}
		}
		for _, r := range state.OpenRemotes() {
			def, _ := applied.Of(r)
			settles := slices.Contains(behind.unready, r.ID) && time.Since(r.Joined) < settling
			if (r.Comes() || settles) && offNow(applied, state, r.Name) == "" && !slices.Contains(lacks, r.Name) && engine.Fits(a.Labels, def.Labels, late) {
				why = "remote " + r.ID + " is starting"
				return
			}
		}
		for _, name := range slices.Sorted(maps.Keys(applied.Remotes())) {
			def := applied.Remotes()[name]
			if offNow(applied, state, name) == "" && !slices.Contains(lacks, name) && engine.Fits(a.Labels, def.Labels, late) && state.OpenOf(name) < def.Most && state.Failures[name].Row < def.Tries {
				why = "a machine of remote " + name + " can be started"
				return
			}
		}
	})
	return why
}

func (f *Factory) short(ctx context.Context, a engine.Action) (short, spares bool) {
	c, err := f.Config(ctx)
	if err != nil || !f.oneMoreHelps(c, a) {
		return false, false
	}
	who, _, _, _, spares := f.pick(ctx, c, a, f.isLate(a))
	return who == "", spares
}

func (f *Factory) oneMoreHelps(c Config, a engine.Action) bool {
	if !f.remoteHelps(a) || a.NoPlace && len(f.Book.Begun(needsNoPlace)) != 0 {
		return false
	}
	if a.Kind != engine.KindCheck && f.paced(c, a) != "" {
		byLoad := false
		f.Book.View(func(_ engine.Applied, state engine.State) { byLoad = c.Parallel.Now(state.Pace).By == engine.ByLoad })
		if !byLoad {
			return false
		}
	}
	return true
}

func (f *Factory) awaiting(ctx context.Context) (waits []awaited) {
	due, err := f.Book.Due()
	if err != nil {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return nil
	}
	free, working := len(due), map[string]bool{}
	if c.Parallel != nil {
		working = f.atWork(c)
		f.Book.View(func(_ engine.Applied, state engine.State) {
			now := c.Parallel.Now(state.Pace)
			free = min(now.History, now.Limit) - len(working)
		})
	}
	spares := func(a engine.Action) int {
		if found, ok := f.remotes.sought.Load(pieceOf(a)); ok && found.(awaited).spares {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(due, func(a, b engine.Action) int { return spares(a) - spares(b) })
	for _, a := range due {
		check := a.Kind == engine.KindCheck && len(a.Labels) != 0
		found, ok := f.remotes.sought.Load(pieceOf(a))
		if !ok || !a.Works() && !check || found.(awaited).visit != a.Visit {
			continue
		}
		w := found.(awaited)
		if i := slices.IndexFunc(waits, func(o awaited) bool { return o.item == a.Item && slices.Equal(o.labels, w.labels) }); i >= 0 {
			waits[i].late = waits[i].late || w.late
			waits[i].more++
			continue
		}
		if target, err := f.target(a.Item); err != nil || target == "" {
			continue
		} else if why, _ := f.unsent(a, target); why != "" {
			continue
		}
		if !check && !a.NoPlace && !working[a.Item] {
			if free <= 0 {
				continue
			}
			free--
			working[a.Item] = true
		}
		waits = append(waits, w)
	}
	return waits
}

func (f *Factory) scene(ctx context.Context, now time.Time) scene {
	s := scene{now: now, waits: f.awaiting(ctx), hosts: f.role.known(), holds: map[string][]string{}, leased: map[string]bool{}, mind: f.remotes.mind}
	for who, items := range f.held() {
		s.holds[who] = slices.Sorted(maps.Keys(items))
	}
	f.share.mu.Lock()
	defer f.share.mu.Unlock()
	for _, l := range f.share.leases {
		if l.Milliseconds > 0 {
			s.leased[cloud.Host{ID: l.Host}.Worker()] = true
		}
	}
	return s
}

func (f *Factory) noteAway(now time.Time) {
	serve := map[string]bool{}
	for _, h := range f.role.known() {
		if h.Serves {
			serve[h.Remote()] = true
		}
	}
	open := map[string]bool{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, r := range state.OpenRemotes() {
			open[r.ID] = true
		}
	})
	f.remotes.forget(func(id string, _ mind) bool { return !open[id] })
	for id := range open {
		f.remotes.keep(id, func(m *mind) {
			if serve[id] {
				m.away = time.Time{}
			} else if m.away.IsZero() {
				m.away = now
			}
		})
	}
}

func (f *Factory) tend(ctx context.Context, tell func(string), beside func(func())) {
	hires := f.hires()
	if _, may := f.role.may(); !may {
		f.remotes.forget(func(string, mind) bool { return true })
		return
	}
	if !hires || f.lacks(ctx) != nil {
		return
	}
	now := time.Now()
	f.noteAway(now)
	for more := true; more && ctx.Err() == nil; {
		more = false
		var deeds []deed
		s := f.scene(ctx, now)
		f.Book.View(func(applied engine.Applied, state engine.State) {
			s.applied, s.state = applied, state
			deeds = s.decide()
		})
		for _, d := range deeds {
			changed, err := f.fulfil(ctx, d, now, tell, beside)
			if err != nil {
				tell(err.Error())
			}
			more = more || changed
		}
	}
}

func (f *Factory) fulfil(ctx context.Context, d deed, now time.Time, tell func(string), beside func(func())) (changed bool, err error) {
	switch d.does {
	case willStart:
		_, err = f.startRemote(d.name, d.ending.Reason, satelle)
		return err == nil, err
	case willJoin:
		err = f.Book.JoinRemote(d.id, d.host, satelle)
		return err == nil, err
	case willEnd:
		err = f.Book.EndRemote(d.id, d.ending, satelle)
		return err == nil, err
	case willHold:
		f.remotes.keep(d.id, func(m *mind) { m.held = now })
		return false, nil
	case willRelease:
		f.remotes.keep(d.id, func(m *mind) { m.held = time.Time{} })
		return false, nil
	}
	f.remotes.keep(d.id, func(m *mind) { m.busy = true })
	beside(func() {
		defer f.remotes.keep(d.id, func(m *mind) {
			if m.busy = false; d.does == willStop {
				m.tried = time.Now()
			} else {
				m.looked = time.Now()
			}
		})
		if err := f.runs(ctx, d); err != nil && ctx.Err() == nil {
			tell(fmt.Sprintf("remote %s: %v", d.id, err))
		}
	})
	return false, nil
}

func (f *Factory) whileMay(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		for ctx.Err() == nil {
			if _, may := f.role.may(); !may {
				cancel()
			}
			wait(ctx, every)
		}
	}()
	return ctx, cancel
}

func (f *Factory) runs(ctx context.Context, d deed) error {
	ctx, cancel := f.whileMay(ctx)
	defer cancel()
	if err := f.isSent(ctx); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d.does == willStop {
		shut := f.shutOut(ctx, d.id)
		said := f.remoteScript(ctx, d, willStop)
		var why []string
		if said.Verdict != engine.Passed {
			why = append(why, said.Reason)
		}
		if shut != nil {
			why = append(why, "its sign-in is not ended: "+veil(shut.Error()))
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case len(why) == 0:
			return f.Book.RemoteEnded(d.id, satelle)
		}
		reason := strings.Join(why, "; ")
		err := f.Book.RemoteFault(d.id, reason, satelle)
		if errors.As(err, new(engine.Refusal)) {
			err = nil
		}
		return cmp.Or(err, fmt.Errorf("it is not stopped: %s", reason))
	}
	said := f.remoteScript(ctx, d, willCheck)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case said.Verdict == engine.Cannot:
		return fmt.Errorf("whether it is there cannot be told: %s", said.Reason)
	case said.Verdict == engine.Passed:
		f.remotes.keep(d.id, func(m *mind) { m.begun, m.gone = true, "" })
		return nil
	case d.does == willCheck:
		f.remotes.keep(d.id, func(m *mind) { m.gone = cmp.Or(said.Reason, "the check says so") })
		return nil
	}
	if !f.comes(d.id) {
		return nil
	}
	said = f.remoteScript(ctx, d, willStart)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case said.Verdict == engine.Passed:
		f.remotes.keep(d.id, func(m *mind) { m.begun = true })
		return nil
	}
	return f.Book.EndRemote(d.id, engine.Ending{Failed: true, Reason: "it was not started: " + said.Reason}, satelle)
}

func (f *Factory) shutOut(ctx context.Context, id string) error {
	keyed := false
	f.Book.View(func(applied engine.Applied, state engine.State) {
		def, _ := applied.Of(state.Remotes[id])
		keyed = def.Key != ""
	})
	if keyed {
		return nil
	}
	s, factory, err := f.atServer()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	return s.EndRemote(ctx, factory, id)
}

func (f *Factory) atServer() (s client.SignIn, factory string, err error) {
	j, err := f.joined()
	if err != nil || j == nil {
		return s, "", cmp.Or(err, errNoHub)
	}
	s, err = client.SignedIn(j.Server)
	return s, j.Name, err
}

func (f *Factory) signsIn(ctx context.Context, r engine.RemoteRun, def engine.Remote, c Config) (string, error) {
	if def.Key != "" {
		value, err := f.read(ctx, def.Key, c.Secrets[def.Key])
		return "SATELLE_AGENT_SIGNIN_KEY=" + value, err
	}
	s, factory, err := f.atServer()
	if err != nil {
		return "", err
	}
	pass, err := s.Pass(ctx, factory, r.ID, time.Until(r.Started.Add(time.Duration(def.Life))))
	conceal(pass)
	return "SATELLE_AGENT_SIGNIN_PASS=" + pass, err
}

func (f *Factory) comes(id string) (comes bool) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		r := state.Remotes[id]
		comes = r != nil && r.Comes()
	})
	return comes
}

func (f *Factory) remoteScript(ctx context.Context, d deed, does string) engine.Report {
	var r engine.RemoteRun
	var def engine.Remote
	var source string
	f.Book.View(func(applied engine.Applied, state engine.State) {
		r = *state.Remotes[d.id]
		def, source = applied.Of(&r)
	})
	within, cancel := context.WithTimeout(ctx, time.Duration(def.Limit))
	defer cancel()
	command := map[string]string{willCheck: def.Check, willStart: def.Start, willStop: def.Stop}[does]
	said, err := f.remoteCommand(within, r, def, source, command, does == willStart, d.items)
	if err != nil {
		said = engine.Report{Verdict: engine.Cannot, Reason: veil(err.Error())}
	}
	if within.Err() != nil && ctx.Err() == nil && said.Verdict != engine.Passed {
		said = engine.Report{Verdict: engine.Cannot, Reason: strings.TrimSpace(fmt.Sprintf("%s took longer than %s. %s", command, def.Limit, said.Reason))}
	}
	return said
}

func (f *Factory) remoteCommand(ctx context.Context, r engine.RemoteRun, def engine.Remote, source, command string, starts bool, items []string) (engine.Report, error) {
	var none engine.Report
	j, err := f.joined()
	if err != nil || j == nil {
		return none, cmp.Or(err, errNoHub)
	}
	if err := f.hold(ctx, source); err != nil {
		return none, err
	}
	c, err := f.configAt(ctx, source)
	if err != nil {
		return none, err
	}
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return none, err
	}
	env := []string{"SATELLE_REMOTE=" + r.ID, "SATELLE_REMOTE_NAME=" + r.Name, "SATELLE_SERVER=" + j.Server, "SATELLE_FACTORY_URL=" + f.address(ctx),
		fmt.Sprintf("SATELLE_REMOTE_LIFE=%d", int(time.Duration(def.Life).Seconds())), "SATELLE_REMOTE_ITEMS=" + strings.Join(items, " ")}
	for _, name := range def.Secrets {
		value, err := f.read(ctx, name, c.Secrets[name])
		if err != nil {
			return none, err
		}
		env = append(env, name+"="+value)
	}
	if starts {
		signIn, err := f.signsIn(ctx, r, def, c)
		if err != nil {
			return none, err
		}
		env = append(env, signIn)
	}
	file, through, err := f.registered(ofScript, "")
	if err != nil {
		return none, err
	}
	defer ended(file)
	return engine.Commands{Base: f.environ(c), Env: env, Through: through, End: syscall.SIGTERM, Hide: veil, Work: func(string) string { return f.Root },
		Scripts: func(string) string { return filepath.Join(dir, "scripts") }}.Run(ctx, engine.Action{Command: command}), nil
}

func (f *Factory) address(ctx context.Context) string {
	branch, _ := f.tree().line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	r := Repository{Path: f.Root, Branch: branch}
	remote, err := r.remote(ctx)
	if err != nil {
		return ""
	}
	url, err := r.tree().line(ctx, "remote", "get-url", remote)
	if err != nil || plain("the factory", url) != nil {
		return ""
	}
	return url
}

func webOf(address, commit string) string {
	u, err := url.Parse(address)
	if signIn, rest, found := strings.Cut(address, "@"); found && !strings.Contains(address, "://") {
		host, path, _ := strings.Cut(rest, ":")
		if strings.HasPrefix(path, "/") {
			return ""
		}
		u, err = url.Parse("ssh://" + signIn + "@" + host + "/" + path)
	}
	if err != nil || u.Hostname() == "" {
		return ""
	}
	path := strings.TrimSuffix(strings.TrimSuffix(u.EscapedPath(), "/"), ".git")
	if strings.Trim(path, "/") == "" {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		return u.Scheme + "://" + u.Host + path + "/commit/" + commit
	case "ssh":
		if u.User.Username() == "git" && strings.Contains(u.Hostname(), ".") {
			return "https://" + u.Hostname() + path + "/commit/" + commit
		}
	}
	return ""
}

var errNoHub error = engine.Refusal("this factory has not joined a server, and a remote joins through it")

func (f *Factory) StartRemote(name string, by engine.Actor) (string, error) {
	return f.startRemote(name, by.Name+" asked for it", by)
}

func (f *Factory) startRemote(name, reason string, by engine.Actor) (string, error) {
	if j, err := f.joined(); err != nil || j == nil {
		return "", cmp.Or(err, errNoHub)
	}
	id, err := ledger.NewID("rem", func(id string) (taken bool) {
		f.Book.View(func(_ engine.Applied, state engine.State) { taken = state.Remotes[id] != nil })
		return taken
	})
	if err != nil {
		return "", err
	}
	return id, f.Book.StartRemote(id, name, veil(reason), by)
}

func (f *Factory) StopRemote(id, reason string, by engine.Actor) error {
	return f.Book.EndRemote(id, engine.Ending{Reason: veil(cmp.Or(reason, by.Name+" asked for it"))}, by)
}

func (f *Factory) SwitchRemotes(on bool, reason string, by engine.Actor) error {
	return f.Book.SwitchRemotes(on, veil(reason), by)
}

func (f *Factory) actOnRemote(a cloud.Act, by engine.Actor) error {
	switch a.To {
	case cloud.RemoteStart:
		_, err := f.StartRemote(a.About, by)
		return err
	case cloud.RemoteStop:
		return f.StopRemote(a.About, a.Reason, by)
	case cloud.RemoteOff, cloud.RemoteOn:
		return f.SwitchRemotes(a.To == cloud.RemoteOn, a.Reason, by)
	}
	return engine.Refusal("this version cannot " + a.To + " a remote")
}
