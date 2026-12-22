package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var satelle = engine.Actor{Name: ledger.KindSatelle, Kind: ledger.KindSatelle}

type runner func(context.Context, engine.Action) (engine.Report, error)

func (f *Factory) runner(do runner) engine.Runner { return counted{f, do} }

type counted struct {
	f  *Factory
	do runner
}

func (c counted) Run(ctx context.Context, a engine.Action) engine.Report {
	c.f.count(a.Item, 1)
	defer c.f.count(a.Item, -1)
	turn, _ := c.f.turns.LoadOrStore(a.Item, &sync.RWMutex{})
	if a.Kind == engine.KindAgent {
		turn.(*sync.RWMutex).Lock()
		defer turn.(*sync.RWMutex).Unlock()
	} else {
		turn.(*sync.RWMutex).RLock()
		defer turn.(*sync.RWMutex).RUnlock()
	}
	var err error
	if a.Revision.ID == "" {
		a.Revision, err = c.f.Revision(ctx, a.Item)
	}
	var r engine.Report
	if err == nil {
		r, err = c.do(ctx, a)
	}
	if err != nil {
		return engine.Report{Verdict: engine.Cannot, Reason: err.Error()}
	}
	return r
}

func (f *Factory) count(id string, by int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.live[id] += by
	if f.live[id] == 0 {
		delete(f.live, id)
	}
}

func (f *Factory) working(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live[id] != 0
}

type setting struct {
	place
	item      engine.Item
	substrate string
	env       []string
}

func (f *Factory) setting(ctx context.Context, a engine.Action) (setting, error) {
	s := setting{}
	var err error
	if s.item, err = f.item(a.Item); err != nil {
		return s, err
	}
	if s.place, err = f.made(ctx, a.Item); err != nil {
		return s, err
	}
	if s.substrate, err = f.substrate(ctx, a.Source); err != nil {
		return s, err
	}
	story := f.runtime("stories", a.Item+".txt")
	if err := os.MkdirAll(filepath.Dir(story), 0o755); err != nil {
		return s, err
	}
	if err := os.WriteFile(story, []byte(s.item.Text), 0o644); err != nil {
		return s, err
	}
	program, err := os.Executable()
	if err != nil {
		return s, err
	}
	var carried []string
	for _, c := range a.Carries {
		carried = append(carried, c.Revision.ID)
	}
	s.env = []string{
		"GIT_CEILING_DIRECTORIES=" + s.ceiling,
		"SATELLE=" + program,
		"SATELLE_FACTORY=" + f.Root,
		"SATELLE_ITEM=" + a.Item,
		"SATELLE_TITLE=" + s.item.Title,
		"SATELLE_STORY=" + story,
		"SATELLE_CATEGORY=" + s.item.Category,
		"SATELLE_TAGS=" + strings.Join(s.item.Tags, " "),
		"SATELLE_CARRIED_REVISIONS=" + strings.Join(carried, " "),
	}
	if s.hasCommits() {
		s.env = append(s.env, "SATELLE_REPOSITORY="+s.repository.Path, "SATELLE_BASE="+s.repository.Branch, "SATELLE_BRANCH="+s.branch())
	}
	return s, nil
}

func (f *Factory) command(ctx context.Context, a engine.Action) (engine.Report, error) {
	s, err := f.setting(ctx, a)
	if err != nil {
		return engine.Report{}, err
	}
	if _, err := os.Stat(scriptIn(s.substrate, a.Command)); err != nil {
		return engine.Report{}, err
	}
	file, through, err := f.registered(ofScript)
	if err != nil {
		return engine.Report{}, err
	}
	defer end(file)
	c := engine.Commands{Env: s.env, Through: through, Work: f.workDir,
		Scripts: func(string) string { return filepath.Dir(scriptIn(s.substrate, a.Command)) }}
	a.Command = filepath.Base(a.Command)
	return c.Run(ctx, a), nil
}

