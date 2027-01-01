package factory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type Applying struct {
	Commit  string
	Already bool
	Notes   []string
}

type Exception struct {
	As     string
	Reason string
	Story  string
	Commit string
}

func (f *Factory) Apply(ctx context.Context, by Caller, x Exception) (Applying, error) {
	rule, source, over := f.rule()
	how := engine.Brought{As: x.As, Reason: Veil(x.Reason), Item: x.Story}
	if by.IsScript() && by.Proven {
		how.Item = by.Item
		done, err := f.Book.BroughtBy(by.Item)
		if err != nil {
			return Applying{}, err
		}
		if done != "" && x.As == "" {
			return Applying{Commit: done, Already: true}, nil
		}
	}
	commit := cmp.Or(x.Commit, f.Tree().Commit(ctx, "HEAD"))
	if commit == "" {
		return Applying{}, errors.New("the factory repository has no commit to apply")
	}
	if rule == nil {
		over = ""
		if err := f.HoldCommit(ctx, commit); err != nil {
			return Applying{}, err
		}
	} else {
		var err error
		if commit, how, err = f.chosen(ctx, rule, source, commit, how, by.Actor); err != nil {
			return Applying{}, err
		}
	}
	a := Applying{Commit: commit}
	set, notes, err := f.Load(ctx, commit)
	a.Notes = notes
	if err != nil {
		return a, err
	}
	f.Book.View(func(applied engine.Applied, _ engine.State) { a.Already = applied.Current == set.Version() })
	if a.Already && x.As == "" {
		return a, nil
	}
	if rule == nil {
		if err := f.Book.MayBring(set, how, by.Actor); err != nil {
			return a, err
		}
	}
	if x.As == engine.AsFirst && set.Applies != nil {
		if err := f.onBranch(ctx, set.Applies.Branch, commit); err != nil {
			return a, err
		}
	}
	c, err := f.ConfigAt(ctx, commit)
	if err != nil {
		return a, err
	}
	agents, err := f.AgentsAt(ctx, commit)
	if err == nil {
		err = Levels(agents)
	}
	if err != nil {
		return a, err
	}
	if others, own := f.stranded(ctx, set, c, agents, by.Item); len(others)+len(own) != 0 {
		return a, errors.New(strings.Join(append(others, own...), "\n"))
	}
	if err := f.KeepCommit(ctx, commit); err != nil {
		return a, err
	}
	_, err = f.Book.Bring(set, how, over, func(source string) (string, error) { return f.endsSettings(ctx, source, commit) }, by.Actor)
	if errors.Is(err, engine.ErrOvertaken) {
		err = NotNow{err}
	}
	return a, err
}

func (f *Factory) endsSettings(ctx context.Context, source, commit string) (why string, err error) {
	machines := func(of string) (text string, there bool, err error) {
		dir, err := f.Substrate(ctx, of)
		if err != nil {
			return "", false, err
		}
		data, err := os.ReadFile(filepath.Join(dir, MachinesFile))
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return string(data), err == nil, err
	}
	now, is, err := machines(commit)
	if err != nil {
		return "", err
	}
	before, was, unread := machines(source)
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case unread != nil:
		return fmt.Sprintf("whether commit %.12s changes %s is not known: the commit applied before it cannot be read", commit, MachinesFile), nil
	case is != was || now != before:
		return fmt.Sprintf("commit %.12s changes %s", commit, MachinesFile), nil
	}
	return "", nil
}

