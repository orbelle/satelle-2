package factory

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	Folder       = ".satelle"
	ConfigFile   = "satelle.toml"
	MachinesFile = engine.MachinesFile
	RemotesFile  = "remotes.toml"
	AgentsFile   = "agents.toml"
	graced       = time.Minute
	stoodStill   = 5 * time.Minute
	worksOn      = 5 * time.Minute
	PushesOn     = 30 * time.Minute
)

type Config struct {
	Name         string
	Machine      Machine
	Checks       map[string]NamedCheck
	Parallel     *engine.Parallel
	Repositories map[string]Repository
	Roles        map[string][]string
	People       map[string][]string
	Secrets      map[string]Secret
	Factories    map[string]Other
	Trial        *engine.Trials
	Actions      *engine.Actions
	Remotes      any
	Apply        *engine.Applies
	Permits      map[string]string
	Session      Session
	Machines     map[string]string
	Pool         *Pool
	From         *Origin

	Source  string                 `toml:"-"`
	written []engine.RunningChange `toml:"-"`

	runs    map[string][]string                   `toml:"-"`
	leaves  map[string]map[string]engine.Duration `toml:"-"`
	stories map[string]int                        `toml:"-"`
	heavy   map[string]int                        `toml:"-"`
	types   map[string]string                     `toml:"-"`
	memory  map[string]int64                      `toml:"-"`
	idle    []string                              `toml:"-"`
	gone    []string                              `toml:"-"`
}

type Other struct{ Address, Secret string }

type Session struct {
	Skill     string
	GoneAfter *engine.Duration `toml:"gone_after"`

	YieldsAfter *engine.Duration `toml:"yields_after"`
}

type Named struct {
	Alias      *string
	Dynamic    any
	CanRun     []string `toml:"can_run"`
	Leaves     any      `toml:"leaves"`
	MaxStories any      `toml:"max_stories"`
	HeavyGates any      `toml:"heavy_gates"`
	Type       any      `toml:"machine_type"`
	RunMemory  any      `toml:"run_memory"`
}

type Machine struct {
	Items      any
	Pressure   any
	Load       any
	ChangeWait engine.Duration `toml:"change_wait"`

	FollowPrime bool `toml:"follow_prime"`

	PrimeGrace *engine.Duration `toml:"prime_grace"`
	WorkGrace  *engine.Duration `toml:"work_grace"`
	PushWait   *engine.Duration `toml:"push_wait"`
	QuietAfter *engine.Duration `toml:"quiet_after"`
	RoomAfter  *engine.Duration `toml:"room_after"`

	StandstillAfter *engine.Duration `toml:"standstill_after"`

	SessionsKept *engine.Duration `toml:"sessions_kept"`

	Most    int    `toml:"-"`
	Dynamic bool   `toml:"-"`
	Type    string `toml:"-"`
	Limits  Limits `toml:"-"`
	Memory  int64  `toml:"-"`

	Check     string
	CheckTime engine.Duration `toml:"check_time"`
}

func (m Machine) Grace() time.Duration {
	if m.PrimeGrace == nil {
		return graced
	}
	return time.Duration(*m.PrimeGrace)
}

func (m Machine) WorkGraceTime() time.Duration {
	if m.WorkGrace == nil {
		return worksOn
	}
	return time.Duration(*m.WorkGrace)
}

func (m Machine) PushWaits() time.Duration {
	if m.PushWait == nil {
		return PushesOn
	}
	return max(time.Duration(*m.PushWait), Stubborn)
}

func (m Machine) QuietFor() time.Duration {
	if m.QuietAfter == nil {
		return quiet
	}
	return time.Duration(*m.QuietAfter)
}

func (m Machine) StandstillFor() time.Duration {
	if m.StandstillAfter == nil {
		return stoodStill
	}
	return time.Duration(*m.StandstillAfter)
}

func (m Machine) SessionsKeptFor() time.Duration {
	if m.SessionsKept == nil {
		return keptFor
	}
	return time.Duration(*m.SessionsKept)
}

type Limits struct {
	CPU      float64
	Memory   float64
	Pressure Pressure
	Down     engine.Duration
	Up       engine.Duration

	Swap float64 `toml:"-"`
	Disk float64 `toml:"-"`
	Load float64 `toml:"-"`
}

type Pressure struct {
	CPU    float64
	Memory float64
	IO     float64
}

type Repository struct {
	Path    string
	Branch  string
	URL     string
	Secrets []string
	home    string `toml:"-"`
}

