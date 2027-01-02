package factory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	HandedFile = "handed.json"

	ToStart      = "to start"
	BeingStarted = "being started"
	AtProcess    = "at its process"
	Pushing      = "pushing"
)

var ErrHanded = errors.New("it goes on under the next program")

type Hand struct {
	F      *Factory
	Action engine.Action
	Lease  cloud.Lease
	Phase  string
	Taken  bool
	Known  bool
	Child  *Child
	Parcel *Parcel
	Since  time.Time
	Long   bool
	Free   func()
	Done   func()
	Within *Hand
	gate   *Child
	Had    int
}

type InHand struct{}

func HandOf(ctx context.Context) *Hand {
	h, _ := ctx.Value(InHand{}).(*Hand)
	return h
}

func (h *Hand) Goes(phase string) bool {
	if h == nil {
		return true
	}
	h.F.Share.Mu.Lock()
	defer h.F.Share.Mu.Unlock()
	if h.F.Share.Handed {
		return false
	}
	h.Phase = phase
	return true
}

func (h *Hand) Works(c *Child) {
	if h == nil {
		return
	}
	h.F.Share.Mu.Lock()
	defer h.F.Share.Mu.Unlock()
	h.Child, h.Phase = c, AtProcess
	if h.Within != nil {
		h.Within.gate = c
	}
}

func (h *Hand) Sends(p *Parcel, since time.Time) {
	if h == nil {
		return
	}
	h.F.Share.Mu.Lock()
	defer h.F.Share.Mu.Unlock()
	if !h.F.Share.Handed {
		h.Parcel, h.Since, h.Phase = p, since, Pushing
	}
}

func (h *Hand) Began() time.Time {
	if h == nil {
		return time.Now()
	}
	h.F.Share.Mu.Lock()
	defer h.F.Share.Mu.Unlock()
	if h.Since.IsZero() {
		h.Since = time.Now()
	}
	return h.Since
}

func (h *Hand) WaitsLong() (since time.Time) {
	since = h.Began()
	if h != nil {
		h.F.Share.Mu.Lock()
		defer h.F.Share.Mu.Unlock()
		h.Long = true
	}
	return since
}

func (h *Hand) IsLong() bool {
	if h == nil {
		return false
	}
	h.F.Share.Mu.Lock()
	defer h.F.Share.Mu.Unlock()
	return h.Long
}

func (h *Hand) At() *Child {
	if h == nil {
		return nil
	}
	return h.Child
}

func (s *Share) Deadline(a engine.Action) (at time.Time, started bool) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, h := range s.Hands {
		if h.Child != nil && SameWork(h.Action, a) {
			return h.Child.Deadline, true
		}
	}
	return at, false
}

func (h *Hand) Release() {
	for _, let := range []*func(){&h.Done, &h.Free} {
		if *let != nil {
			(*let)()
			*let = nil
		}
	}
}

func SameWork(a, b engine.Action) bool {
	return a.Item == b.Item && a.Visit == b.Visit && a.Gate == b.Gate && a.Part == b.Part && a.Attempt == b.Attempt && a.Kind == b.Kind
}

func (s *Share) LetGo(h *Hand) {
	if s.Handed {
		return
	}
	s.Hands = slices.DeleteFunc(s.Hands, func(o *Hand) bool { return o == h })
	h.Release()
	if h.Child != nil {
		h.Child.stop()
	}
}

func (s *Share) Over() bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Handed
}

func (s *Share) InHand(a engine.Action, taken bool) bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return slices.ContainsFunc(s.Hands, func(h *Hand) bool { return SameWork(h.Action, a) && (!taken || h.Taken && h.Lease.ID == 0) })
}

func (s *Share) Runs(ctx context.Context, a engine.Action) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.running = append(s.running, &a)
	context.AfterFunc(ctx, func() {
		s.Mu.Lock()
		defer s.Mu.Unlock()
		s.running = slices.DeleteFunc(s.running, func(o *engine.Action) bool { return o == &a })
	})
}

func (s *Share) Own() (list []engine.Action) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, a := range s.running {
		list = append(list, *a)
	}
	return list
}

func (s *Share) Within(sent uint64) bool {
	return !slices.ContainsFunc(s.Own(), func(a engine.Action) bool { return a.Event() > sent })
}

func (s *Share) AtWork() bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return slices.ContainsFunc(s.Hands, func(h *Hand) bool { return h.Lease.ID == 0 && h.Action.Kind != engine.KindCheck })
}