func (f *Factory) stranded(ctx context.Context, set *engine.Set, c Config, agents map[string]Agent, bringing string) (others, own []string) {
	source, err := f.Source()
	if err != nil {
		return nil, nil
	}
	was, unread := f.ConfigAt(ctx, source)
	had, err := f.AgentsAt(ctx, source)
	unknown := unread != nil || err != nil
	queued := func(name string) bool {
		_, ok := set.Queues[name]
		return ok
	}
	uses := map[string][]string{}
	var brought map[string]bool
	f.Book.View(func(applied engine.Applied, state engine.State) {
		brought = Brings(state, bringing)
		for _, id := range state.Order {
			it := state.Items[id]
			if it.Ended || applied.Sets[it.Version].Workflows[it.Workflow].Steps[it.Step].Park {
				continue
			}
			if uses[id] = nil; it.Trial == nil {
				uses[id] = engine.Needs(applied, state, id, brought[id], queued)
			}
		}
	})
	for _, id := range slices.Sorted(maps.Keys(uses)) {
		faults := &others
		if brought[id] {
			faults = &own
		}
		for _, name := range uses[id] {
			_, before := had[name]
			if _, ok := agents[name]; !ok && (before || unknown) {
				*faults = append(*faults, fmt.Sprintf("%s has not ended and still uses agent %s, which %s no longer holds", id, name, AgentsFile))
			}
		}
		name, err := f.Target(id)
		_, before := was.Repositories[name]
		if _, ok := c.Repositories[name]; err == nil && name != "" && !ok && (before || unknown) {
			*faults = append(*faults, fmt.Sprintf("%s has not ended and still uses repository %s, which %s no longer holds", id, name, ConfigFile))
		}
	}
	return others, own
}

func Brings(state engine.State, id string) map[string]bool {
	it := state.Items[id]
	if it == nil {
		return nil
	}
	brought := map[string]bool{id: true}
	for _, c := range it.Carries {
		if other := state.Items[c.Item]; other != nil {
			brought[c.Item] = slices.ContainsFunc(other.Revision.Paths, func(path string) bool { return strings.HasPrefix(path, Folder+"/") })
		}
	}
	return brought
}

func Strands(ctx context.Context, dir string) (notes []string, err error) {
	if dir, err = filepath.Abs(dir); err != nil {
		return nil, err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return nil, err
	}
	root := dir
	if within, err := (Tree{Dir: dir}).Line(ctx, "rev-parse", "--show-prefix"); err == nil && within == "" {
		root = mainCheckout(dir)
	}
	exports, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(exports)
	f, err := Look(ctx, root, exports)
	if errors.Is(err, ErrNothingApplied) {
		return []string{"no ledger is here, so it was not checked whether an open item still uses what this change takes away"}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	at := filepath.Join(dir, Folder)
	set, _, err := LoadIn(at)
	if err != nil {
		return nil, err
	}
	c, err := ConfigIn(at)
	if err != nil {
		return nil, err
	}
	agents, err := AgentsIn(at)
	if err != nil {
		return nil, err
	}
	f.Book.View(func(applied engine.Applied, _ engine.State) { notes = applied.StaffOf(set).Lessened() })
	taken := false
	f.Book.View(func(applied engine.Applied, _ engine.State) { taken = applied.Running.Taken })
	if taken {
		notes = append(notes, noEffect(c.written)...)
	}
	bringing := os.Getenv("SATELLE_ITEM")
	if below, ok := strings.CutPrefix(dir, f.Runtime("work")+string(filepath.Separator)); ok {
		bringing, _, _ = strings.Cut(below, string(filepath.Separator))
	}
	others, own := f.stranded(ctx, set, c, agents, bringing)
	for _, fault := range own {
		notes = append(notes, fault+"; it brings this change, and can apply it only when no later step needs that")
	}
	if len(others) != 0 {
		return notes, errors.New(strings.Join(others, "\n"))
	}
	return notes, nil
}

func (f *Factory) Load(ctx context.Context, commit string) (*engine.Set, []string, error) {
	dir, err := f.Substrate(ctx, commit)
	if err != nil {
		return nil, nil, err
	}
	set, notes, err := LoadIn(dir)
	if set != nil {
		set.Source = commit
		set.Commit = f.About(ctx, commit)
	}
	if err != nil {
		return set, notes, err
	}
	set.Own, err = f.Itself(ctx, commit)
	return set, notes, err
}

func (f *Factory) Itself(ctx context.Context, commit string) (names []string, err error) {
	c, err := f.ConfigAt(ctx, commit)
	if err != nil {
		return nil, err
	}
	root, err := os.Stat(f.Root)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		if at, err := os.Stat(c.Repositories[name].Path); err == nil && os.SameFile(root, at) {
			names = append(names, name)
		}
	}
	return names, nil
}