func (r Repository) Preferred() string { return cmp.Or(r.home, r.Branch) }

type Secret struct {
	Command string
}

func (r Repository) Tree() Tree { return Tree{Dir: r.Path, Ceiling: filepath.Dir(r.Path)} }

type Agent struct {
	Program  string
	Model    string
	Effort   string
	Family   string
	Fallback string
	Limit    engine.Duration
	Again    engine.Duration
	Check    engine.Duration
	AtOnce   int      `toml:"at_once"`
	SignIn   []string `toml:"sign_in"`
	NoTools  bool     `toml:"no_tools"`
}

type Factory struct {
	Root       string
	scratch    string
	Exports    string
	Book       *engine.Book
	Store      *Store
	Reads      *snapshot
	StartState startState
	Making     sync.Mutex
	targets    sync.Map
	gitSaid    gitSaid
	Git        *gitKeeper
	configs    readings[Config]
	staffed    readings[map[string]Agent]
	tooled     readings[map[string]Tool]
	Live       map[string]int
	Quick      map[string][]engine.Action
	Syncing    sync.Mutex
	Role       role
	Checks     map[string]int
	SaidAt     atomic.Pointer[Told]
	Asides     asides
	Pending    pendings

	Ends     atomic.Bool
	Stops    atomic.Bool
	Share    Share
	Hearing  NoticeLine
	Able     Able
	Crowd    crowd
	Still    Standstill
	Hiring   hiring
	Supplied supplied
	fits     Fits
	Program  program
	Gauge    Gauge
	Overruns overruns
	Waits    sync.Map
	Tried    sync.Map

	questions sync.Map
	Restarts  atomic.Uint64

	AroundWork time.Duration
	Scripts    scripts

	Got     sync.Map
	Absent  sync.Map
	stood   map[string]*stood
	Lent    *Lent
	folded  engine.Running
	Say     func(string)
	notices func(string)
	moved   sync.Map

	Begun     Begun
	trusting  sync.Mutex
	untrusted map[string]string
	Gathering gathering
}

var ErrNothingApplied = errors.New("nothing is applied yet: commit " + Folder + " and run apply")

type NotInFactory struct{ Dir string }

func (n NotInFactory) Error() string {
	return fmt.Sprintf("%s is not in a factory: no folder above it holds %s", n.Dir, filepath.Join(Folder, ConfigFile))
}

func Find(dir string) (string, error) {
	if root := os.Getenv("SATELLE_FACTORY"); root != "" {
		return filepath.EvalSymlinks(root)
	}
	at, err := checkoutOf(dir)
	if err != nil {
		return "", err
	}
	return mainCheckout(at), nil
}

func checkoutOf(dir string) (string, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	for at := dir; ; at = filepath.Dir(at) {
		if Exists(filepath.Join(at, Folder, ConfigFile)) {
			return at, nil
		}
		if at == filepath.Dir(at) {
			return "", NotInFactory{dir}
		}
	}
}

func (f *Factory) Base() *Factory { return f }

