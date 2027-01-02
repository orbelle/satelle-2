package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type Runner interface {
	Run(ctx context.Context, a Action) Report
}

type Revisions interface {
	Revision(ctx context.Context, item string) (Revision, error)
}

const (
	cannotExit  = 75
	reasonLines = 40
	reasonBytes = 4000
	moveEnv     = "SATELLE_MOVE_"
	outFile     = "out"
	backFile    = "back"
	alongFile   = "along"
	answerFile  = "answer"
	actionFile  = "action"
	wordingFile = "wording"
	lacksFile   = "lacks"
)

type Waits string

func (w Waits) Error() string { return string(w) }

type Commands struct {
	Scripts func(source string) string
	Work    func(item string) string
	Args    []string
	Base    []string
	Env     []string
	Through []string
	End     syscall.Signal
	Hide    func(string) string
	Whole   bool
}

func (c Commands) Run(ctx context.Context, a Action) Report {
	scratch, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		return Report{Verdict: Cannot, Reason: err.Error()}
	}
	defer os.RemoveAll(scratch)
	cmd, out, err := c.Command(ctx, a, scratch)
	if err != nil {
		return Report{Verdict: Cannot, Reason: err.Error()}
	}
	defer out.Close()
	err = cmd.Run()
	if cmd.ProcessState == nil {
		return Report{Verdict: Cannot, Reason: err.Error()}
	}
	return c.Read(a, scratch, cmd.ProcessState.ExitCode(), err)
}

func (c Commands) hide(text string) string {
	if c.Hide == nil {
		return text
	}
	return c.Hide(text)
}

func (c Commands) Command(ctx context.Context, a Action, scratch string) (*exec.Cmd, *os.File, error) {
	out, err := os.Create(filepath.Join(scratch, outFile))
	if err != nil {
		return nil, nil, err
	}
	var carries []string
	for _, item := range a.Carries {
		carries = append(carries, item.Item)
	}
	argv := append(append(slices.Clone(c.Through), filepath.Join(c.Scripts(a.Source), a.Command)), c.Args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = c.Work(a.Item)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, cmp.Or(c.End, syscall.SIGKILL)) }
	base := c.Base
	if base == nil {
		base = os.Environ()
	}
	inherited := slices.DeleteFunc(slices.Clone(base), func(e string) bool { return strings.HasPrefix(e, moveEnv) })
	cmd.Env = append(append(inherited, c.Env...), "SATELLE_ITEM="+a.Item, "SATELLE_WORKFLOW="+a.Workflow, "SATELLE_VERSION="+a.Version,
		"SATELLE_STEP="+a.Step, "SATELLE_GATE="+a.Gate, fmt.Sprintf("SATELLE_ATTEMPT=%d", a.Attempt), "SATELLE_REVISION="+a.Revision.ID,
		"SATELLE_CARRIES="+strings.Join(carries, " "), "SATELLE_SEND_BACK="+filepath.Join(scratch, backFile))
	if a.Gate == "" {
		cmd.Env = append(cmd.Env, "SATELLE_ACTION="+filepath.Join(scratch, actionFile), "SATELLE_WORDING="+filepath.Join(scratch, wordingFile),
			"SATELLE_TAKE_ALONG="+filepath.Join(scratch, alongFile))
	}
	if a.Kind != KindCheck {
		cmd.Env = append(cmd.Env, "SATELLE_LACKS="+filepath.Join(scratch, lacksFile))
	}
	if l := a.Look; l != nil {
		cmd.Env = append(cmd.Env, "SATELLE_ANSWER="+filepath.Join(scratch, answerFile), "SATELLE_CODE="+a.Code,
			"SATELLE_FINISHED="+strings.Join(l.Finished, " "), "SATELLE_BESIDE="+strings.Join(l.Beside, " "), "SATELLE_DEPENDENTS="+strings.Join(l.Dependents, " "))
	}
	if len(a.Words) != 0 {
		cmd.Env = append(cmd.Env, "SATELLE_ANSWER="+filepath.Join(scratch, answerFile))
	}
	if b := a.Backlog; b != nil {
		var holds []string
		for _, id := range slices.Sorted(maps.Keys(b.HoldsBack)) {
			holds = append(holds, fmt.Sprintf("%s=%d", id, b.HoldsBack[id]))
		}
		cmd.Env = append(cmd.Env, "SATELLE_ANSWER="+filepath.Join(scratch, answerFile), "SATELLE_READY="+strings.Join(b.Ready, " "),
			"SATELLE_DEPENDENT="+strings.Join(b.Dependent, " "), "SATELLE_ON_HOLD="+strings.Join(b.OnHold, " "), "SATELLE_STOPPED="+strings.Join(b.Stopped, " "),
			"SATELLE_FINISHED="+strings.Join(b.Finished, " "), "SATELLE_HOLDS_BACK="+strings.Join(holds, " "))
	}
	if r := a.Request; r != nil {
		cmd.Env = append(cmd.Env, moveEnv+"BY="+c.hide(r.By), moveEnv+"TO="+r.To, moveEnv+"REASON="+c.hide(r.Reason))
	}
	return cmd, out, nil
}