func (f *Factory) About(ctx context.Context, commit string) (c engine.Commit) {
	said, _ := f.Tree().Line(ctx, "show", "--no-patch", "--no-show-signature", "--format=%cI%n%s", commit)
	date, title, _ := strings.Cut(said, "\n")
	c.Title = Short(title)
	c.Date, _ = time.Parse(time.RFC3339, date)
	return c
}

func Check(root string) ([]string, error) {
	dir := filepath.Join(root, Folder)
	_, notes, err := LoadIn(dir)
	if err != nil {
		return notes, err
	}
	agents, err := AgentsIn(dir)
	if err != nil {
		return notes, err
	}
	return notes, Levels(agents)
}

func LoadIn(dir string) (*engine.Set, []string, error) {
	c, err := ConfigIn(dir)
	if err != nil {
		return nil, nil, err
	}
	agents, err := AgentsIn(dir)
	if err != nil {
		return nil, nil, err
	}
	tools, err := toolsIn(dir)
	if err != nil {
		return nil, nil, err
	}
	owns, err := OwnsIn(dir)
	if err != nil {
		return nil, nil, err
	}
	set, err := engine.Load(filepath.Join(dir, "workflows"))
	if gone := GoneIn(c, err); gone != "" {
		return nil, nil, errors.New(gone)
	}
	if errors.As(err, new(engine.UnknownKey)) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, errors.New(strings.ReplaceAll(err.Error(), dir, Folder))
	}
	set.Roles = c.Roles
	set.People = c.People
	set.Trial = c.Trial
	set.Actions = c.Actions
	set.MachinesRun, set.MachinesLeave, set.MaxStories, set.HeavyGates, set.MachineTypes = c.runs, c.leaves, c.stories, c.heavy, c.types
	own := ownRepositories(c)
	if set.Applies = c.Apply; c.Apply != nil && len(own) == 1 {
		set.Applies.Repository, set.Applies.Branch = own[0], c.Repositories[own[0]].Branch
	}
	set.Repositories = slices.Sorted(maps.Keys(c.Repositories))
	set.StandIn = c.Session.standIn(set)
	notes, err := engine.Check(set)
	if err != nil {
		return nil, notes, err
	}
	return set, slices.Concat(notes, unfilled(set, c), c.idle), missing(set, dir, c, agents, tools, owns.Owns)
}

func GoneIn(c Config, loaded error) string {
	gone := slices.Clone(c.gone)
	if errors.As(loaded, new(engine.Replaced)) {
		gone = append(gone, loaded.Error())
	}
	return strings.Join(gone, "\n")
}

func (s Session) standIn(set *engine.Set) *engine.StandIn {
	if s.YieldsAfter == nil && !set.Orchestrates() {
		return nil
	}
	in := &engine.StandIn{}
	if s.GoneAfter != nil {
		in.GoneAfter = *s.GoneAfter
	}
	if s.YieldsAfter != nil {
		in.YieldsAfter = *s.YieldsAfter
	}
	return in
}

func ownRepositories(c Config) (names []string) {
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		if filepath.Clean(c.Repositories[name].Path) == "." {
			names = append(names, name)
		}
	}
	return names
}

func (c Config) holds(names []string) bool {
	for name, roles := range c.People {
		if slices.Contains(names, name) || slices.ContainsFunc(roles, func(role string) bool { return slices.Contains(names, role) }) {
			return true
		}
	}
	return false
}