func mainCheckout(root string) string {
	common, err := Tree{Dir: root}.Line(context.Background(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return root
	}
	main, err := filepath.EvalSymlinks(filepath.Dir(common))
	if err != nil || !Exists(filepath.Join(main, Folder, ConfigFile)) {
		return root
	}
	return main
}

func Look(ctx context.Context, root, exports string) (*Factory, error) {
	f := &Factory{Root: root, Exports: exports, Live: map[string]int{}, Quick: map[string][]engine.Action{}, Checks: map[string]int{}}
	path := f.Runtime("ledger.db")
	if !Exists(path) {
		return nil, ErrNothingApplied
	}
	store, err := OpenStoreAs(path, "ro")
	if err != nil {
		return nil, err
	}
	return f.Opened(store, readsInTurn(ctx))
}

func readsAll(f *Factory, host string) (err error) {
	f.Book, err = engine.Open(f.Store, host, time.Now)
	return err
}

func Open(root string) (*Factory, error) {
	return open(root, func(f *Factory, host string) error {
		defer f.goesAhead()()
		return readsAll(f, host)
	})
}

func OpenInTurn(ctx context.Context, root string) (*Factory, error) {
	return open(root, readsInTurn(ctx))
}

func NewFactory(root string) *Factory {
	return &Factory{Root: root, Live: map[string]int{}, Quick: map[string][]engine.Action{}, Checks: map[string]int{}, Share: Share{Tasks: map[int64]*Task{}}, Hearing: NoticeLine{Woken: make(chan struct{}, 1)}, Able: Able{Found: map[string]Found{}}}
}

func open(root string, read func(f *Factory, host string) error) (*Factory, error) {
	f := NewFactory(root)
	if err := errors.Join(os.MkdirAll(f.Runtime(), 0o700), os.Chmod(f.Runtime(), 0o700)); err != nil {
		return nil, err
	}
	store, err := OpenStore(f.Runtime("ledger.db"))
	if err != nil {
		return nil, err
	}
	return f.Opened(store, read)
}

func (f *Factory) Opened(store *Store, read func(f *Factory, host string) error) (_ *Factory, err error) {
	f.Store = store
	f.Say = func(string) {}
	host, _ := os.Hostname()
	defer func() {
		if err != nil {
			f.StartState.LetGo(false)
		}
	}()
	if err = read(f, host); err != nil {
		f.Store.Close()
		return nil, err
	}
	if f.Begun, f.Role.Started, err = f.started(); err != nil {
		f.Store.Close()
		return nil, err
	}
	return f, nil
}

func (f *Factory) Runtime(parts ...string) string {
	return filepath.Join(append([]string{cmp.Or(f.scratch, filepath.Join(f.Root, Folder, "runtime"))}, parts...)...)
}

func (f *Factory) Tree() Tree { return Tree{Dir: f.Root} }

func (f *Factory) Source() (string, error) {
	applied, err := f.Book.Applied()
	if err != nil {
		return "", err
	}
	return sourceOf(applied)
}

func sourceOf(applied engine.Applied) (string, error) {
	if set := applied.Sets[applied.Current]; set != nil && set.Source != "" {
		return set.Source, nil
	}
	return "", ErrNothingApplied
}

func (f *Factory) Substrate(ctx context.Context, commit string) (string, error) {
	to := f.Runtime("commits", commit)
	if Exists(to) {
		return to, nil
	}
	f.Making.Lock()
	defer f.Making.Unlock()
	if f.Exports != "" {
		to = filepath.Join(f.Exports, commit)
	}
	if Exists(to) {
		return to, nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	part, err := os.MkdirTemp(filepath.Dir(to), "part-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(part)
	whole := filepath.Join(part, "whole")
	if err := f.Tree().Export(ctx, commit+":"+Folder, whole); err != nil {
		return "", err
	}
	if err := os.Rename(whole, to); err != nil && !Exists(to) {
		return "", err
	}
	return to, nil
}

func (f *Factory) Config(ctx context.Context) (Config, error) {
	source, err := f.Source()
	if err != nil {
		return Config{}, err
	}
	return f.ConfigAt(ctx, source)
}

func (f *Factory) ConfigAt(ctx context.Context, commit string) (Config, error) {
	dir, err := f.Substrate(ctx, commit)
	if err != nil {
		return Config{}, err
	}
	c, err := f.configs.read(dir, filesIn, ConfigFile, MachinesFile)
	c.Repositories, c.Secrets = maps.Clone(c.Repositories), maps.Clone(c.Secrets)
	if err == nil {
		c, err = c.with(f.InForce(c), f.FullName(), f.SaidBy(cloud.Host{This: true}))
	}
	c.Source = commit
	for name, r := range c.Repositories {
		if !filepath.IsAbs(r.Path) {
			r.Path = filepath.Join(f.Root, r.Path)
		}
		c.Repositories[name] = r
	}
	for name, s := range c.Secrets {
		s.Command = ScriptIn(dir, s.Command)
		c.Secrets[name] = s
		Conceal(os.Getenv(name))
	}
	return c, err
}

type parsed[T any] struct {
	stamps string
	value  T
}

type readings[T any] struct{ of sync.Map }

func (r *readings[T]) read(dir string, in func(string) (T, error), files ...string) (T, error) {
	stamps := ""
	for _, name := range files {
		s, err := stampOf(filepath.Join(dir, name))
		if err != nil {
			return in(dir)
		}
		stamps += fmt.Sprintln(s)
	}
	if last, ok := r.of.Load(dir); ok && last.(parsed[T]).stamps == stamps {
		return last.(parsed[T]).value, nil
	}
	value, err := in(dir)
	if err == nil {
		r.of.Store(dir, parsed[T]{stamps, value})
	}
	return value, err
}

func ConfigIn(dir string) (Config, error) {
	c, err := filesIn(dir)
	if err != nil {
		return c, err
	}
	if c, err = c.with(runningOf(c.written), "", said{}); err != nil {
		return c, fmt.Errorf("%s: %w", ConfigFile, err)
	}
	return c, nil
}

func filesIn(dir string) (Config, error) {
	var c Config
	if err := Decode(filepath.Join(dir, ConfigFile), &c); err != nil {
		return c, err
	}
	switch {
	case c.Name == "":
		return c, fmt.Errorf("%s: name is missing", ConfigFile)
	case c.Parallel != nil && c.Parallel.Limit < 0:
		return c, fmt.Errorf("%s: parallel.limit is %d, and it is %s", ConfigFile, c.Parallel.Limit, engine.RunningCount.Says)
	}
	if c.Machine.CheckTime < 0 || c.Machine.CheckTime != 0 && c.Machine.Check == "" && len(c.Checks) == 0 {
		return c, fmt.Errorf("%s: machine.check_time is %s: it is how long the script of machine.check and of each named check may take, so it is more than nothing and stands beside that key or a table of checks", ConfigFile, c.Machine.CheckTime)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		if err := c.Checks[name].fault(name); err != nil {
			return c, fmt.Errorf("%s: checks.%q%w", ConfigFile, name, err)
		}
	}
	if q := c.Machine.QuietAfter; q != nil && *q == 0 {
		return c, fmt.Errorf("%s: machine.quiet_after is 0: it is how long nothing comes before the screen says so", ConfigFile)
	}
	if r := c.Machine.RoomAfter; r != nil && *r == 0 {
		return c, fmt.Errorf("%s: machine.room_after is 0: it is how long work finds no place before the page Active says so", ConfigFile)
	}
	if s := c.Machine.StandstillAfter; s != nil && *s == 0 {
		return c, fmt.Errorf("%s: machine.standstill_after is 0: it is how long nothing starts before an action says so and the lead moves", ConfigFile)
	}
	if p := c.Pool; p != nil && (p.Command == "" || p.Secret == "" || p.Idle == 0 || p.Time != nil && *p.Time == 0) {
		return c, fmt.Errorf("%s: pool needs command, secret and idle, and both idle and time are above 0", ConfigFile)
	}
	if k := c.Machine.SessionsKept; k != nil && time.Duration(*k) < leastKept {
		return c, fmt.Errorf("%s: machine.sessions_kept is %s, and it is at least 1h: it is counted from the start of a session", ConfigFile, k)
	}
	if g := c.Session.GoneAfter; g != nil && time.Duration(*g) < leastGone {
		return c, fmt.Errorf("%s: session.gone_after is %s, and it is at least 1m: machines tell each other every few seconds when a session was heard", ConfigFile, g)
	}
	if y := c.Session.YieldsAfter; y != nil && *y == 0 {
		return c, fmt.Errorf("%s: session.yields_after is 0: it is how long what waits for the orchestrator is left to a session that is there", ConfigFile)
	}
	if p := c.Parallel; p != nil {
		whole := *p
		whole.Limit = max(1, p.Limit)
		if fault := Assume(&whole); fault != "" {
			return c, fmt.Errorf("%s: %s", ConfigFile, fault)
		}
	}
	if c.From != nil {
		if err := c.From.fault(); err != nil {
			return c, fmt.Errorf("%s: from: %w", ConfigFile, err)
		}
	}
	for name, r := range c.Repositories {
		if r.Path == "" || r.Branch == "" {
			return c, fmt.Errorf("%s: repositories.%s needs both path and branch", ConfigFile, name)
		}
		if err := Plain("the repository", r.URL); err != nil {
			return c, fmt.Errorf("%s: repositories.%s.url: %w", ConfigFile, name, err)
		}
	}
	for _, k := range []struct {
		name  string
		value any
		use   string
	}{{"machine.items", c.Machine.Items, engine.RunningMax}, {"machine.load", c.Machine.Load, engine.RunningType}, {"machine.pressure", c.Machine.Pressure, engine.RunningType}} {
		if k.value != nil {
			c.unheeded(ConfigFile, k.name, k.use)
		}
	}
	const replaced = " has no effect: a pool of machines is named in the table pool. Take it out, with the scripts and secrets that only it names"
	if Exists(filepath.Join(dir, RemotesFile)) {
		c.idle = append(c.idle, RemotesFile+replaced)
	}
	if c.Remotes != nil {
		c.idle = append(c.idle, ConfigFile+": remotes"+replaced)
	}
	if err := wrongPermits(c.Permits); err != nil {
		return c, fmt.Errorf("%s: %w", ConfigFile, err)
	}
	if err := c.name(dir); err != nil {
		return c, err
	}
	var err error
	c.written, err = writtenIn(dir)
	return c, err
}

func bothHave(table, file string) error {
	return fmt.Errorf("%s has the table %s, and %s is there too: keep %s, and take the table out of %s", ConfigFile, table, file, file, ConfigFile)
}

func (c *Config) name(dir string) error {
	path := filepath.Join(dir, MachinesFile)
	if !Exists(path) {
		return wrongNames(ConfigFile, c.Machines)
	}
	if len(c.Machines) != 0 {
		return bothHave("machines", MachinesFile)
	}
	var file struct {
		MaxStories any `toml:"max_stories"`
		HeavyGates any `toml:"heavy_gates"`
		Type       any `toml:"machine_type"`
		RunMemory  any `toml:"run_memory"`
		Machines   map[string]struct {
			Named
			Labels    any
			LabelWait any `toml:"label_wait"`
		}
	}
	if err := Decode(path, &file); err != nil {
		return err
	}
	c.Machines, c.runs, c.leaves, c.stories, c.types = map[string]string{}, map[string][]string{}, map[string]map[string]engine.Duration{}, map[string]int{}, map[string]string{}
	c.memory, c.heavy = map[string]int64{}, map[string]int{}
	if err := errors.Join(numberIn(c.stories, engine.RunningStories, "", engine.RunningMax, file.MaxStories), numberIn(c.heavy, engine.RunningCount, "", engine.RunningHeavy, file.HeavyGates), c.isOf("", engine.RunningType, file.Type), c.limitsMemory("", MemoryKey, file.RunMemory)); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(file.Machines)) {
		m := file.Machines[name]
		of := "machines." + name + "."
		if err := errors.Join(numberIn(c.stories, engine.RunningStories, name, of+engine.RunningMax, m.MaxStories), numberIn(c.heavy, engine.RunningCount, name, of+engine.RunningHeavy, m.HeavyGates), c.isOf(name, of+engine.RunningType, m.Type), c.limitsMemory(name, of+MemoryKey, m.RunMemory), c.leavesFor(name, of+"leaves", m.Leaves)); err != nil {
			return err
		}
		if m.Dynamic != nil {
			c.unheeded(MachinesFile, of+"dynamic", engine.RunningMax)
		}
		for _, key := range []struct {
			name  string
			value any
		}{{"labels", m.Labels}, {"label_wait", m.LabelWait}} {
			if key.value != nil {
				c.gone = append(c.gone, MachinesFile+": "+engine.Gone(of+key.name))
			}
		}
		if m.CanRun != nil && len(m.CanRun) == 0 {
			return fmt.Errorf("%s: %scan_run is empty, and it names no role: leave it out for a machine that can run every role", MachinesFile, of)
		}
		if len(m.CanRun) != 0 {
			c.runs[name] = m.CanRun
			if slices.Contains(m.CanRun, staff.Orchestrator) {
				c.idle = append(c.idle, fmt.Sprintf("%s: %scan_run: %s", MachinesFile, of, staff.LeadNow))
			}
		}
		if m.Alias != nil {
			c.Machines[name] = *m.Alias
		}
	}
	return wrongNames(MachinesFile, c.Machines)
}

func numberIn(into map[string]int, kind engine.RunningKind, machine, key string, value any) error {
	if value == nil {
		return nil
	}
	n, whole := value.(int64)
	if _, ok := kind.Plain(fmt.Sprint(n)); !whole || !ok {
		return fmt.Errorf("%s: %s is %v, and it is %s", MachinesFile, key, value, kind.Says)
	}
	into[machine] = int(n)
	return nil
}

func (c *Config) isOf(machine, key string, value any) error {
	if value == nil {
		return nil
	}
	text, is := value.(string)
	of, known := engine.MachineType(text)
	if !is || !known {
		return fmt.Errorf("%s: %s is %#v, and it is server, balanced, off or an empty text", MachinesFile, key, value)
	}
	if text == engine.Dedicated {
		of = text
		c.idle = append(c.idle, fmt.Sprintf("%s: %s says %s, which is now called %s: write %s once every machine and the server run a release that knows it", MachinesFile, key, text, engine.Server, engine.Server))
	}
	c.types[machine] = of
	return nil
}

func (c *Config) limitsMemory(machine, key string, value any) error {
	if value == nil {
		return nil
	}
	n, err := memoryOf(value)
	if err != nil {
		return fmt.Errorf("%s: %s is %w", MachinesFile, key, err)
	}
	c.memory[machine] = n
	return nil
}

func (c *Config) leavesFor(machine, key string, value any) error {
	if value == nil {
		return nil
	}
	table, is := value.(map[string]any)
	if !is {
		return fmt.Errorf("%s: %s is not a table that gives each workflow a time, as in { release = \"20m\" }", MachinesFile, key)
	}
	if len(table) == 0 {
		return fmt.Errorf("%s: %s is empty, and it names no workflow: leave it out for a machine that leaves none", MachinesFile, key)
	}
	leaves := map[string]engine.Duration{}
	for _, workflow := range slices.Sorted(maps.Keys(table)) {
		var long engine.Duration
		text, _ := table[workflow].(string)
		if err := long.UnmarshalText([]byte(text)); err != nil || long == 0 {
			return fmt.Errorf("%s: %s.%s needs a time above 0, such as 20m", MachinesFile, key, workflow)
		}
		leaves[workflow] = long
	}
	c.leaves[machine] = leaves
	return nil
}

func (c *Config) unheeded(file, key, use string) {
	c.idle = append(c.idle, fmt.Sprintf("%s: %s has no effect: take it out, and use %s in %s or with satelle setting", file, key, use, MachinesFile))
}

func wrongNames(file string, machines map[string]string) error {
	given := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(machines)) {
		short := machines[name]
		if short == "" || strings.ContainsFunc(short, func(r rune) bool { return r == '@' || unicode.IsSpace(r) }) {
			return fmt.Errorf("%s: machines.%s is %q: a short name is one word without @", file, name, short)
		}
		if other, twice := given[short]; twice {
			return fmt.Errorf("%s: machines.%s and machines.%s have the same short name %q", file, other, name, short)
		}
		given[short] = name
	}
	return nil
}

func (f *Factory) AgentsAt(ctx context.Context, commit string) (map[string]Agent, error) {
	dir, err := f.Substrate(ctx, commit)
	if err != nil {
		return nil, err
	}
	agents, err := f.staffed.read(dir, AgentsIn, AgentsFile)
	agents = maps.Clone(agents)
	for _, a := range agents {
		for _, name := range a.SignIn {
			if value := os.Getenv(name); len(value) >= secretLength {
				Conceal(value)
			}
		}
	}
	return agents, err
}

func AgentsIn(dir string) (map[string]Agent, error) {
	var file struct{ Agents map[string]Agent }
	path := filepath.Join(dir, AgentsFile)
	if !Exists(path) {
		return nil, nil
	}
	if err := Decode(path, &file); err != nil {
		return nil, err
	}
	for name, a := range file.Agents {
		if Adapters[a.Program].Args == nil {
			return nil, fmt.Errorf("%s: agents.%s.program is %q, which Satelle has no adapter for", AgentsFile, name, a.Program)
		}
		if a.Model == "" || a.Family == "" || a.Limit == 0 {
			return nil, fmt.Errorf("%s: agents.%s needs a model, the family of that model, and the limit of one session", AgentsFile, name)
		}
		_, level := a.named()
		a.Effort = cmp.Or(level, a.Effort, usual)
		file.Agents[name] = a
		if a.Fallback == "" {
			continue
		}
		other, ok := file.Agents[a.Fallback]
		switch {
		case a.Fallback == name:
			return nil, fmt.Errorf("%s: agents.%s.fallback names the agent itself", AgentsFile, name)
		case !ok:
			return nil, fmt.Errorf("%s: agents.%s.fallback names agent %q, which is not there", AgentsFile, name, a.Fallback)
		case other.Fallback != "":
			return nil, fmt.Errorf("%s: agents.%s.fallback names agent %s, which has a fallback itself", AgentsFile, name, a.Fallback)
		}
	}
	return file.Agents, nil
}

func Decode(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	err = toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(into)
	var strict *toml.StrictMissingError
	if errors.As(err, &strict) {
		return engine.UnknownKey(fmt.Sprintf("%s: unknown key %s", name, strings.Join(strict.Errors[0].Key(), ".")))
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func Username() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return cmp.Or(u.Username, u.Uid), nil
}

func (f *Factory) Item(id string) (engine.Item, error) {
	it, found, err := f.Book.Item(id)
	if err == nil && !found {
		err = fmt.Errorf("there is no item %s", id)
	}
	return it, err
}

func WriteFile(path, text string) error { return os.WriteFile(path, []byte(text), 0o600) }

func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
