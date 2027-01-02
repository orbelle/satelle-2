package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	Before     = 1
	Form       = 2
	handedFile = "handed.json"

	toStart      = "to start"
	beingStarted = "being started"
	atProcess    = "at its process"
	after        = "ending"
	pushing      = "pushing"
)

var (
	errHanded   = errors.New("it goes on under the next program")
	errNotReady = errors.New("something that runs cannot be handed over now")
)

type hand struct {
	f      *Factory
	action engine.Action
	lease  cloud.Lease
	phase  string
	taken  bool
	known  bool
	child  *child
	parcel *parcel
	since  time.Time
	long   bool
	free   func()
	done   func()
	within *hand
	gate   *child
	had    int
}

type inHand struct{}

func handOf(ctx context.Context) *hand {
	h, _ := ctx.Value(inHand{}).(*hand)
	return h
}

func (h *hand) event() uint64 { return cmp.Or(h.action.Event(), h.lease.Event) }

func (h *hand) goes(phase string) bool {
	if h == nil {
		return true
	}
	h.f.share.mu.Lock()
	defer h.f.share.mu.Unlock()
	if h.f.share.handed {
		return false
	}
	h.phase = phase
	return true
}

func (h *hand) works(c *child) {
	if h == nil {
		return
	}
	h.f.share.mu.Lock()
	defer h.f.share.mu.Unlock()
	h.child, h.phase = c, atProcess
	if h.within != nil {
		h.within.gate = c
	}
}

func (h *hand) sends(p *parcel, since time.Time) {
	if h == nil {
		return
	}
	h.f.share.mu.Lock()
	defer h.f.share.mu.Unlock()
	if !h.f.share.handed {
		h.parcel, h.since, h.phase = p, since, pushing
	}
}

func (h *hand) began() time.Time {
	if h == nil {
		return time.Now()
	}
	h.f.share.mu.Lock()
	defer h.f.share.mu.Unlock()
	if h.since.IsZero() {
		h.since = time.Now()
	}
	return h.since
}

func (h *hand) waitsLong() (since time.Time) {
	since = h.began()
	if h != nil {
		h.f.share.mu.Lock()
		defer h.f.share.mu.Unlock()
		h.long = true
	}
	return since
}

func (h *hand) isLong() bool {
	if h == nil {
		return false
	}
	h.f.share.mu.Lock()
	defer h.f.share.mu.Unlock()
	return h.long
}

func (h *hand) at() *child {
	if h == nil {
		return nil
	}
	return h.child
}

func (s *share) deadline(a engine.Action) (at time.Time, started bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hands {
		if h.child != nil && sameWork(h.action, a) {
			return h.child.deadline, true
		}
	}
	return at, false
}

func (h *hand) release() {
	for _, let := range []*func(){&h.done, &h.free} {
		if *let != nil {
			(*let)()
			*let = nil
		}
	}
}

func sameWork(a, b engine.Action) bool {
	return a.Item == b.Item && a.Visit == b.Visit && a.Gate == b.Gate && a.Part == b.Part && a.Attempt == b.Attempt && a.Kind == b.Kind
}

func (f *Factory) enter(a engine.Action, l cloud.Lease) *hand {
	s := &f.share
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.hands, func(h *hand) bool { return h.taken && sameWork(h.action, a) && (l.ID != 0 || h.lease.ID == 0) }); i >= 0 {
		h := s.hands[i]
		h.taken, h.action, h.lease = false, a, l
		return h
	}
	h := &hand{f: f, action: a, lease: l, phase: toStart}
	s.hands = append(s.hands, h)
	return h
}

func (f *Factory) letGo(h *hand) {
	f.share.mu.Lock()
	defer f.share.mu.Unlock()
	f.share.letGo(h)
}

func (s *share) letGo(h *hand) {
	if s.handed {
		return
	}
	s.hands = slices.DeleteFunc(s.hands, func(o *hand) bool { return o == h })
	h.release()
	if h.child != nil {
		h.child.stop()
	}
}

func (s *share) over() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handed
}

func (s *share) inHand(a engine.Action, taken bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.hands, func(h *hand) bool { return sameWork(h.action, a) && (!taken || h.taken && h.lease.ID == 0) })
}

func (s *share) runs(ctx context.Context, a engine.Action) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = append(s.running, &a)
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.running = slices.DeleteFunc(s.running, func(o *engine.Action) bool { return o == &a })
	})
}

func (s *share) own() (list []engine.Action) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.running {
		list = append(list, *a)
	}
	return list
}