func (c Commands) Read(a Action, scratch string, code int, err error) Report {
	output, _ := os.ReadFile(filepath.Join(scratch, outFile))
	text := c.hide(string(output))
	lines := strings.Split(strings.TrimSpace(strings.ToValidUTF8(text, "?")), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	r := Report{Verdict: Failed, Reason: tail(lines)}
	switch code {
	case 0:
		r.Verdict = Passed
		if !c.Whole {
			r.Reason = last
		}
	case cannotExit:
		r.Verdict = Cannot
	}
	if err != nil {
		last = cmp.Or(last, a.Command+": "+err.Error())
		r.Reason = cmp.Or(r.Reason, last)
	}
	if code == cannotExit && a.Kind != KindCheck {
		data, err := os.ReadFile(filepath.Join(scratch, lacksFile))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Report{Verdict: Cannot, Reason: err.Error()}
		}
		r.Lacks = strings.TrimSpace(c.hide(string(data)))
	}
	if (a.Look != nil || a.Backlog != nil || len(a.Words) != 0) && code == 0 {
		data, err := os.ReadFile(filepath.Join(scratch, answerFile))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Report{Verdict: Cannot, Reason: err.Error()}
		}
		word, because, _ := strings.Cut(c.hide(string(data)), "\n")
		r.Answer, r.Because = strings.TrimSpace(word), strings.Fields(because)
	}
	if a.Schedule != "" && code == 0 && r.Answer != FoundNothing {
		r.Reason = tail(lines)
	}
	if a.Gate == "" && code == 0 {
		data, err := os.ReadFile(filepath.Join(scratch, wordingFile))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Report{Verdict: Cannot, Reason: err.Error()}
		}
		if title, text, _ := strings.Cut(strings.TrimSpace(c.hide(string(data))), "\n"); title != "" {
			r.Wording = &Wording{strings.TrimSpace(title), strings.TrimSpace(text)}
		}
		data, err = os.ReadFile(filepath.Join(scratch, actionFile))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Report{Verdict: Cannot, Reason: err.Error()}
		}
		if text := c.hide(string(data)); strings.TrimSpace(text) != "" {
			call, err := ReadCall([]byte(text))
			if err != nil {
				return Report{Verdict: Failed, Reason: err.Error()}
			}
			return Report{Call: call, Reason: last, Wording: r.Wording}
		}
	}
	if err := c.names(filepath.Join(scratch, backFile), last, func(item, reason string) { r.Back = append(r.Back, Back{item, reason}) }); err != nil {
		return Report{Verdict: Cannot, Reason: err.Error()}
	}
	if a.Gate == "" {
		if err := c.names(filepath.Join(scratch, alongFile), last, func(item, reason string) { r.Along = append(r.Along, Along{Item: item, Reason: reason}) }); err != nil {
			return Report{Verdict: Cannot, Reason: err.Error()}
		}
	}
	return r
}