func (s *Share) Expects(a engine.Action) (host int64, ok bool) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	i := slices.IndexFunc(s.Expected, func(l cloud.Lease) bool { return CarriedBy(a, l) })
	if i < 0 {
		return 0, false
	}
	return s.Expected[i].Host, true
}

func (h *Hand) ready() bool {
	switch h.Phase {
	case ToStart, Pushing:
		return true
	case AtProcess:
		h.Child.Mu.Lock()
		defer h.Child.Mu.Unlock()
		return h.Child.Keeps(h.Taken)
	}
	return false
}

func (c *Child) Keeps(taken bool) bool {
	if c.Exited {
		return taken && c.IsOver()
	}
	return !c.Killed
}

func (s *Share) Ready(jobs []engine.Action) bool {
	if s.Handed || slices.ContainsFunc(s.Hands, func(h *Hand) bool { return !h.ready() }) {
		return false
	}
	for _, a := range jobs {
		if !slices.ContainsFunc(s.Hands, func(h *Hand) bool { return h.Lease.ID == 0 && SameWork(h.Action, a) }) &&
			!slices.ContainsFunc(s.Errands, func(e *Errand) bool { return CarriedBy(a, e.Lease) }) {
			return false
		}
	}
	for id, t := range s.Tasks {
		if t.Result == "" && !slices.ContainsFunc(s.Hands, func(h *Hand) bool { return h.Lease.ID == id }) {
			return false
		}
	}
	return true
}

func (s *Share) CanLeave(jobs []engine.Action) (ready, idle bool) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Ready(jobs), len(jobs)+len(s.Hands)+len(s.Tasks) == 0
}

type Loans []int