func (s *share) within(sent uint64) bool {
	return !slices.ContainsFunc(s.own(), func(a engine.Action) bool { return a.Event() > sent })
}

func (s *share) atWork() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.hands, func(h *hand) bool { return h.lease.ID == 0 && h.action.Kind != engine.KindCheck })
}

func (s *share) expects(a engine.Action) (host int64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.expected, func(l cloud.Lease) bool { return carriedBy(a, l) })
	if i < 0 {
		return 0, false
	}
	return s.expected[i].Host, true
}

func (h *hand) ready() bool {
	switch h.phase {
	case toStart, pushing:
		return true
	case atProcess:
		h.child.mu.Lock()
		defer h.child.mu.Unlock()
		return h.child.keeps(h.taken)
	}
	return false
}

func (c *child) keeps(taken bool) bool {
	if c.exited {
		return taken && c.isOver()
	}
	return !c.killed
}

func (s *share) ready(jobs []engine.Action) bool {
	if s.handed || slices.ContainsFunc(s.hands, func(h *hand) bool { return !h.ready() }) {
		return false
	}
	for _, a := range jobs {
		if !slices.ContainsFunc(s.hands, func(h *hand) bool { return h.lease.ID == 0 && sameWork(h.action, a) }) &&
			!slices.ContainsFunc(s.errands, func(e *errand) bool { return carriedBy(a, e.lease) }) {
			return false
		}
	}
	for id, t := range s.tasks {
		if t.result == "" && !slices.ContainsFunc(s.hands, func(h *hand) bool { return h.lease.ID == id }) {
			return false
		}
	}
	return true
}

func (s *share) canLeave(jobs []engine.Action) (ready, idle bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready(jobs), len(jobs)+len(s.hands)+len(s.tasks) == 0
}

type loans []int

func (l *loans) file(f *os.File) (fd int, err error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return -1, err
	}
	if fault := raw.Control(func(of uintptr) { fd, err = unix.FcntlInt(of, unix.F_DUPFD_CLOEXEC, 3) }); fault != nil || err != nil {
		return -1, errors.Join(fault, err)
	}
	*l = append(*l, fd)
	return fd, nil
}

func (l *loans) text(text []byte) (fds []int, err error) {
	for len(text) != 0 {
		out, in, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		wrote, fault := 0, error(nil)
		if raw, err := in.SyscallConn(); err != nil {
			fault = err
		} else if err := raw.Write(func(fd uintptr) bool { wrote, fault = syscall.Write(int(fd), text); return true }); err != nil {
			fault = err
		}
		fd := -1
		if fault == nil {
			fd, fault = l.file(out)
		}
		in.Close()
		out.Close()
		if fault != nil || wrote <= 0 {
			return nil, errors.Join(errors.New("a pipe takes nothing"), fault)
		}
		fds = append(fds, fd)
		text = text[wrote:]
	}
	return fds, nil
}

func (l *loans) close() {
	for _, fd := range *l {
		syscall.Close(fd)
	}
	*l = nil
}

func inherited(fd int) *os.File {
	if fd < 0 {
		return nil
	}
	syscall.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), "handed over")
}