func (c Commands) names(file, last string, each func(item, reason string)) error {
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for text := range strings.Lines(c.hide(string(data))) {
		if item, reason, _ := strings.Cut(strings.TrimSpace(text), " "); item != "" {
			each(item, cmp.Or(reason, last))
		}
	}
	return nil
}

func (l *Loop) now(ctx context.Context, item string, r Report) (Revision, error) {
	if r.Now != nil {
		return *r.Now, nil
	}
	return l.Revisions.Revision(ctx, item)
}

func tail(lines []string) string {
	text := strings.Join(lines[max(0, len(lines)-reasonLines):], "\n")
	for len(text) > reasonBytes {
		_, rest, more := strings.Cut(text, "\n")
		if !more {
			return strings.ToValidUTF8(text[len(text)-reasonBytes:], "")
		}
		text = rest
	}
	return text
}

func (a Action) result(r Report) Result {
	return Result{Item: a.Item, Visit: a.Visit, Gate: a.Gate, Part: a.Part, Attempt: a.Attempt, Revision: a.Revision.ID, Report: r}
}

func (a Action) Answer(v Verdict, reason string) Result {
	return a.result(Report{Verdict: v, Reason: reason})
}

type Loop struct {
	Book      *Book
	By        Actor
	Worker    string
	Runners   map[Kind]Runner
	Revisions Revisions
	NewID     func() (string, error)
	Every     time.Duration
	May       func() bool
	Ends      func() bool
	Take      func(Action) (worker string, full []string)
	Starts    func(a Action, worker string, begin func() (bool, error)) (bool, error)
	Goes      func(Action) bool
	Leave     func([]Action) bool
	Passes    func(Action, Report) bool
	Keeps     func(id string) bool
	Tell      func(string)
	Author    func(Action) (Author, error)
	At        func(a Action, worker string, who Author) (Author, error)
	Code      func(Action) (string, error)
	Shows     func(context.Context, Action) string
	Had       func(Action) (r *Report, start Action, waits bool)
	Machines  func() (serving, kept []string, known bool)
	Runs      func(schedule, machine string) bool
	Names     func(worker string) string
	Tags      func(worker string) []string
	Overdue   func(a Action, worker string) bool
	Overstays func(Action) string
	Hears     func()
	Tells     func(worker string) bool
	Presence  func() Presence
	Seeks     time.Duration
	looked    map[string]time.Time
	sought    time.Time
}

type job struct {
	action Action
	report Report
	cancel context.CancelFunc
}

type session struct {
	*Loop
	running map[string]job
	checked map[string]bool
	unread  map[string]bool
	done    chan job
}

func (l *Loop) Run(ctx context.Context) error {
	for {
		if err := l.Settle(ctx); err != nil {
			return err
		}
		if l.ends() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(l.Every):
		}
	}
}

func (l *Loop) Settle(ctx context.Context) error {
	if l.Every <= 0 {
		return errors.New("the loop is not told how often to look again")
	}
	for _, id := range l.live(func(it *Item) bool { return it.held(l.Worker) }) {
		if !l.may() {
			return ctx.Err()
		}
		if err := l.told(l.Book.LapseBut(id, l.Worker, "the worker stopped before it was finished", l.By, l.Goes)); err != nil {
			return err
		}
	}
	if l.looked == nil {
		l.looked = map[string]time.Time{}
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &session{l, map[string]job{}, map[string]bool{}, map[string]bool{}, make(chan job)}
	defer func() {
		cancel()
		for range s.running {
			<-s.done
		}
	}()
	if l.Goes != nil {
		for _, a := range l.Book.Begun(l.Goes) {
			if a.Worker != "" {
				s.start(ctx, a)
			}
		}
	}
	again := time.NewTicker(l.Every)
	defer again.Stop()
	for {
		if err := s.observe(ctx); err != nil {
			return err
		}
		changed, err := s.round(ctx)
		if err != nil {
			return err
		}
		if changed {
			continue
		}
		if len(s.running) == 0 {
			return ctx.Err()
		}
		if s.leaves() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d := <-s.done:
			if err := s.finish(ctx, d); err != nil {
				return err
			}
		case <-again.C:
			for _, j := range s.running {
				if j.action.Kind != KindCheck {
					clear(s.checked)
				}
			}
		}
	}
}

