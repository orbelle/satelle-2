package host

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
	folder       = ".satelle"
	configFile   = "satelle.toml"
	machinesFile = engine.MachinesFile
	remotesFile  = "remotes.toml"
	agentsFile   = "agents.toml"
	graced       = time.Minute
	stoodStill   = 5 * time.Minute
	worksOn      = 5 * time.Minute
	pushesOn     = 30 * time.Minute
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

	source  string                 `toml:"-"`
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

func (m Machine) grace() time.Duration {
	if m.PrimeGrace == nil {
		return graced
	}
	return time.Duration(*m.PrimeGrace)
}

func (m Machine) workGrace() time.Duration {
	if m.WorkGrace == nil {
		return worksOn
	}
	return time.Duration(*m.WorkGrace)
}

func (m Machine) pushWait() time.Duration {
	if m.PushWait == nil {
		return pushesOn
	}
	return max(time.Duration(*m.PushWait), stubborn)
}

func (m Machine) quietAfter() time.Duration {
	if m.QuietAfter == nil {
		return quiet
	}
	return time.Duration(*m.QuietAfter)
}

func (m Machine) standstillAfter() time.Duration {
	if m.StandstillAfter == nil {
		return stoodStill
	}
	return time.Duration(*m.StandstillAfter)
}

func (m Machine) sessionsKept() time.Duration {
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

func (r Repository) preferred() string { return cmp.Or(r.home, r.Branch) }

type Secret struct {
	Command string
}

func (r Repository) tree() tree { return tree{dir: r.Path, ceiling: filepath.Dir(r.Path)} }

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
	Root    string
	Version string
	Carry   Carries
	scratch string
	exports string
	Book    *engine.Book
	store   *Store
	reads   *snapshot
	start   startState
	pull    *pull
	stock   atomic.Pointer[stock]
	stale   time.Duration
	logs    []*Store
	making  sync.Mutex
	seen    sync.Map
	targets sync.Map
	turns   sync.Map
	gitSaid gitSaid
	git     *gitKeeper
	configs readings[Config]
	staffed readings[map[string]Agent]
	tooled  readings[map[string]Tool]
	mu      sync.Mutex
	live    map[string]int
	quick   map[string][]engine.Action
	syncing sync.Mutex
	role    role
	tenure  tenure
	checks  map[string]int
	kept    sync.Mutex
	told    told
	saidAt  atomic.Pointer[told]
	talks   talks
	asides  asides
	abroad  otherAsks
	pending pendings

	ends     atomic.Bool
	stops    atomic.Bool
	share    share
	hearing  noticeLine
	able     able
	crowd    crowd
	still    standstill
	hiring   hiring
	supplied supplied
	fits     fits
	program  program
	gauge    gauge
	overruns overruns
	runners  map[engine.Kind]engine.Runner
	waits    sync.Map
	gaveBack sync.Map
	gone     sync.Map
	tried    sync.Map
	reasons  reasons
	troubles troubles

	questions sync.Map
	restarts  atomic.Uint64

	endedTrials, endedHanded endings

	overTrials []string
	overHanded map[string]bool

	handedPrime bool
	entryWait   time.Duration
	aroundWork  time.Duration
	scripts     scripts

	at       sync.Map
	stays    sync.Map
	pushed   sync.Map
	got      sync.Map
	absent   sync.Map
	unpushed sync.Map
	paused   sync.Map
	unread   sync.Map
	dropped  sync.Map
	swept    time.Time
	compared time.Time
	stood    map[string]*stood
	lent     *lent
	seats    map[string]bool
	called   bool
	folded   engine.Running
	took     bool
	tell     func(string)
	notices  func(string)
	moved    sync.Map
	fetching sync.Map

	begun     begun
	trusting  sync.Mutex
	untrusted map[string]string
	gathering gathering
}

var errNothingApplied = errors.New("nothing is applied yet: commit " + folder + " and run apply")

type NotInFactory struct{ Dir string }

func (n NotInFactory) Error() string {
	return fmt.Sprintf("%s is not in a factory: no folder above it holds %s", n.Dir, filepath.Join(folder, configFile))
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
		if exists(filepath.Join(at, folder, configFile)) {
			return at, nil
		}
		if at == filepath.Dir(at) {
			return "", NotInFactory{dir}
		}
	}
}