func KeepFromChildren() {
	files, _ := os.ReadDir("/dev/fd")
	for _, file := range files {
		if fd, err := strconv.Atoi(file.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
}

func poured(fds []int) (text []byte, err error) {
	for _, fd := range fds {
		file := inherited(fd)
		part, fault := io.ReadAll(file)
		file.Close()
		text, err = append(text, part...), errors.Join(err, fault)
	}
	return text, err
}

type spoken struct {
	Verdict  engine.Verdict    `json:",omitempty"`
	Reason   string            `json:",omitempty"`
	Session  string            `json:",omitempty"`
	Refusals []string          `json:",omitempty"`
	Fault    string            `json:",omitempty"`
	Calls    map[string]string `json:",omitempty"`
	Limited  bool              `json:",omitempty"`
	Until    time.Time         `json:",omitzero"`
	Last     string            `json:",omitempty"`
	Answer   string            `json:",omitempty"`
	Because  []string          `json:",omitempty"`
	Ran      string            `json:",omitempty"`
	Branch   engine.Chosen     `json:",omitzero"`
	Action   json.RawMessage   `json:",omitempty"`
	Stories  json.RawMessage   `json:",omitempty"`
	Joins    json.RawMessage   `json:",omitempty"`
	Rulings  json.RawMessage   `json:",omitempty"`
	Lacks    string            `json:",omitempty"`
	Tags     json.RawMessage   `json:",omitempty"`
	Missed   *string           `json:",omitempty"`
	Commands []string          `json:",omitempty"`
	Dir      string            `json:",omitempty"`
	Unbegun  bool              `json:",omitempty"`
}

type process struct {
	ID       int
	File     string
	Output   string
	Scratch  string `json:",omitempty"`
	Attached string `json:",omitempty"`
	SignIn   string `json:",omitempty"`
	Session  string `json:",omitempty"`
	Agent    *Agent `json:",omitempty"`
	Said     *spoken
	Deadline time.Time `json:",omitzero"`
	Late     bool      `json:",omitempty"`
	Over     bool      `json:",omitempty"`
	Lost     bool      `json:",omitempty"`
	Status   uint32    `json:",omitempty"`
	Memory   int64     `json:",omitempty"`
	Pipes    []int     `json:",omitempty"`
	Rests    [][]int   `json:",omitempty"`
	Activity *activity `json:",omitempty"`

	Again []int           `json:",omitempty"`
	First json.RawMessage `json:",omitempty"`
}

func (c *child) recorded(f *Factory, l *loans) (p *process, err error) {
	p = &process{ID: c.pid, File: c.file, Scratch: c.scratch, Attached: c.attached, SignIn: c.signIn, Output: filepath.Join(c.scratch, "out"), Session: c.session, Deadline: c.deadline,
		Late: c.late, Over: c.exited, Lost: c.lost, Status: uint32(c.status), Memory: cmp.Or(c.spent, spentIn(c.file))}
	if c.session == "" {
		return p, nil
	}
	a := c.answer
	calls := map[string]string{}
	for id, call := range a.calls {
		calls[id] = veil(call)
	}
	doing := c.doing
	p.Activity = &doing
	p.Agent, p.Output = &c.agent, filepath.Join(f.sessionDir(c.session), "output.log")
	missed := a.missed
	if missed != nil {
		said := veil(*missed)
		missed = &said
	}
	p.Said = &spoken{a.verdict, veil(a.reason), a.session, a.refused, veil(a.fault), calls, a.limited, a.until, veil(c.last), veil(a.word), veiled(a.because), veil(a.ran), engine.Chosen{Name: veil(a.branch.Name), Reason: veil(a.branch.Reason)}, json.RawMessage(veil(string(a.action))),
		json.RawMessage(veil(string(a.stories))), json.RawMessage(veil(string(a.joins))), json.RawMessage(veil(string(a.rulings))), veil(a.lacks), json.RawMessage(veil(string(a.tags))), missed, a.commands, a.dir, !a.began}
	for _, o := range c.outs {
		fd := -1
		if !o.over && !c.exited {
			if fd, err = l.file(o.file); err != nil {
				return nil, err
			}
		}
		rest, err := l.text(o.lines.rest)
		if err != nil {
			return nil, err
		}
		p.Pipes, p.Rests = append(p.Pipes, fd), append(p.Rests, rest)
	}
	if c.first != nil {
		first, err := json.Marshal(c.first)
		if err != nil {
			return nil, err
		}
		p.First = json.RawMessage(veil(string(first)))
	}
	if c.again != nil {
		again, err := json.Marshal(c.again)
		if err != nil {
			return nil, err
		}
		if p.Again, err = l.text(again); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *process) child(f *Factory) (*child, error) {
	c := &child{pid: p.ID, file: p.File, scratch: p.Scratch, attached: p.Attached, signIn: p.SignIn, session: p.Session, deadline: p.Deadline,
		late: p.Late, exited: p.Over, lost: p.Lost, status: syscall.WaitStatus(p.Status), spent: p.Memory}
	if p.Agent == nil {
		return c, nil
	}
	c.agent, c.doing = *p.Agent, activity{Heard: time.Now()}
	if p.Activity != nil {
		c.doing = *p.Activity
	}
	if p.Said != nil {
		a := p.Said
		c.last = a.Last
		c.answer = answer{a.Verdict, a.Reason, a.Session, a.Refusals, a.Fault, a.Calls, a.Limited, !a.Unbegun, false, a.Until, a.Answer, a.Because, a.Ran, a.Branch, a.Action, a.Stories, a.Joins, a.Rulings, "", a.Lacks, a.Tags, a.Missed, a.Commands, a.Dir}
	}
	if c.answer.calls == nil {
		c.answer.calls = map[string]string{}
	}
	outs, rests := make([]*os.File, 2), make([][]byte, 2)
	var faults []error
	if len(p.Again) != 0 {
		again, err := poured(p.Again)
		faults = append(faults, err, json.Unmarshal(again, &c.again))
	}
	if len(p.First) != 0 {
		faults = append(faults, json.Unmarshal(p.First, &c.first))
	}
	for i := range min(len(p.Pipes), len(p.Rests), 2) {
		rest, err := poured(p.Rests[i])
		outs[i], rests[i] = inherited(p.Pipes[i]), rest
		faults = append(faults, err)
	}
	faults = append(faults, c.hears(f, outs...))
	for i, o := range c.outs {
		o.lines.rest = rests[i]
	}
	return c, errors.Join(faults...)
}

type entry struct {
	Item    string
	Visit   int
	Step    string
	Gate    string `json:",omitempty"`
	Part    int    `json:",omitempty"`
	Attempt int
	Kind    engine.Kind
	Session string `json:",omitempty"`
	Phase   string
	Lease   *cloud.Lease `json:",omitempty"`
	Process *process     `json:",omitempty"`
	Parcel  *parcel      `json:",omitempty"`
	Since   time.Time    `json:",omitzero"`
	Most    int          `json:",omitempty"`
	Long    bool         `json:",omitempty"`
}

func (e entry) work() engine.Action {
	return engine.Action{Item: e.Item, Visit: e.Visit, Step: e.Step, Gate: e.Gate, Part: e.Part, Attempt: e.Attempt, Kind: e.Kind}
}

type keptFinding struct {
	Until time.Time
	Fault string    `json:",omitempty"`
	At    time.Time `json:",omitzero"`
	Again time.Time `json:",omitzero"`
	None  bool      `json:",omitempty"`
	Late  time.Time `json:",omitzero"`
	Slow  string    `json:",omitempty"`
	Said  string    `json:",omitempty"`
}

type handover struct {
	Form      int
	Serve     int
	Began     string
	Work      []entry
	Results   []cloud.Lease          `json:",omitempty"`
	Expected  []cloud.Lease          `json:",omitempty"`
	Items     int                    `json:",omitempty"`
	Unread    string                 `json:",omitempty"`
	Found     map[string]keptFinding `json:",omitempty"`
	Source    string                 `json:",omitempty"`
	Parts     []string               `json:",omitempty"`
	Passed    bool                   `json:",omitempty"`
	Concealed []int                  `json:",omitempty"`
	GitAsked  int                    `json:",omitempty"`
	GitKept   []int                  `json:",omitempty"`
	Scripts   []scriptAt             `json:",omitempty"`
	Written   time.Time              `json:",omitzero"`
}

func beganAt(pid int) string {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func (f *Factory) fill(r *handover, l *loans) error {
	s := &f.share
	for _, h := range s.hands {
		a := h.action
		e := entry{Item: a.Item, Visit: a.Visit, Step: a.Step, Gate: a.Gate, Part: a.Part, Attempt: a.Attempt, Kind: a.Kind, Session: a.Session,
			Phase: h.phase, Parcel: h.parcel, Since: h.since, Long: h.long, Most: f.crests().most(h)}
		if h.lease.ID != 0 {
			e.Lease = &h.lease
		}
		if h.phase == atProcess {
			var err error
			if e.Process, err = h.child.recorded(f, l); err != nil {
				return err
			}
			if h.child.session != "" {
				e.Session = h.child.session
			}
		}
		r.Work = append(r.Work, e)
	}
	for _, id := range slices.Sorted(maps.Keys(s.tasks)) {
		if t := s.tasks[id]; t.result != "" {
			done := t.lease
			done.Result = t.result
			r.Results = append(r.Results, done)
		}
	}
	r.Scripts, r.Written = f.scripts.list(), time.Now()
	f.able.mu.Lock()
	r.Items, r.Unread, r.Found = f.able.items, f.able.unread, map[string]keptFinding{}
	for need, found := range f.able.found {
		r.Found[need] = keptFinding{found.until, found.fault, found.at, found.again, found.none, found.late, found.slow, found.said}
	}
	r.Source, r.Parts, r.Passed = f.able.listed, f.able.parts, f.able.passed
	f.able.mu.Unlock()
	concealed.Lock()
	values, err := json.Marshal(concealed.values)
	concealed.Unlock()
	if err != nil {
		return err
	}
	if r.Concealed, err = l.text(values); err != nil {
		return err
	}
	return f.git.lends(r, l)
}

func (f *Factory) hand(jobs []engine.Action) (err error) {
	s := &f.share
	r := handover{Form: Form, Serve: os.Getpid(), Began: beganAt(os.Getpid())}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready(jobs) {
		return errNotReady
	}
	var children []*child
	for _, h := range s.hands {
		if h.phase != atProcess {
			continue
		}
		c := h.child
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.keeps(h.taken) {
			return errNotReady
		}
		if !c.exited {
			children = append(children, c)
		}
	}
	var lending loans
	for _, c := range children {
		c.until(time.Unix(1, 0))
	}
	defer func() {
		if err != nil {
			lending.close()
			f.git.stays()
			for _, c := range children {
				c.listen()
			}
		}
	}()
	r.Expected = slices.Clone(s.expected)
	for _, e := range s.errands {
		if e.lease.Turn == checked {
			r.Expected = append(r.Expected, e.lease)
		}
	}
	if err := f.fill(&r, &lending); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := writeSynced(f.runtime(handedFile), data); err != nil {
		return err
	}
	for _, c := range children {
		c.left = true
	}
	for _, h := range s.hands {
		if h.taken {
			h.release()
		}
	}
	s.expected, s.lent, s.handed = r.Expected, lending, true
	return nil
}

func writeSynced(path string, data []byte) error {
	part, err := os.OpenFile(path+".part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	if err := errors.Join(err, part.Sync(), part.Close()); err != nil {
		return err
	}
	return os.Rename(part.Name(), path)
}

func (f *Factory) handedOver() (r *handover, mine bool, err error) {
	data, err := os.ReadFile(f.runtime(handedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	r = &handover{}
	if err == nil {
		err = json.Unmarshal(data, r)
	}
	if err == nil && r.Form != Before && r.Form != Form {
		err = fmt.Errorf("it is of form %d, and this program reads forms %d and %d", r.Form, Before, Form)
	}
	if err != nil {
		return nil, false, err
	}
	same, _ := group{id: r.Serve, began: r.Began}.ours()
	return r, r.Serve == os.Getpid() && same, nil
}

func (f *Factory) takeOver(ctx context.Context, r *handover, mine bool, unread error, tell func(string)) {
	f.took = true
	if unread != nil {
		tell("what the program before this one handed over cannot be read, and its sessions are not taken over: " + unread.Error())
	}
	if r != nil {
		if mine {
			f.takeKnown(ctx, r, tell)
			f.scripts.takes(r.Scripts, r.Written)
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
	os.Remove(f.runtime(handedFile))
}

func (f *Factory) takeKnown(ctx context.Context, r *handover, tell func(string)) {
	var values []string
	data, err := poured(r.Concealed)
	if err == nil {
		err = json.Unmarshal(data, &values)
	}
	if err != nil {
		tell("the secrets that the program before this one has read are not known: " + err.Error())
	}
	for _, value := range values {
		conceal(value)
	}
	if r.Source != "" {
		agents, err := f.agentsHere(ctx, r.Source)
		tools, fault := f.toolsAt(ctx, r.Source)
		if err := errors.Join(err, fault); err != nil {
			tell("what the check of this machine was made of is not known: " + err.Error())
		}
		f.able.lists(r.Source, f.role.many(), agents, tools)
	}
	f.able.mu.Lock()
	defer f.able.mu.Unlock()
	f.able.items, f.able.unread, f.able.parts, f.able.passed = r.Items, r.Unread, r.Parts, r.Passed
	for need, found := range r.Found {
		f.able.found[need] = finding{at: found.At, again: found.Again, until: found.Until, fault: found.Fault, none: found.None, late: found.Late, slow: found.Slow, said: found.Said}
		if name, is := strings.CutPrefix(need, cloud.OfAgent); is && !found.Late.IsZero() {
			f.able.awaits(name, found.Late)
		}
	}
}

func (f *Factory) takeWork(e entry, open []engine.Action, mine bool) (why string) {
	p := e.Process
	if !mine {
		if p != nil {
			if end(p.File) == 0 {
				f.removes(p.File, p.Scratch)
			}
			os.RemoveAll(p.Attached)
			os.RemoveAll(p.SignIn)
		}
		return "another serve started it"
	}
	i := slices.IndexFunc(open, func(a engine.Action) bool { return sameWork(a, e.work()) })
	h := &hand{f: f, phase: e.Phase, taken: true, known: true, parcel: e.Parcel, since: e.Since, long: e.Long, had: e.Most}
	if p != nil {
		var err error
		if h.child, err = p.child(f); err != nil {
			why = err.Error()
		}
		c := h.child
		if !c.exited {
			if c.reap(); c.lost {
				why = "its process is gone"
			}
		}
		c.goOn()
	}
	if why == "" && i < 0 {
		why = "its attempt is no longer open"
	}
	if why != "" {
		if h.child != nil {
			f.endChild(h.child)
		}
		return why
	}
	h.action = open[i]
	if e.Session != "" {
		h.action.Session = e.Session
	}
	if e.Lease != nil {
		h.lease = *e.Lease
	}
	if p != nil {
		f.scripts.notes(h.action.Event(), false)
		h.free = f.occupy(h.action)
		if e.Kind != engine.KindAgent && e.Kind != engine.KindCold {
			found, _ := f.turns.LoadOrStore(e.Item, &turn{})
			h.done, _ = found.(*turn).command(func() error { return nil })
		}
	}
	f.share.mu.Lock()
	defer f.share.mu.Unlock()
	f.share.hands = append(f.share.hands, h)
	return ""
}

func (f *Factory) takeTasks(ctx context.Context, r *handover, open []engine.Action) {
	s := &f.share
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expected = r.Expected
	for _, l := range r.Results {
		s.tasks[l.ID] = &task{lease: l, cancel: func() {}, result: l.Result}
		f.scripts.notes(l.Event, true)
	}
	for _, h := range s.hands {
		if h.lease.ID != 0 {
			f.carry(ctx, h.lease, h.action)
		}
	}
}

func (f *Factory) taken() (files, sessions, attached, signIns []string) {
	f.share.mu.Lock()
	defer f.share.mu.Unlock()
	for _, h := range f.share.hands {
		if h.child != nil {
			files, sessions = append(files, h.child.file), append(sessions, h.child.session)
			attached, signIns = append(attached, h.child.attached), append(signIns, h.child.signIn)
		}
	}
	return files, sessions, attached, signIns
}

func (f *Factory) dropClosed() {
	open := f.Book.Begun(func(engine.Action) bool { return true })
	f.scripts.keepOnly(open)
	s := &f.share
	var closed []*hand
	s.mu.Lock()
	if !s.handed {
		s.hands = slices.DeleteFunc(s.hands, func(h *hand) bool {
			gone := h.taken && !slices.ContainsFunc(open, func(a engine.Action) bool { return sameWork(a, h.action) })
			if gone {
				closed = append(closed, h)
			}
			return gone
		})
	}
	s.mu.Unlock()
	for _, h := range closed {
		h.drop()
	}
}

func (h *hand) drop() {
	if h.child != nil {
		h.f.endChild(h.child)
	}
	h.release()
}

func (f *Factory) dropHands() (some bool) {
	s := &f.share
	s.mu.Lock()
	some = s.handed || len(s.hands)+len(s.expected) != 0
	hands, lending := s.hands, s.lent
	s.hands, s.expected, s.lent = nil, nil, nil
	s.mu.Unlock()
	for _, h := range hands {
		h.drop()
	}
	lending.close()
	return some
}

func (f *Factory) giveUp() error {
	if !f.dropHands() {
		return nil
	}
	os.Remove(f.runtime(handedFile))
	f.share.mu.Lock()
	f.share.handed = false
	f.share.mu.Unlock()
	if _, may := f.role.may(); !may {
		return nil
	}
	return f.lapse()
}

func (f *Factory) GiveUp() error {
	held, err := f.lock()
	if err != nil {
		f.dropHands()
		return nil
	}
	defer held.Close()
	return f.giveUp()
}

func GiveUp(handed []*Factory) error {
	var faults []error
	for _, f := range handed {
		faults = append(faults, f.GiveUp())
	}
	return errors.Join(faults...)
}

func GoOn(next Replaced, args, environment []string, handed []*Factory) error {
	var lending loans
	for _, f := range handed {
		f.share.mu.Lock()
		lending = append(lending, f.share.lent...)
		f.share.mu.Unlock()
	}
	syscall.ForkLock.Lock()
	for _, fd := range lending {
		unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0)
	}
	err := Become(next.Program, args, environment)
	for _, fd := range lending {
		unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC)
	}
	syscall.ForkLock.Unlock()
	return errors.Join(fmt.Errorf("%s cannot be started: %w", next.Program, err), GiveUp(handed))
}