func (f *Factory) session(ctx context.Context, a engine.Action) (setting, Agent, session, error) {
	made := session{id: newUUID()}
	s, err := f.setting(ctx, a)
	if err != nil {
		return s, Agent{}, made, err
	}
	source, err := f.source()
	if err != nil {
		return s, Agent{}, made, err
	}
	agents, err := f.agentsAt(ctx, source)
	if err != nil {
		return s, Agent{}, made, err
	}
	agent, ok := agents[a.Agent]
	if !ok {
		return s, agent, made, fmt.Errorf("the applied %s holds no agent %s", agentsFile, a.Agent)
	}
	skill, err := skillText(s.substrate, a.Skill)
	if err != nil {
		return s, agent, made, err
	}
	events, err := f.store.Read(0)
	if err != nil {
		return s, agent, made, err
	}
	said, err := evidence(events, a.Item, a.Evidence)
	if err != nil {
		return s, agent, made, err
	}
	made.dir = s.dir
	made.writes = a.Writes
	for _, name := range a.Commands {
		made.commands = append(made.commands, scriptIn(s.substrate, name))
	}
	var carries []string
	for _, c := range a.Carries {
		carries = append(carries, c.Item+" at "+c.Revision.ID)
	}
	facts := []fact{
		{"item", a.Item},
		{"category", s.item.Category},
		{"tags", strings.Join(s.item.Tags, ", ")},
		{"workflow", a.Workflow},
		{"step", a.Step},
		{"gate", a.Gate},
		{"attempt", strconv.Itoa(a.Attempt)},
		{"revision", a.Revision.ID},
		{"changed files", strings.Join(s.item.Revision.Paths, ", ")},
		{"files that may be written", strings.Join(a.Writes, ", ")},
		{"commands that may be run", strings.Join(made.commands, ", ")},
		{"items carried", strings.Join(carries, ", ")},
	}
	if a.Kind == engine.KindCold {
		if facts, err = f.clean(ctx, a, s, &made, facts); err != nil {
			return s, agent, made, err
		}
	}
	made.prompt = prompt(skill, s.item, said, facts)
	return s, agent, made, nil
}

func (f *Factory) clean(ctx context.Context, a engine.Action, s setting, made *session, facts []fact) ([]fact, error) {
	made.dir = filepath.Join(f.sessionDir(made.id), "checkout")
	if err := s.export(ctx, a.Revision.ID, made.dir); err != nil {
		return nil, err
	}
	if !s.hasCommits() {
		return facts, nil
	}
	diff, err := s.diff(ctx, s.base(), a.Revision.ID)
	if err != nil {
		return nil, err
	}
	made.facts = filepath.Join(f.sessionDir(made.id), "change")
	if err := os.MkdirAll(made.facts, 0o755); err != nil {
		return nil, err
	}
	file := filepath.Join(made.facts, "change.diff")
	return append(facts, fact{"the change", file}), os.WriteFile(file, []byte(diff), 0o644)
}

func (f *Factory) cold(ctx context.Context, a engine.Action) (engine.Report, error) {
	s, agent, made, err := f.session(ctx, a)
	defer os.RemoveAll(filepath.Join(f.sessionDir(made.id), "checkout"))
	if err != nil {
		return engine.Report{}, err
	}
	return f.ask(ctx, agent, made, s.env), nil
}

func (f *Factory) perform(ctx context.Context, a engine.Action) (engine.Report, error) {
	s, agent, made, err := f.session(ctx, a)
	if err != nil {
		return engine.Report{}, err
	}
	start := s.start(a.Visit)
	if err := s.begin(ctx, start, a.Revision.ID); err != nil {
		return engine.Report{}, err
	}
	r := f.ask(ctx, agent, made, s.env)
	outside, err := s.keep(context.WithoutCancel(ctx), start, a.Writes, strings.TrimSpace(s.item.Title+"\n\n"+a.Item+" at "+a.Step)+"\n")
	if err != nil {
		return r, fmt.Errorf("the work of session %s could not be kept: %w", r.Session, err)
	}
	if len(outside) != 0 {
		slices.Sort(outside)
		wrote := "the agent wrote outside what the step lets it write, and that was undone: " + strings.Join(outside, ", ")
		if r.Verdict == engine.Passed {
			r.Verdict = engine.Failed
			r.Reason = wrote
		} else {
			r.Reason += "; " + wrote
		}
	}
	return r, nil
}