func mainCheckout(root string) string {
	common, err := tree{dir: root}.line(context.Background(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return root
	}
	main, err := filepath.EvalSymlinks(filepath.Dir(common))
	if err != nil || !exists(filepath.Join(main, folder, configFile)) {
		return root
	}
	return main
}

func Look(ctx context.Context, root, exports string) (*Factory, error) {
	f := &Factory{Root: root, exports: exports, live: map[string]int{}, quick: map[string][]engine.Action{}, checks: map[string]int{}}
	path := f.runtime("ledger.db")
	if !exists(path) {
		return nil, cmp.Or(f.lacksLedger(), errNothingApplied)
	}
	store, err := openStore(path, "ro")
	if err != nil {
		return nil, err
	}
	return f.opened(store, onlyWhole(readsInTurn(ctx)))
}

func readsAll(f *Factory, host string) (err error) {
	f.Book, err = engine.Open(f.store, host, time.Now)
	return err
}

func Open(root string) (*Factory, error) {
	return open(root, readsAhead)
}

func OpenToJoin(root string) (*Factory, error) {
	return newFactory(root).storesIn(func(f *Factory, host string) error {
		err := f.lacksPart()
		if errors.As(err, new(NotWhole)) {
			return f.opensStock(host)
		}
		if err != nil {
			return err
		}
		return readsAhead(f, host)
	})
}

func readsAhead(f *Factory, host string) error {
	defer f.goesAhead()()
	return readsAll(f, host)
}

func OpenInTurn(ctx context.Context, root string) (*Factory, error) {
	return open(root, readsInTurn(ctx))
}

func newFactory(root string) *Factory {
	return &Factory{Root: root, stale: lively, live: map[string]int{}, quick: map[string][]engine.Action{}, checks: map[string]int{}, share: share{tasks: map[int64]*task{}}, hearing: noticeLine{woken: make(chan struct{}, 1)}, able: able{found: map[string]finding{}}}
}

func open(root string, read func(f *Factory, host string) error) (*Factory, error) {
	f := newFactory(root)
	if !exists(f.runtime("ledger.db")) {
		if err := f.lacksLedger(); err != nil {
			return nil, err
		}
	}
	return f.storesIn(onlyWhole(read))
}

func (f *Factory) storesIn(read func(f *Factory, host string) error) (*Factory, error) {
	if err := errors.Join(os.MkdirAll(f.runtime(), 0o700), os.Chmod(f.runtime(), 0o700)); err != nil {
		return nil, err
	}
	store, err := OpenStore(f.runtime("ledger.db"))
	if err != nil {
		return nil, err
	}
	return f.opened(store, read)
}

func (f *Factory) opened(store *Store, read func(f *Factory, host string) error) (_ *Factory, err error) {
	f.store = store
	f.tell = func(string) {}
	host, _ := os.Hostname()
	defer func() {
		if err != nil {
			f.start.letGo(false)
		}
	}()
	if err = read(f, host); err != nil {
		f.store.Close()
		return nil, err
	}
	if f.begun, f.role.started, err = f.started(); err != nil {
		f.store.Close()
		return nil, err
	}
	return f, nil
}

func (f *Factory) runtime(parts ...string) string {
	return filepath.Join(append([]string{cmp.Or(f.scratch, filepath.Join(f.Root, folder, "runtime"))}, parts...)...)
}

func (f *Factory) tree() tree { return tree{dir: f.Root} }

func (f *Factory) source() (string, error) {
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
	return "", errNothingApplied
}

func (f *Factory) substrate(ctx context.Context, commit string) (string, error) {
	to := f.runtime("commits", commit)
	if exists(to) {
		return to, nil
	}
	f.making.Lock()
	defer f.making.Unlock()
	if f.exports != "" {
		to = filepath.Join(f.exports, commit)
	}
	if exists(to) {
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
	if err := f.tree().export(ctx, commit+":"+folder, whole); err != nil {
		return "", err
	}
	if err := os.Rename(whole, to); err != nil && !exists(to) {
		return "", err
	}
	return to, nil
}

func (f *Factory) Config(ctx context.Context) (Config, error) {
	source, err := f.source()
	if err != nil {
		return Config{}, err
	}
	return f.configAt(ctx, source)
}

func (f *Factory) configAt(ctx context.Context, commit string) (Config, error) {
	dir, err := f.substrate(ctx, commit)
	if err != nil {
		return Config{}, err
	}
	c, err := f.configs.read(dir, filesIn, configFile, machinesFile)
	c.Repositories, c.Secrets = maps.Clone(c.Repositories), maps.Clone(c.Secrets)
	if err == nil {
		c, err = c.with(f.inForce(c), f.fullName(), f.saidBy(cloud.Host{This: true}))
	}
	c.source = commit
	for name, r := range c.Repositories {
		if !filepath.IsAbs(r.Path) {
			r.Path = filepath.Join(f.Root, r.Path)
		}
		c.Repositories[name] = r
	}
	for name, s := range c.Secrets {
		s.Command = scriptIn(dir, s.Command)
		c.Secrets[name] = s
		conceal(os.Getenv(name))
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

func configIn(dir string) (Config, error) {
	c, err := filesIn(dir)
	if err != nil {
		return c, err
	}
	if c, err = c.with(runningOf(c.written), "", said{}); err != nil {
		return c, fmt.Errorf("%s: %w", configFile, err)
	}
	return c, nil
}

func filesIn(dir string) (Config, error) {
	var c Config
	if err := decode(filepath.Join(dir, configFile), &c); err != nil {
		return c, err
	}
	switch {
	case c.Name == "":
		return c, fmt.Errorf("%s: name is missing", configFile)
	case c.Parallel != nil && c.Parallel.Limit < 0:
		return c, fmt.Errorf("%s: parallel.limit is %d, and it is %s", configFile, c.Parallel.Limit, engine.RunningCount.Says)
	}
	if c.Machine.CheckTime < 0 || c.Machine.CheckTime != 0 && c.Machine.Check == "" && len(c.Checks) == 0 {
		return c, fmt.Errorf("%s: machine.check_time is %s: it is how long the script of machine.check and of each named check may take, so it is more than nothing and stands beside that key or a table of checks", configFile, c.Machine.CheckTime)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		if err := c.Checks[name].fault(name); err != nil {
			return c, fmt.Errorf("%s: checks.%q%w", configFile, name, err)
		}
	}
	if q := c.Machine.QuietAfter; q != nil && *q == 0 {
		return c, fmt.Errorf("%s: machine.quiet_after is 0: it is how long nothing comes before the screen says so", configFile)
	}
	if r := c.Machine.RoomAfter; r != nil && *r == 0 {
		return c, fmt.Errorf("%s: machine.room_after is 0: it is how long work finds no place before the page Active says so", configFile)
	}
	if s := c.Machine.StandstillAfter; s != nil && *s == 0 {
		return c, fmt.Errorf("%s: machine.standstill_after is 0: it is how long nothing starts before an action says so and the lead moves", configFile)
	}
	if p := c.Pool; p != nil && (p.Command == "" || p.Secret == "" || p.Idle == 0 || p.Time != nil && *p.Time == 0) {
		return c, fmt.Errorf("%s: pool needs command, secret and idle, and both idle and time are above 0", configFile)
	}
	if k := c.Machine.SessionsKept; k != nil && time.Duration(*k) < leastKept {
		return c, fmt.Errorf("%s: machine.sessions_kept is %s, and it is at least 1h: it is counted from the start of a session", configFile, k)
	}
	if g := c.Session.GoneAfter; g != nil && time.Duration(*g) < leastGone {
		return c, fmt.Errorf("%s: session.gone_after is %s, and it is at least 1m: machines tell each other every few seconds when a session was heard", configFile, g)
	}
	if y := c.Session.YieldsAfter; y != nil && *y == 0 {
		return c, fmt.Errorf("%s: session.yields_after is 0: it is how long what waits for the orchestrator is left to a session that is there", configFile)
	}
	if p := c.Parallel; p != nil {
		whole := *p
		whole.Limit = max(1, p.Limit)
		if fault := assume(&whole); fault != "" {
			return c, fmt.Errorf("%s: %s", configFile, fault)
		}
	}
	if c.From != nil {
		if err := c.From.fault(); err != nil {
			return c, fmt.Errorf("%s: from: %w", configFile, err)
		}
	}
	for name, r := range c.Repositories {
		if r.Path == "" || r.Branch == "" {
			return c, fmt.Errorf("%s: repositories.%s needs both path and branch", configFile, name)
		}
		if err := plain("the repository", r.URL); err != nil {
			return c, fmt.Errorf("%s: repositories.%s.url: %w", configFile, name, err)
		}
	}
	for _, k := range []struct {
		name  string
		value any
		use   string
	}{{"machine.items", c.Machine.Items, engine.RunningMax}, {"machine.load", c.Machine.Load, engine.RunningType}, {"machine.pressure", c.Machine.Pressure, engine.RunningType}} {
		if k.value != nil {
			c.unheeded(configFile, k.name, k.use)
		}
	}
	const replaced = " has no effect: a pool of machines is named in the table pool. Take it out, with the scripts and secrets that only it names"
	if exists(filepath.Join(dir, remotesFile)) {
		c.idle = append(c.idle, remotesFile+replaced)
	}
	if c.Remotes != nil {
		c.idle = append(c.idle, configFile+": remotes"+replaced)
	}
	if err := wrongPermits(c.Permits); err != nil {
		return c, fmt.Errorf("%s: %w", configFile, err)
	}
	if err := c.name(dir); err != nil {
		return c, err
	}
	var err error
	c.written, err = writtenIn(dir)
	return c, err
}

func bothHave(table, file string) error {
	return fmt.Errorf("%s has the table %s, and %s is there too: keep %s, and take the table out of %s", configFile, table, file, file, configFile)
}

func (c *Config) name(dir string) error {
	path := filepath.Join(dir, machinesFile)
	if !exists(path) {
		return wrongNames(configFile, c.Machines)
	}
	if len(c.Machines) != 0 {
		return bothHave("machines", machinesFile)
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
	if err := decode(path, &file); err != nil {
		return err
	}
	c.Machines, c.runs, c.leaves, c.stories, c.types = map[string]string{}, map[string][]string{}, map[string]map[string]engine.Duration{}, map[string]int{}, map[string]string{}
	c.memory, c.heavy = map[string]int64{}, map[string]int{}
	if err := errors.Join(numberIn(c.stories, engine.RunningStories, "", engine.RunningMax, file.MaxStories), numberIn(c.heavy, engine.RunningCount, "", engine.RunningHeavy, file.HeavyGates), c.isOf("", engine.RunningType, file.Type), c.limitsMemory("", memoryKey, file.RunMemory)); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(file.Machines)) {
		m := file.Machines[name]
		of := "machines." + name + "."
		if err := errors.Join(numberIn(c.stories, engine.RunningStories, name, of+engine.RunningMax, m.MaxStories), numberIn(c.heavy, engine.RunningCount, name, of+engine.RunningHeavy, m.HeavyGates), c.isOf(name, of+engine.RunningType, m.Type), c.limitsMemory(name, of+memoryKey, m.RunMemory), c.leavesFor(name, of+"leaves", m.Leaves)); err != nil {
			return err
		}
		if m.Dynamic != nil {
			c.unheeded(machinesFile, of+"dynamic", engine.RunningMax)
		}
		for _, key := range []struct {
			name  string
			value any
		}{{"labels", m.Labels}, {"label_wait", m.LabelWait}} {
			if key.value != nil {
				c.gone = append(c.gone, machinesFile+": "+engine.Gone(of+key.name))
			}
		}
		if m.CanRun != nil && len(m.CanRun) == 0 {
			return fmt.Errorf("%s: %scan_run is empty, and it names no role: leave it out for a machine that can run every role", machinesFile, of)
		}
		if len(m.CanRun) != 0 {
			c.runs[name] = m.CanRun
			if slices.Contains(m.CanRun, staff.Orchestrator) {
				c.idle = append(c.idle, fmt.Sprintf("%s: %scan_run: %s", machinesFile, of, staff.LeadNow))
			}
		}
		if m.Alias != nil {
			c.Machines[name] = *m.Alias
		}
	}
	return wrongNames(machinesFile, c.Machines)
}

func numberIn(into map[string]int, kind engine.RunningKind, machine, key string, value any) error {
	if value == nil {
		return nil
	}
	n, whole := value.(int64)
	if _, ok := kind.Plain(fmt.Sprint(n)); !whole || !ok {
		return fmt.Errorf("%s: %s is %v, and it is %s", machinesFile, key, value, kind.Says)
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
		return fmt.Errorf("%s: %s is %#v, and it is server, balanced, off or an empty text", machinesFile, key, value)
	}
	if text == engine.Dedicated {
		of = text
		c.idle = append(c.idle, fmt.Sprintf("%s: %s says %s, which is now called %s: write %s once every machine and the server run a release that knows it", machinesFile, key, text, engine.Server, engine.Server))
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
		return fmt.Errorf("%s: %s is %w", machinesFile, key, err)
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
		return fmt.Errorf("%s: %s is not a table that gives each workflow a time, as in { release = \"20m\" }", machinesFile, key)
	}
	if len(table) == 0 {
		return fmt.Errorf("%s: %s is empty, and it names no workflow: leave it out for a machine that leaves none", machinesFile, key)
	}
	leaves := map[string]engine.Duration{}
	for _, workflow := range slices.Sorted(maps.Keys(table)) {
		var long engine.Duration
		text, _ := table[workflow].(string)
		if err := long.UnmarshalText([]byte(text)); err != nil || long == 0 {
			return fmt.Errorf("%s: %s.%s needs a time above 0, such as 20m", machinesFile, key, workflow)
		}
		leaves[workflow] = long
	}
	c.leaves[machine] = leaves
	return nil
}

func (c *Config) unheeded(file, key, use string) {
	c.idle = append(c.idle, fmt.Sprintf("%s: %s has no effect: take it out, and use %s in %s or with satelle setting", file, key, use, machinesFile))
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

func (f *Factory) agentsAt(ctx context.Context, commit string) (map[string]Agent, error) {
	dir, err := f.substrate(ctx, commit)
	if err != nil {
		return nil, err
	}
	agents, err := f.staffed.read(dir, agentsIn, agentsFile)
	agents = maps.Clone(agents)
	for _, a := range agents {
		for _, name := range a.SignIn {
			if value := os.Getenv(name); len(value) >= secretLength {
				conceal(value)
			}
		}
	}
	return agents, err
}

func agentsIn(dir string) (map[string]Agent, error) {
	var file struct{ Agents map[string]Agent }
	path := filepath.Join(dir, agentsFile)
	if !exists(path) {
		return nil, nil
	}
	if err := decode(path, &file); err != nil {
		return nil, err
	}
	for name, a := range file.Agents {
		if adapters[a.Program].args == nil {
			return nil, fmt.Errorf("%s: agents.%s.program is %q, which Satelle has no adapter for", agentsFile, name, a.Program)
		}
		if a.Model == "" || a.Family == "" || a.Limit == 0 {
			return nil, fmt.Errorf("%s: agents.%s needs a model, the family of that model, and the limit of one session", agentsFile, name)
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
			return nil, fmt.Errorf("%s: agents.%s.fallback names the agent itself", agentsFile, name)
		case !ok:
			return nil, fmt.Errorf("%s: agents.%s.fallback names agent %q, which is not there", agentsFile, name, a.Fallback)
		case other.Fallback != "":
			return nil, fmt.Errorf("%s: agents.%s.fallback names agent %s, which has a fallback itself", agentsFile, name, a.Fallback)
		}
	}
	return file.Agents, nil
}

func decode(path string, into any) error {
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

func (f *Factory) item(id string) (engine.Item, error) {
	it, found, err := f.Book.Item(id)
	if err == nil && !found {
		err = fmt.Errorf("there is no item %s", id)
	}
	return it, err
}

func writeFile(path, text string) error { return os.WriteFile(path, []byte(text), 0o600) }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