func unfilled(set *engine.Set, c Config) []string {
	var notes []string
	held := map[string]bool{"": true, engine.Orchestrator: true}
	for name, roles := range c.People {
		held[name] = true
		for _, role := range roles {
			held[role] = true
		}
	}
	usable := map[string]bool{}
	for _, r := range c.Repositories {
		for _, name := range r.Secrets {
			usable[name] = true
		}
	}
	person := func(at string, names ...string) {
		if len(names) != 0 && !slices.ContainsFunc(names, func(name string) bool { return held[name] }) {
			notes = append(notes, fmt.Sprintf("%s is for %s, and people in %s names nobody who is that", at, strings.Join(names, " or "), ConfigFile))
		}
	}
	secret := func(at string, list []string) {
		for _, name := range list {
			if !usable[name] {
				notes = append(notes, fmt.Sprintf("%s uses secret %s, and no repository in %s may use it", at, name, ConfigFile))
			}
		}
	}
	for _, flow := range slices.Sorted(maps.Keys(set.Workflows)) {
		w := set.Workflows[flow]
		in := set.From["workflow "+flow] + ": workflow " + flow
		for _, name := range slices.Sorted(maps.Keys(w.Steps)) {
			at := in + ", step " + name
			person(at, w.Steps[name].Person)
			secret(at, w.Steps[name].Secrets)
			if w.Steps[name].Park && w.Steps[name].For == "" {
				notes = append(notes, fmt.Sprintf("%s is parked and has no for: a story there is listed under Actions as waiting for a person. for can be %s, %s or %s", at, engine.ForPerson, engine.ForOrchestrator, engine.ForHold))
			}
		}
		for i, r := range w.Routes {
			if !slices.Contains(r.By, Satelle.Name) {
				person(fmt.Sprintf("%s, route %d", in, i+1), r.By...)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set.Gates)) {
		at := set.From["gate "+name] + ": gate " + name
		person(at, set.Gates[name].Person)
		secret(at, set.Gates[name].Secrets)
	}
	for _, name := range slices.Sorted(maps.Keys(set.Queues)) {
		person(set.From["queue "+name]+": queue "+name, set.Queues[name].By...)
	}
	return notes
}

func missing(set *engine.Set, dir string, c Config, agents map[string]Agent, tools map[string]Tool, owns []Owned) error {
	var faults []string
	scripts := func(at string, list ...string) {
		for _, name := range list {
			if name == "" {
				continue
			}
			info, err := os.Stat(ScriptIn(dir, name))
			switch {
			case !filepath.IsLocal(name) || err != nil || info.IsDir():
				faults = append(faults, fmt.Sprintf("%s names script %q, and scripts/ does not hold it", at, name))
			case info.Mode()&0o111 == 0:
				faults = append(faults, fmt.Sprintf("%s names script %q, which is not executable", at, name))
			}
		}
	}
	skill := func(at, name string) {
		if name != "" && (!filepath.IsLocal(name) || !Exists(skillIn(dir, name))) {
			faults = append(faults, fmt.Sprintf("%s names skill %q, and skills/ does not hold %s.md", at, name, name))
		}
	}
	agent := func(at string, list ...string) {
		for _, name := range list {
			if _, ok := agents[name]; name != "" && !ok {
				faults = append(faults, fmt.Sprintf("%s names agent %q, and %s does not hold it", at, name, AgentsFile))
			}
		}
	}
	worker := func(at, name string) {
		agent(at, name)
		for _, who := range withFallback(agents, name) {
			if agents[who].NoTools {
				faults = append(faults, fmt.Sprintf("%s: agent %s has no_tools, and only a cold reader can go without tools", at, who))
			}
		}
	}
	secret := func(at string, list ...string) {
		for _, name := range list {
			if _, ok := c.Secrets[name]; !ok {
				faults = append(faults, fmt.Sprintf("%s names secret %q, and %s does not hold it", at, name, ConfigFile))
			}
		}
	}
	repository := func(at, name string) {
		if _, ok := c.Repositories[name]; name != "" && !ok {
			faults = append(faults, fmt.Sprintf("%s names repository %q, and %s does not hold it", at, name, ConfigFile))
		}
	}
	workflow := func(at, name string) (known bool) {
		if _, known = set.Workflows[name]; !known {
			faults = append(faults, fmt.Sprintf("%s names workflow %q, and workflows/ does not hold it", at, name))
		}
		return known
	}
	steps := func(at string, of map[string][]string) {
		for _, flow := range slices.Sorted(maps.Keys(of)) {
			if !workflow(at, flow) {
				continue
			}
			for _, name := range of[flow] {
				if _, ok := set.Workflows[flow].Steps[name]; !ok {
					faults = append(faults, fmt.Sprintf("%s names step %q, and workflow %s does not hold it", at, name, flow))
				}
			}
		}
	}
	scripts(ConfigFile+": machine.check", c.Machine.Check)
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		at, n := fmt.Sprintf("%s: checks.%q", ConfigFile, name), c.Checks[name]
		scripts(at, n.Script)
		steps(at, n.Steps)
		for _, gate := range n.Gates {
			if _, ok := set.Gates[gate]; !ok {
				faults = append(faults, fmt.Sprintf("%s names gate %q, and the factory does not hold it", at, gate))
			}
		}
		for _, where := range n.Repositories {
			repository(at, where)
		}
	}
	if c.Pool != nil {
		scripts(ConfigFile+": pool.command", c.Pool.Command)
		secret(ConfigFile+": pool.secret", c.Pool.Secret)
		if set.CanRun == nil || set.CanRun.Workflows == nil {
			faults = append(faults, ConfigFile+": pool needs can_run.roles, which says what the machines of each role do")
		}
	}
	for i, o := range owns {
		at := fmt.Sprintf("%s: entry %d", OwnsFile, i+1)
		for _, name := range o.Repositories {
			repository(at, name)
		}
		steps(at, o.Steps)
	}
	if set.Offers != nil {
		for _, word := range slices.Sorted(maps.Keys(set.Offers.Scripts)) {
			scripts(set.From["table offers"]+": offers.scripts."+word, set.Offers.Scripts[word])
		}
	}
	if c.Apply != nil {
		if own := ownRepositories(c); len(own) != 1 {
			faults = append(faults, fmt.Sprintf("%s: apply needs exactly one repository whose path is \".\", which is the factory itself, and there are %d", ConfigFile, len(own)))
		}
		if !c.holds(c.Apply.By) {
			faults = append(faults, fmt.Sprintf("%s: apply.by is %s, and people names nobody who is that", ConfigFile, strings.Join(c.Apply.By, " or ")))
		}
	}
	if c.Trial != nil {
		secret(ConfigFile+": trial", c.Trial.Secrets...)
	}
	if c.Actions != nil {
		for _, kind := range engine.CallKinds {
			if by := c.Actions.Of(kind); by != nil {
				at := ConfigFile + ": actions." + kind
				skill(at, by.Skill)
				agent(at, by.Agent)
			}
		}
	}
	skill(ConfigFile+": session", c.Session.Skill)
	if words, _ := SkillText(dir, c.Session.Skill); utf8.RuneCountInString(words) > sessionWords {
		faults = append(faults, fmt.Sprintf("%s: session names skill %q, which has %d characters, and %d are the most", ConfigFile, c.Session.Skill, utf8.RuneCountInString(words), sessionWords))
	}
	if r := set.Requests; r != nil && r.Talk != nil {
		at := set.From["table requests"] + ": requests.talk"
		skill(at, r.Talk.Skill)
		worker(at, r.Talk.Agent)
	}
	for i, r := range set.Rules.Rule {
		repository(fmt.Sprintf("%s: workflows, rule %d", set.From["table workflows"], i+1), r.Repository)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Secrets)) {
		at := fmt.Sprintf("%s: secrets.%s", ConfigFile, name)
		if c.Secrets[name].Command == "" {
			faults = append(faults, at+" has no command that reads it")
		}
		scripts(at, c.Secrets[name].Command)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Factories)) {
		at, other := fmt.Sprintf("%s: factories.%s", ConfigFile, name), c.Factories[name]
		if other.Address == "" {
			faults = append(faults, at+" has no address, which is that of its server")
		} else if _, err := cloud.Origin(other.Address); err != nil {
			faults = append(faults, fmt.Sprintf("%s.address is %q: %v", at, other.Address, err))
		}
		if other.Secret == "" {
			faults = append(faults, at+" has no secret, which is the one that holds the key it gave this factory")
		} else {
			secret(at, other.Secret)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		secret(fmt.Sprintf("%s: repositories.%s", ConfigFile, name), c.Repositories[name].Secrets...)
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		at := ToolsFile + ": tools." + name
		secret(at+".secrets", tools[name].Secrets...)
		for _, where := range tools[name].Repositories {
			repository(at+".repositories", where)
		}
		for _, flow := range tools[name].Workflows {
			workflow(at+".workflows", flow)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if a := agents[name]; a.NoTools {
			at := fmt.Sprintf("%s: agents.%s has no_tools, and ", AgentsFile, name)
			if Adapters[a.Program].toolless == nil {
				faults = append(faults, at+keepsTools(a.Program))
			}
			if a.Fallback != "" && !agents[a.Fallback].NoTools {
				faults = append(faults, at+"its fallback "+a.Fallback+" has not")
			}
		}
		for _, variable := range agents[name].SignIn {
			if _, ok := c.Secrets[variable]; ok {
				faults = append(faults, fmt.Sprintf("%s: agents.%s.sign_in names %s, which is a secret of %s, and no agent gets one", AgentsFile, name, variable, ConfigFile))
			}
		}
	}
	for _, flow := range slices.Sorted(maps.Keys(set.Workflows)) {
		for i, r := range set.Workflows[flow].Routes {
			repository(fmt.Sprintf("%s: workflow %s, route %d, when", set.From["workflow "+flow], flow, i+1), r.When.Repository)
		}
		steps := set.Workflows[flow].Steps
		for _, name := range slices.Sorted(maps.Keys(steps)) {
			s := steps[name]
			at := fmt.Sprintf("workflow %s, step %s", flow, name)
			scripts(at, append(slices.Clone(s.Commands), s.Command)...)
			called := map[string]string{}
			for _, script := range s.Commands {
				as := CalledAs(script)
				if other := called[as]; other != "" && filepath.Clean(other) != filepath.Clean(script) {
					faults = append(faults, fmt.Sprintf("%s names scripts %q and %q, and an agent would call both %s", at, other, script, as))
				}
				called[as] = script
			}
			secret(set.From["workflow "+flow]+": "+at, s.Secrets...)
			repository(set.From["workflow "+flow]+": "+at+", when", s.When.Repository)
			skill(at, s.Skill)
			worker(at, s.Agent)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set.Gates)) {
		g := set.Gates[name]
		at := "gate " + name
		scripts(at, g.Command, g.Ask, g.Answer)
		secret(set.From[at]+": "+at, g.Secrets...)
		repository(set.From[at]+": "+at+", when", g.When.Repository)
		skill(at, g.Review)
		agent(at, g.Agents...)
		for _, name := range g.Agents {
			for _, who := range withFallback(agents, name) {
				if program := agents[who].Program; g.NoTools && Adapters[program].toolless == nil {
					faults = append(faults, fmt.Sprintf("%s: it has no_tools, and %s, which agent %s runs on", at, keepsTools(program), who))
				}
			}
		}
	}
	if len(faults) != 0 {
		return errors.New(strings.Join(faults, "\n"))
	}
	return nil
}

func withFallback(agents map[string]Agent, name string) (list []string) {
	for _, who := range []string{name, agents[name].Fallback} {
		if _, ok := agents[who]; ok {
			list = append(list, who)
		}
	}
	return list
}

func keepsTools(program string) string {
	return "Satelle cannot take all tools away from " + program
}

func ScriptIn(dir, name string) string { return filepath.Join(dir, "scripts", name) }

func skillIn(dir, name string) string { return filepath.Join(dir, "skills", name+".md") }
