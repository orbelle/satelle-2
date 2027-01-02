package lead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

var errNotReady = errors.New("something that runs cannot be handed over now")

func KeepFromChildren() {
	files, _ := os.ReadDir("/dev/fd")
	for _, file := range files {
		if fd, err := strconv.Atoi(file.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
}

func (f *Factory) Fill(r *factory.Handover, l *factory.Loans) error {
	s := &f.Share
	for _, h := range s.Hands {
		a := h.Action
		e := factory.Entry{Item: a.Item, Visit: a.Visit, Step: a.Step, Gate: a.Gate, Part: a.Part, Attempt: a.Attempt, Kind: a.Kind, Session: a.Session,
			Phase: h.Phase, Parcel: h.Parcel, Since: h.Since, Long: h.Long, Most: f.Crests().Most(h)}
		if h.Lease.ID != 0 {
			e.Lease = &h.Lease
		}
		if h.Phase == factory.AtProcess {
			var err error
			if e.Process, err = h.Child.Recorded(f.Base(), l); err != nil {
				return err
			}
			if h.Child.Session != "" {
				e.Session = h.Child.Session
			}
		}
		r.Work = append(r.Work, e)
	}
	for _, id := range slices.Sorted(maps.Keys(s.Tasks)) {
		if t := s.Tasks[id]; t.Result != "" {
			done := t.Lease
			done.Result = t.Result
			r.Results = append(r.Results, done)
		}
	}
	f.Able.Mu.Lock()
	r.Items, r.Unread, r.Found = f.Able.Items, f.Able.Unread, map[string]factory.KeptFinding{}
	for need, found := range f.Able.Found {
		r.Found[need] = factory.KeptFinding{Until: found.Until, Fault: found.Fault, At: found.At, Again: found.Again, None: found.None, Late: found.Late, Slow: found.Slow, Said: found.Said}
	}
	r.Source, r.Parts, r.Passed = f.Able.Listed, f.Able.Parts, f.Able.Passed
	f.Able.Mu.Unlock()
	factory.Concealed.Lock()
	values, err := json.Marshal(factory.Concealed.Values)
	factory.Concealed.Unlock()
	if err != nil {
		return err
	}
	if r.Concealed, err = l.Text(values); err != nil {
		return err
	}
	return f.Git.Lends(r, l)
}

func (f *Factory) hand(jobs []engine.Action) (err error) {
	s := &f.Share
	r := factory.Handover{Form: factory.Form, Serve: os.Getpid(), Began: factory.BeganAt(os.Getpid())}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if !s.Ready(jobs) {
		return errNotReady
	}
	var children []*factory.Child
	for _, h := range s.Hands {
		if h.Phase != factory.AtProcess {
			continue
		}
		c := h.Child
		c.Mu.Lock()
		defer c.Mu.Unlock()
		if !c.Keeps(h.Taken) {
			return errNotReady
		}
		if !c.Exited {
			children = append(children, c)
		}
	}
	var lending factory.Loans
	for _, c := range children {
		c.Until(time.Unix(1, 0))
	}
	defer func() {
		if err != nil {
			lending.Close()
			f.Git.Stays()
			for _, c := range children {
				c.Listen()
			}
		}
	}()
	r.Expected = slices.Clone(s.Expected)
	for _, e := range s.Errands {
		if e.Lease.Turn == factory.Checked {
			r.Expected = append(r.Expected, e.Lease)
		}
	}
	if err := f.Fill(&r, &lending); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := factory.WriteSynced(f.Runtime(factory.HandedFile), data); err != nil {
		return err
	}
	for _, c := range children {
		c.Left = true
	}
	for _, h := range s.Hands {
		if h.Taken {
			h.Release()
		}
	}
	s.Expected, s.Lent, s.Handed = r.Expected, lending, true
	return nil
}

func (f *Factory) TakeOver(ctx context.Context, r *factory.Handover, mine bool, unread error, tell func(string)) {
	f.Took = true
	if unread != nil {
		tell("what the program before this one handed over cannot be read, and its sessions are not taken over: " + unread.Error())
	}
	if r != nil {
		if mine {
			f.TakeKnown(ctx, r, tell)
		}
		open := f.Book.Begun(func(engine.Action) bool { return true })
		for _, e := range r.Work {
			why := f.takeWork(e, open, mine)
			if why != "" {
				tell(fmt.Sprintf("the session of %s at %s, attempt %d, is not taken over: %s", e.Item, e.Step, e.Attempt, why))
			}
		}
		if mine {
			f.takeTasks(ctx, r, open)
		}
	}
	os.Remove(f.Runtime(factory.HandedFile))
}

func (f *Factory) TakeKnown(ctx context.Context, r *factory.Handover, tell func(string)) {
	var values []string
	data, err := factory.Poured(r.Concealed)
	if err == nil {
		err = json.Unmarshal(data, &values)
	}
	if err != nil {
		tell("the secrets that the program before this one has read are not known: " + err.Error())
	}
	for _, value := range values {
		factory.Conceal(value)
	}
	if r.Source != "" {
		agents, err := f.AgentsHere(ctx, r.Source)
		tools, fault := f.ToolsAt(ctx, r.Source)
		if err := errors.Join(err, fault); err != nil {
			tell("what the check of this machine was made of is not known: " + err.Error())
		}
		f.Able.Lists(r.Source, f.Role.Many(), agents, tools)
	}
	f.Able.Mu.Lock()
	defer f.Able.Mu.Unlock()
	f.Able.Items, f.Able.Unread, f.Able.Parts, f.Able.Passed = r.Items, r.Unread, r.Parts, r.Passed
	for need, found := range r.Found {
		f.Able.Found[need] = factory.Found{At: found.At, Again: found.Again, Until: found.Until, Fault: found.Fault, None: found.None, Late: found.Late, Slow: found.Slow, Said: found.Said}
		if name, is := strings.CutPrefix(need, cloud.OfAgent); is && !found.Late.IsZero() {
			f.Able.Awaits(name, found.Late)
		}
	}
}

func (f *Factory) takeWork(e factory.Entry, open []engine.Action, mine bool) (why string) {
	p := e.Process
	if !mine {
		if p != nil {
			if factory.End(p.File) == 0 {
				f.Removes(p.File, p.Scratch)
			}
			os.RemoveAll(p.Attached)
			os.RemoveAll(p.SignIn)
		}
		return "another serve started it"
	}
	i := slices.IndexFunc(open, func(a engine.Action) bool { return factory.SameWork(a, e.Work()) })
	h := &factory.Hand{F: f.Base(), Phase: e.Phase, Taken: true, Known: true, Parcel: e.Parcel, Since: e.Since, Long: e.Long, Had: e.Most}
	if p != nil {
		var err error
		if h.Child, err = p.Child(f.Base()); err != nil {
			why = err.Error()
		}
		c := h.Child
		if !c.Exited {
			if c.Reap(); c.Lost {
				why = "its process is gone"
			}
		}
		c.GoOn()
	}
	if why == "" && i < 0 {
		why = "its attempt is no longer open"
	}
	if why != "" {
		if h.Child != nil {
			f.EndChild(h.Child)
		}
		return why
	}
	h.Action = open[i]
	if e.Session != "" {
		h.Action.Session = e.Session
	}
	if e.Lease != nil {
		h.Lease = *e.Lease
	}
	if p != nil {
		h.Free = f.Occupy(h.Action)
		if e.Kind != engine.KindAgent && e.Kind != engine.KindCold {
			found, _ := f.Turns.LoadOrStore(e.Item, &work.Turn{})
			h.Done, _ = found.(*work.Turn).Command(func() error { return nil })
		}
	}
	f.Share.Mu.Lock()
	defer f.Share.Mu.Unlock()
	f.Share.Hands = append(f.Share.Hands, h)
	return ""
}

func (f *Factory) takeTasks(ctx context.Context, r *factory.Handover, open []engine.Action) {
	s := &f.Share
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.Expected = r.Expected
	for _, l := range r.Results {
		s.Tasks[l.ID] = &factory.Task{Lease: l, Cancel: func() {}, Result: l.Result}
		f.Scripts.Notes(l.Event, true)
	}
	for _, h := range s.Hands {
		if h.Lease.ID != 0 {
			f.CarryAction(ctx, h.Lease, h.Action)
		}
	}
}

func (f *Factory) Taken() (files, sessions, attached, signIns []string) {
	f.Share.Mu.Lock()
	defer f.Share.Mu.Unlock()
	for _, h := range f.Share.Hands {
		if h.Child != nil {
			files, sessions = append(files, h.Child.File), append(sessions, h.Child.Session)
			attached, signIns = append(attached, h.Child.Attached), append(signIns, h.Child.SignIn)
		}
	}
	return files, sessions, attached, signIns
}

func (f *Factory) DropClosed() {
	open := f.Book.Begun(func(engine.Action) bool { return true })
	f.Scripts.KeepOnly(open)
	s := &f.Share
	var closed []*factory.Hand
	s.Mu.Lock()
	if !s.Handed {
		s.Hands = slices.DeleteFunc(s.Hands, func(h *factory.Hand) bool {
			gone := h.Taken && !slices.ContainsFunc(open, func(a engine.Action) bool { return factory.SameWork(a, h.Action) })
			if gone {
				closed = append(closed, h)
			}
			return gone
		})
	}
	s.Mu.Unlock()
	for _, h := range closed {
		h.Drop()
	}
}

func (f *Factory) dropHands() (some bool) {
	s := &f.Share
	s.Mu.Lock()
	some = s.Handed || len(s.Hands)+len(s.Expected) != 0
	hands, lending := s.Hands, s.Lent
	s.Hands, s.Expected, s.Lent = nil, nil, nil
	s.Mu.Unlock()
	for _, h := range hands {
		h.Drop()
	}
	lending.Close()
	return some
}

func (f *Factory) GiveUpHeld() error {
	if !f.dropHands() {
		return nil
	}
	os.Remove(f.Runtime(factory.HandedFile))
	f.Share.Mu.Lock()
	f.Share.Handed = false
	f.Share.Mu.Unlock()
	if _, may := f.Role.May(); !may {
		return nil
	}
	return f.lapse()
}

func (f *Factory) GiveUp() error {
	held, err := f.Lock()
	if err != nil {
		f.dropHands()
		return nil
	}
	defer held.Close()
	return f.GiveUpHeld()
}