func (l *Loans) file(f *os.File) (fd int, err error) {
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

func (l *Loans) Text(text []byte) (fds []int, err error) {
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

func (l *Loans) Close() {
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

func Poured(fds []int) (text []byte, err error) {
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

type Process struct {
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
	Activity *Activity `json:",omitempty"`

	Again []int           `json:",omitempty"`
	First json.RawMessage `json:",omitempty"`
}

func (c *Child) Recorded(f *Factory, l *Loans) (p *Process, err error) {
	p = &Process{ID: c.pid, File: c.File, Scratch: c.Scratch, Attached: c.Attached, SignIn: c.SignIn, Output: filepath.Join(c.Scratch, "out"), Session: c.Session, Deadline: c.Deadline,
		Late: c.Late, Over: c.Exited, Lost: c.Lost, Status: uint32(c.Status), Memory: cmp.Or(c.Spent, SpentIn(c.File))}
	if c.Session == "" {
		return p, nil
	}
	a := c.Answer
	calls := map[string]string{}
	for id, call := range a.Calls {
		calls[id] = Veil(call)
	}
	doing := c.Doing
	p.Activity = &doing
	p.Agent, p.Output = &c.Agent, filepath.Join(f.SessionDir(c.Session), "output.log")
	missed := a.Missed
	if missed != nil {
		said := Veil(*missed)
		missed = &said
	}
	p.Said = &spoken{a.Verdict, Veil(a.Reason), a.Session, a.Refused, Veil(a.Fault), calls, a.limited, a.Until, Veil(c.last), Veil(a.Word), VeiledTexts(a.Because), Veil(a.Ran), engine.Chosen{Name: Veil(a.Branch.Name), Reason: Veil(a.Branch.Reason)}, json.RawMessage(Veil(string(a.Action))),
		json.RawMessage(Veil(string(a.stories))), json.RawMessage(Veil(string(a.joins))), json.RawMessage(Veil(string(a.Rulings))), Veil(a.Lacks), json.RawMessage(Veil(string(a.Tags))), missed, a.Commands, a.Dir, !a.Began}
	for _, o := range c.Outs {
		fd := -1
		if !o.over && !c.Exited {
			if fd, err = l.file(o.file); err != nil {
				return nil, err
			}
		}
		rest, err := l.Text(o.Lines.rest)
		if err != nil {
			return nil, err
		}
		p.Pipes, p.Rests = append(p.Pipes, fd), append(p.Rests, rest)
	}
	if c.First != nil {
		first, err := json.Marshal(c.First)
		if err != nil {
			return nil, err
		}
		p.First = json.RawMessage(Veil(string(first)))
	}
	if c.Again != nil {
		again, err := json.Marshal(c.Again)
		if err != nil {
			return nil, err
		}
		if p.Again, err = l.Text(again); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *Process) Child(f *Factory) (*Child, error) {
	c := &Child{pid: p.ID, File: p.File, Scratch: p.Scratch, Attached: p.Attached, SignIn: p.SignIn, Session: p.Session, Deadline: p.Deadline,
		Late: p.Late, Exited: p.Over, Lost: p.Lost, Status: syscall.WaitStatus(p.Status), Spent: p.Memory}
	if p.Agent == nil {
		return c, nil
	}
	c.Agent, c.Doing = *p.Agent, Activity{Heard: time.Now()}
	if p.Activity != nil {
		c.Doing = *p.Activity
	}
	if p.Said != nil {
		a := p.Said
		c.last = a.Last
		c.Answer = Answer{a.Verdict, a.Reason, a.Session, a.Refusals, a.Fault, a.Calls, a.Limited, !a.Unbegun, false, a.Until, a.Answer, a.Because, a.Ran, a.Branch, a.Action, a.Stories, a.Joins, a.Rulings, "", a.Lacks, a.Tags, a.Missed, a.Commands, a.Dir}
	}
	if c.Answer.Calls == nil {
		c.Answer.Calls = map[string]string{}
	}
	outs, rests := make([]*os.File, 2), make([][]byte, 2)
	var faults []error
	if len(p.Again) != 0 {
		again, err := Poured(p.Again)
		faults = append(faults, err, json.Unmarshal(again, &c.Again))
	}
	if len(p.First) != 0 {
		faults = append(faults, json.Unmarshal(p.First, &c.First))
	}
	for i := range min(len(p.Pipes), len(p.Rests), 2) {
		rest, err := Poured(p.Rests[i])
		outs[i], rests[i] = inherited(p.Pipes[i]), rest
		faults = append(faults, err)
	}
	faults = append(faults, c.Hears(f, outs...))
	for i, o := range c.Outs {
		o.Lines.rest = rests[i]
	}
	return c, errors.Join(faults...)
}

type Entry struct {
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
	Process *Process     `json:",omitempty"`
	Parcel  *Parcel      `json:",omitempty"`
	Since   time.Time    `json:",omitzero"`
	Most    int          `json:",omitempty"`
	Long    bool         `json:",omitempty"`
}

func (e Entry) Work() engine.Action {
	return engine.Action{Item: e.Item, Visit: e.Visit, Step: e.Step, Gate: e.Gate, Part: e.Part, Attempt: e.Attempt, Kind: e.Kind}
}

type KeptFinding struct {
	Until time.Time
	Fault string    `json:",omitempty"`
	At    time.Time `json:",omitzero"`
	Again time.Time `json:",omitzero"`
	None  bool      `json:",omitempty"`
	Late  time.Time `json:",omitzero"`
	Slow  string    `json:",omitempty"`
	Said  string    `json:",omitempty"`
}

type Handover struct {
	Form      int
	Serve     int
	Began     string
	Work      []Entry
	Results   []cloud.Lease          `json:",omitempty"`
	Expected  []cloud.Lease          `json:",omitempty"`
	Items     int                    `json:",omitempty"`
	Unread    string                 `json:",omitempty"`
	Found     map[string]KeptFinding `json:",omitempty"`
	Source    string                 `json:",omitempty"`
	Parts     []string               `json:",omitempty"`
	Passed    bool                   `json:",omitempty"`
	Concealed []int                  `json:",omitempty"`
	GitAsked  int                    `json:",omitempty"`
	GitKept   []int                  `json:",omitempty"`
}

func BeganAt(pid int) string {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func WriteSynced(path string, data []byte) error {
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

func (f *Factory) HandedOver() (r *Handover, mine bool, err error) {
	data, err := os.ReadFile(f.Runtime(HandedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	r = &Handover{}
	if err == nil {
		err = json.Unmarshal(data, r)
	}
	if err == nil && r.Form != Before && r.Form != Form {
		err = fmt.Errorf("it is of form %d, and this program reads forms %d and %d", r.Form, Before, Form)
	}
	if err != nil {
		return nil, false, err
	}
	same, _ := Group{ID: r.Serve, Began: r.Began}.ours()
	return r, r.Serve == os.Getpid() && same, nil
}

func (h *Hand) Drop() {
	if h.Child != nil {
		h.F.EndChild(h.Child)
	}
	h.Release()
}