func (l *Loop) told(err error) error {
	var r Refusal
	if errors.As(err, &r) {
		if l.Tell != nil {
			l.Tell(r.Error())
		}
		return nil
	}
	return err
}

func (l *Loop) live(want func(*Item) bool) (ids []string) {
	l.Book.View(func(_ Applied, state State) {
		ids = slices.DeleteFunc(slices.Clone(state.Live), func(id string) bool { return !want(state.Items[id]) })
	})
	return ids
}

func (l *Loop) is(id string, so func(*Item) bool) (is bool) {
	l.Book.View(func(_ Applied, state State) {
		it := state.Items[id]
		is = it != nil && so(it)
	})
	return is
}

func (l *Loop) may() bool { return l.May == nil || l.May() }

func (l *Loop) ends() bool { return l.Ends != nil && l.Ends() }

func (s *session) leaves() bool {
	if !s.ends() || s.Leave == nil {
		return false
	}
	var runs []Action
	for _, j := range s.running {
		runs = append(runs, j.action)
	}
	return s.Leave(runs)
}

func (s *session) observe(ctx context.Context) error {
	if !s.may() {
		return nil
	}
	for _, id := range s.live(func(it *Item) bool {
		_, working := it.Open[""]
		return !working && !it.Process && !it.waitsForSecond()
	}) {
		unmoved := s.mark(id)
		r, err := s.Revisions.Revision(ctx, id)
		delete(s.unread, id)
		if err != nil {
			s.unread[id] = true
			err = refuse("the revision of %s cannot be read: %v", id, err)
		} else if !s.is(id, func(it *Item) bool { return it.Revision.equal(s.Book.f.applied.keptOf(it, r)) }) {
			var comes bool
			if comes, err = s.comes(id); err == nil && !comes {
				err = s.Book.revise(id, r, s.By, unmoved)
			}
		}
		if err := s.told(err); err != nil {
			return err
		}
	}
	return nil
}

func (l *Loop) mark(id string) (unmoved func(*Item) bool) {
	var revision Revision
	var repository string
	var tries int
	l.Book.View(func(_ Applied, state State) {
		revision = state.Items[id].Revision
		repository = state.Items[id].Repository
		tries = state.Items[id].Tries[""]
	})
	return func(it *Item) bool {
		return it.Revision.equal(revision) && it.Repository == repository && it.Tries[""] == tries
	}
}

func (s *session) round(ctx context.Context) (bool, error) {
	ends := s.ends()
	changed, err := false, error(nil)
	if !ends {
		if changed, err = s.schedules(); err != nil {
			return changed, err
		}
	}
	s.hears()
	due, err := s.Book.Due()
	if err != nil {
		return changed, err
	}
	if s.may() {
		if err := s.told(s.Book.rests(due, s.By)); err != nil {
			return changed, err
		}
	}
	var works []Action
	for _, a := range due {
		if took, waits, err := s.had(ctx, a); err != nil {
			return changed, err
		} else if took || waits {
			changed = changed || took
			continue
		}
		switch {
		case a.Kind == KindWait || a.Kind == KindOffer || a.Kind == KindEarly:
			continue
		case a.Works() && a.Revision.ID == "" && !s.unread[a.Item]:
			continue
		case a.Works():
			idle, err := s.idles(a, ends)
			if err != nil {
				return changed, err
			}
			if changed = changed || idle; !idle {
				works = append(works, a)
			}
			continue
		case !s.may():
			continue
		case ends && (a.begins() || a.Kind == KindTask || a.Kind == KindCheck):
			continue
		case a.Kind == KindCheck:
			if _, busy := s.running[a.id()]; !busy && !s.checked[a.id()] && !s.early(a) {
				s.checked[a.id()] = true
				s.start(ctx, a)
			}
			continue
		case a.Kind == KindTask:
			if a.Item, err = s.NewID(); err != nil {
				return changed, err
			}
		}
		began, err := s.begin(ctx, a, s.Worker, Author{Agent: a.Agent})
		if err != nil {
			return changed, err
		}
		changed = changed || began
	}
	if !changed && !ends {
		if changed, err = s.places(ctx, works); err != nil {
			return changed, err
		}
	}
	for _, r := range s.running {
		if there, err := s.supersede(r.action); err != nil {
			return changed, err
		} else if there {
			changed = true
		}
		if ended, err := s.overstays(r.action); err != nil {
			return changed, err
		} else if ended {
			changed = true
		}
		if !s.current(r.action) {
			r.cancel()
		}
	}
	return changed, nil
}

func (s *session) idles(a Action, ends bool) (bool, error) {
	if !a.orchestrates || a.Gate != "" || a.Schedule == "" || s.Presence == nil || ends || !s.may() {
		return false, nil
	}
	ended, err := s.Book.endsIdle(a, s.Presence(), s.By)
	return ended, s.told(err)
}

func (s *session) comes(id string) (bool, error) {
	if s.Had == nil {
		return false, nil
	}
	due, err := s.Book.Due()
	return slices.ContainsFunc(due, func(a Action) bool {
		if a.Item != id || a.Revision.ID == "" || !a.Works() {
			return false
		}
		r, _, waits := s.Had(a)
		return r != nil || waits
	}), err
}

func (s *session) had(ctx context.Context, a Action) (took, waits bool, err error) {
	if s.Had == nil || !a.Works() && a.Kind != KindCheck || !s.may() {
		return false, false, nil
	}
	r, start, waits := s.Had(a)
	if r == nil {
		return false, waits, nil
	}
	if a.Works() {
		author := Author{Session: start.Session, Family: start.Family, Agent: start.Agent, Model: start.Model, For: start.For, Reason: start.Reason, Code: start.Code, Machine: s.name(start.Worker), MachineTags: start.MachineTags, Tells: start.Tells}
		if err := s.Book.begins(a, s.By, start.Worker, author, true); err != nil {
			return false, true, s.told(err)
		}
	}
	err = s.count(ctx, a, *r)
	if err == nil && r.Left {
		err = s.passed(a)
	}
	return true, false, err
}

func (s *session) passed(a Action) error {
	return s.told(s.Book.Note(OpLeft, a.Item, Action{Cause: CauseTurn, Reason: "its place went to another factory that held none on that machine"}, s.By))
}

func (s *session) supersede(a Action) (bool, error) {
	if s.Had == nil || !a.Works() || !s.may() || !s.current(a) {
		return false, nil
	}
	r, start, _ := s.Had(a)
	if r == nil {
		return false, nil
	}
	return true, s.told(s.Book.lose(a, "the result of "+start.Worker+" for it is there", s.By))
}

func (s *session) overstays(a Action) (bool, error) {
	if s.Overstays == nil || !s.may() {
		return false, nil
	}
	why := s.Overstays(a)
	if why == "" {
		return false, nil
	}
	err := s.Book.Finish(a.result(Report{Verdict: Cannot, Reason: why, Overran: true}), s.By)
	return err == nil, s.told(err)
}

func (s *session) places(ctx context.Context, works []Action) (changed bool, err error) {
	blocked := map[string]bool{}
	var behind []string
	for _, a := range works {
		if !s.may() {
			continue
		}
		author := Author{Agent: a.Agent}
		if (a.Kind == KindAgent || a.Kind == KindCold) && s.Author != nil {
			who, err := s.Author(a)
			var waits Waits
			switch {
			case err == nil:
				author = who
			case errors.As(err, &waits):
				blocked[a.Item] = true
				if s.waiting(a) {
					continue
				}
				if err := s.told(s.Book.await(a, waits.Error(), s.By)); err != nil {
					return changed, err
				}
				continue
			case a.Kind == KindAgent:
				if err := s.told(refuse("the work of %s at %s is not started: %v", a.Item, a.Step, err)); err != nil {
					return changed, err
				}
				continue
			}
		}
		worker := s.Worker
		if s.Take != nil {
			taken := a
			taken.Agent = cmp.Or(author.Agent, a.Agent)
			who, full := s.Take(taken)
			behind = append(behind, full...)
			if who == "" || !a.NoPlace && slices.Contains(behind, who) && !s.holds(a.Item, who) && !s.keeps(a.Item) {
				continue
			}
			worker = who
		}
		if (a.Kind == KindAgent || a.Kind == KindCold) && s.At != nil {
			if author, err = s.At(a, worker, author); err != nil {
				if err := s.told(refuse("the work of %s at %s is not started: %v", a.Item, a.Step, err)); err != nil {
					return changed, err
				}
				continue
			}
		}
		if a.Look != nil && s.Code != nil {
			if author.Code, err = s.Code(a); err != nil {
				if err := s.told(refuse("the look at %s is not started: %v", a.Item, err)); err != nil {
					return changed, err
				}
				continue
			}
		}
		tried := false
		begin := func() (bool, error) {
			tried = true
			return s.begin(ctx, a, worker, author)
		}
		starts := s.Starts
		if starts == nil {
			starts = func(_ Action, _ string, begin func() (bool, error)) (bool, error) { return begin() }
		}
		began, err := starts(a, worker, begin)
		if err != nil {
			return changed, err
		}
		if !tried {
			behind = append(behind, worker)
		}
		changed = changed || began
	}
	for _, id := range s.live(func(it *Item) bool { return len(it.Waiting) != 0 && !blocked[it.ID] }) {
		if !s.may() {
			break
		}
		if err := s.told(s.Book.resume(id, s.By)); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

func (s *session) holds(id, worker string) bool {
	return s.is(id, func(it *Item) bool {
		for _, open := range it.Open {
			if worker != "" && open.Worker == worker && !open.NoPlace {
				return true
			}
		}
		return false
	})
}

func (l *Loop) name(worker string) string {
	if l.Names == nil {
		return ""
	}
	return l.Names(worker)
}

func (l *Loop) keeps(id string) bool { return l.Keeps != nil && l.Keeps(id) }

func (s *session) begin(ctx context.Context, a Action, worker string, author Author) (bool, error) {
	if a.Last != nil && s.Shows != nil {
		author.Shows = s.Shows(ctx, a)
	}
	author.Machine = s.name(worker)
	if a.Works() && s.Tags != nil {
		author.MachineTags = s.Tags(worker)
	}
	author.Overdue = a.Works() && s.Overdue != nil && s.Overdue(a, worker)
	author.Tells = a.Works() && s.Tells != nil && s.Tells(worker)
	if err := s.Book.begin(a, s.By, worker, author); err != nil {
		return false, s.told(err)
	}
	a.Session = author.Session
	a.Family = author.Family
	a.Code = author.Code
	a.Agent = cmp.Or(author.Agent, a.Agent)
	if a.Works() {
		a.Worker = worker
		for _, begun := range s.Book.Begun(func(b Action) bool { return b.id() == a.id() }) {
			a.seq = begun.seq
		}
		s.start(ctx, a)
	}
	return true, nil
}

func (s *session) early(a Action) bool {
	last, ok := s.looked[a.id()]
	return ok && s.Book.now().Before(last.Add(time.Duration(a.Every)))
}

func (a Action) id() string {
	return fmt.Sprintf("%s %s %d %s", a.Item, key(a.Gate, a.Part), a.Attempt, a.Kind)
}

func (s *session) waiting(a Action) bool {
	return s.is(a.Item, func(it *Item) bool { return it.Waiting[key(a.Gate, a.Part)] })
}

func (s *session) current(a Action) bool {
	return s.is(a.Item, func(it *Item) bool {
		open, ok := it.Open[key(a.Gate, a.Part)]
		return ok && it.Visit == a.Visit && open.Attempt == a.Attempt
	})
}

func (s *session) start(ctx context.Context, a Action) {
	ctx, cancel := context.WithCancel(ctx)
	j := job{a, Report{Verdict: Cannot, Reason: fmt.Sprintf("nothing here can run the %s", a.Kind)}, cancel}
	s.running[a.id()] = j
	go func() {
		if r := s.Runners[a.Kind]; r != nil {
			j.report = r.Run(ctx, a)
		}
		s.done <- j
	}()
}

func (s *session) finish(ctx context.Context, d job) error {
	a := d.action
	defer d.cancel()
	delete(s.running, a.id())
	if a.Kind == KindCheck && a.Every != 0 && d.report.Lost == "" {
		s.looked[a.id()] = s.Book.now()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	left := d.report.Left
	if s.Passes != nil {
		left = s.Passes(a, d.report)
	}
	s.hears()
	if d.report.Limit == nil && s.Book.RanOver(a) {
		if !left {
			return nil
		}
		return s.passed(a)
	}
	if err := s.records(ctx, a, d.report); err != nil || !left {
		return err
	}
	return s.passed(a)
}

func (l *Loop) hears() {
	if l.Hears != nil {
		l.Hears()
	}
}

func (s *session) records(ctx context.Context, a Action, report Report) error {
	if report.Limit != nil {
		return s.limited(ctx, a, report)
	}
	if !s.current(a) {
		return s.told(refuse("the result of attempt %d for %s came too late to count", a.Attempt, a.Item))
	}
	if a.Kind == KindCheck && report.Verdict == Cannot && !report.Barred {
		return nil
	}
	if report.Lost != "" {
		if a.Kind != KindCheck {
			a.Lacks = report.Lacks
		}
		return s.told(s.Book.lose(a, report.Lost, s.By))
	}
	return s.count(ctx, a, report)
}

func (s *session) count(ctx context.Context, a Action, report Report) error {
	unmoved := s.mark(a.Item)
	now, err := s.now(ctx, a.Item, report)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		report.Verdict, report.Call, report.Criteria, report.Unread, report.Overran, report.Unstarted = Cannot, nil, nil, false, false, false
		report.Reason = "the revision cannot be read: " + err.Error()
	}
	r := a.result(report)
	if err == nil && a.Gate == "" {
		r.After = &now
	}
	if err == nil && a.Gate != "" && now.ID != a.Revision.ID {
		err = s.Book.revise(a.Item, now, s.By, unmoved)
	} else {
		err = s.Book.Finish(r, s.By)
	}
	var refused Refusal
	if errors.As(err, &refused) && s.current(a) {
		err = s.Book.Finish(a.Answer(Cannot, refused.Error()), s.By)
	}
	return s.told(err)
}

func (s *session) limited(ctx context.Context, a Action, report Report) error {
	report.Limit.Agent = a.Agent
	r := a.result(report)
	if a.Gate == "" && s.current(a) {
		now, err := s.now(ctx, a.Item, report)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			r.After = &now
		}
	}
	return s.told(s.Book.limited(r, s.By))
}

func (a Action) Brief() Action {
	return Action{Kind: a.Kind, Workflow: a.Workflow, Version: a.Version, Step: a.Step, Visit: a.Visit, Revision: a.Revision, Reason: a.Reason, Gate: a.Gate, Part: a.Part,
		Attempt: a.Attempt, Agent: a.Agent, Model: a.Model, For: a.For, Worker: a.Worker, MachineTags: a.MachineTags, Tells: a.Tells, Session: a.Session, Family: a.Family, Carries: a.Carries, Code: a.Code, Backlog: a.Backlog}
}
