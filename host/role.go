package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

type RoleAsk struct {
	Role      string
	OfMachine bool
	Machine   string
}

type RolesTold struct {
	Factory *FactoryAt  `json:",omitempty"`
	Lacks   string      `json:",omitempty"`
	Several []FactoryAt `json:",omitempty"`
	Choose  string      `json:",omitempty"`
	Renamed string      `json:",omitempty"`
	Roles   []RoleTold  `json:",omitempty"`
	Machine *MachineAs  `json:",omitempty"`
}

type FactoryAt struct{ Name, Folder string }

type RoleTold struct {
	Name    string
	Program *staff.About     `json:",omitempty"`
	Listed  bool             `json:",omitempty"`
	Line    string           `json:",omitempty"`
	Takes   *engine.RoleWork `json:",omitempty"`
	Has     bool             `json:",omitempty"`
	Called  bool             `json:",omitempty"`
}

type MachineAs struct {
	Name       string
	Kind       string
	Leads      bool   `json:",omitempty"`
	HandedBack bool   `json:",omitempty"`
	Gone       bool   `json:",omitempty"`
	Removed    bool   `json:",omitempty"`
	CanRun     CanRun `json:",omitzero"`
	From       string `json:",omitempty"`
	Leaves     engine.RoleWork
	Joined     *JoinedAs `json:",omitempty"`
	Note       string    `json:",omitempty"`
}

type JoinedAs struct {
	As     string
	Does   string
	Leaves []string `json:",omitempty"`
}

func Roles(ctx context.Context, dir string, ask RoleAsk, tell func(string)) (RolesTold, error) {
	told, err := rolesTold(ctx, dir, ask, tell)
	return told, cmp.Or(Ended(ctx), err)
}

func rolesTold(ctx context.Context, dir string, ask RoleAsk, tell func(string)) (told RolesTold, err error) {
	if ask.Role == staff.Orchestrator {
		ask.Role, told.Renamed = staff.Lead, "orchestrator is now called lead"
	}
	root, err := Find(dir)
	if errors.As(err, new(NotInFactory)) {
		if told.Several = factoriesOf(ctx, dir, tell); len(told.Several) == 0 {
			return told.withoutFactory(ask, fmt.Errorf("no factory was found: %w", err))
		}
		if len(told.Several) > 1 {
			told.Choose = "several factories name this repository: run it in one of these folders, or set SATELLE_FACTORY to it"
			if _, known := staff.AboutRole(ask.Role); known || ask == (RoleAsk{}) {
				told.Roles = rolesOfProgram(ask)
			}
			return told, nil
		}
		root, told.Several = told.Several[0].Folder, nil
	} else if err != nil {
		return told, err
	}
	f, applied, err := rolesIn(root)
	if errors.As(err, new(untoldRoles)) {
		return told.withoutFactory(ask, err)
	}
	if err != nil {
		return told, err
	}
	defer f.Close()
	c, err := f.filesOf(ctx, applied.Sets[applied.Current].Source)
	if err != nil {
		return told, err
	}
	told.Factory = &FactoryAt{c.Name, root}
	listed := applied.ListedRoles()
	names := slices.Compact(append([]string{staff.Lead, staff.Worker}, slices.DeleteFunc(slices.Clone(listed), func(role string) bool { return role == staff.Lead || role == staff.Worker })...))
	if ask.Role != "" {
		if !slices.Contains(names, ask.Role) {
			return told, noRole(ask.Role, names)
		}
		names = []string{ask.Role}
	}
	at, err := f.machineAs(ctx, applied, c, ask.Machine)
	if err != nil {
		return told, err
	}
	told.Machine = &at
	if ask.OfMachine {
		return told, nil
	}
	for _, name := range names {
		role := RoleTold{Name: name, Listed: slices.Contains(listed, name), Line: applied.About(name), Has: slices.Contains(at.CanRun.Roles, name), Called: at.Kind == name}
		if about, known := staff.AboutRole(name); known {
			role.Program = aboutFor(ask, about)
		}
		if role.Listed && ask.Role != "" {
			takes := applied.Takes([]string{name}, nil)
			role.Takes = &takes
		}
		told.Roles = append(told.Roles, role)
	}
	return told, nil
}

type untoldRoles struct{ error }

func (u untoldRoles) Unwrap() error { return u.error }

func rolesIn(root string) (*Factory, engine.Applied, error) {
	if !exists((&Factory{Root: root}).runtime("ledger.db")) {
		return nil, engine.Applied{}, untoldRoles{errNothingApplied}
	}
	f, _, applied, err := withoutState(root)
	if errors.Is(err, errNothingApplied) {
		return nil, applied, untoldRoles{err}
	}
	if err != nil {
		return nil, applied, err
	}
	r := &rights{f: f}
	all, err := r.all(applied)
	if err == nil && !all {
		if lacks := r.may(applied, engine.Raised{}, false); lacks != nil {
			err = untoldRoles{lacks}
		}
	}
	if err != nil {
		f.Close()
		return nil, applied, err
	}
	return f, applied, nil
}

func noRole(name string, names []string) error {
	return engine.Refusal(fmt.Sprintf("there is no role %s: there are %s", name, strings.Join(names, ", ")))
}

func aboutFor(ask RoleAsk, about staff.About) *staff.About {
	if ask.Role == "" {
		return &staff.About{Line: about.Line}
	}
	return &about
}

func rolesOfProgram(ask RoleAsk) (roles []RoleTold) {
	for _, name := range []string{staff.Lead, staff.Worker} {
		if about, _ := staff.AboutRole(name); ask.Role == "" || ask.Role == name {
			roles = append(roles, RoleTold{Name: name, Program: aboutFor(ask, about)})
		}
	}
	return roles
}

func (told RolesTold) withoutFactory(ask RoleAsk, why error) (RolesTold, error) {
	if ask.OfMachine {
		return told, why
	}
	if told.Roles = rolesOfProgram(ask); len(told.Roles) == 0 {
		return told, fmt.Errorf("%w; %w", noRole(ask.Role, []string{staff.Lead, staff.Worker}), why)
	}
	told.Lacks = why.Error()
	return told, nil
}

func (f *Factory) machineAs(ctx context.Context, applied engine.Applied, c Config, name string) (at MachineAs, err error) {
	j, err := f.joined()
	if err != nil {
		return at, err
	}
	hosts := []cloud.Host{{This: true, Prime: true, Machine: hostname()}}
	removed := false
	if j == nil {
		at.Note = "it has joined no server, so it works alone and leads"
	} else {
		hosts, removed = j.Hosts, j.Removed
		if !f.Serving() {
			asked, err := f.askHosts(ctx, j.Server, j.Name)
			switch {
			case err == nil:
				hosts, removed = asked, false
			case client.Removed(err):
				removed = true
			default:
				at.Note = "the server did not say how the machines are now, so this is what was last heard of them: " + err.Error()
			}
		}
	}
	f.role.know(hosts)
	h := thisOf(hosts)
	if name != "" {
		if h, _, err = c.oneCalled(hosts, name); err != nil {
			return at, err
		}
	}
	at.Name = cloud.NameOf(hosts, h.ID)
	said, machine := h.CanRun(), h.Machine
	if name == "" || h.This {
		known := h.This
		h.This, said, machine, at.Removed = true, f.begun.CanRun, f.fullName(), removed
		if !known {
			at.Name = machine
			at.Note = cmp.Or(at.Note, "the server has not named this machine yet, so what it joined for is not known")
		}
		if known && j != nil {
			at.Joined = joinedAs(h)
		}
	} else if j != nil {
		at.Joined = joinedAs(h)
	}
	crew := query.Crew{Applied: applied, Hosts: hosts, Own: query.Own{Machine: f.fullName(), CanRun: f.begun.CanRun}}
	at.CanRun, _ = crew.ShowsRoles(h)
	at.From, at.Leaves = applied.RolesFrom(machine, said), applied.NotTaken(*at.CanRun.Takes)
	at.Kind, at.Leads, at.HandedBack, at.Gone = h.Kind(at.CanRun.Roles), h.Prime, h.HandedBack, h.Gone
	return at, nil
}

const machineFactsLimit = 2000

func (f *Factory) machineFacts() (facts []fact) {
	add := func(name, value string) { facts = append(facts, fact{name, indented(value)}) }
	f.crew(false, func(c query.Crew) {
		if len(c.Hosts) == 0 {
			c.Hosts = []cloud.Host{{This: true, Prime: true, Machine: c.Own.Machine}}
		}
		h, name, kind := thisOf(c.Hosts), c.Own.Machine, staff.Worker
		if h.This {
			name = cloud.NameOf(c.Hosts, h.ID)
		}
		if h.Prime {
			kind = staff.Lead
		}
		h.This = true
		can, _ := c.ShowsRoles(h)
		add("machine", name+", "+kind)
		if len(can.Roles) == 0 {
			add("roles of the machine", "none, it takes "+can.Takes.String())
		} else {
			add("roles of the machine", strings.Join(can.Roles, ", "))
		}
		about, _ := staff.AboutRole(kind)
		add(kind, about.Line)
		for _, not := range about.Not {
			add(kind+" does not", not)
		}
		if len(can.Roles) != 0 {
			add("left to other machines by its roles", c.Applied.NotTaken(*can.Takes).String())
		}
		for _, role := range can.Roles {
			add("role "+role, cmp.Or(c.Applied.About(role), "takes "+c.Applied.Takes([]string{role}, nil).String()))
		}
	})
	return fitting(facts, machineFactsLimit, fact{"more about the machine", "left out here, and satelle role says it"})
}

func fitting(facts []fact, limit int, rest fact) (kept []fact) {
	size := func(f fact) int { return utf8.RuneCountInString(f.line()) }
	all := 0
	for _, f := range facts {
		all += size(f)
	}
	if all <= limit {
		return facts
	}
	left := limit - size(rest)
	for _, f := range facts {
		if n := size(f); n <= left {
			kept, left = append(kept, f), left-n
		}
	}
	return append(kept, rest)
}

func joinedAs(h cloud.Host) *JoinedAs {
	return &JoinedAs{As: cmp.Or(h.Chose, h.Duty()), Does: h.DoesNow(), Leaves: staff.LeavesBy(h.Duty())}
}

func factoriesOf(ctx context.Context, dir string, tell func(string)) (found []FactoryAt) {
	common := commonOf(ctx, tree{dir: dir})
	if common == "" {
		return nil
	}
	address := ""
	if top, err := (tree{dir: dir}).line(ctx, "rev-parse", "--show-toplevel"); err == nil {
		address = sameAddress(addressAt(ctx, top))
	}
	roots, err := Factories()
	if err != nil {
		tell(err.Error())
	}
	for _, root := range roots {
		at, names, err := namesRepository(ctx, root, common, address)
		if err != nil {
			tell("the factory " + root + " is passed over: " + err.Error())
		} else if names {
			found = append(found, at)
		}
	}
	return found
}

func namesRepository(ctx context.Context, root, common, address string) (at FactoryAt, names bool, err error) {
	if !exists((&Factory{Root: root}).runtime("ledger.db")) {
		return at, false, errNothingApplied
	}
	f, _, applied, err := withoutState(root)
	if err != nil {
		return at, false, err
	}
	defer f.Close()
	c, err := f.filesOf(ctx, applied.Sets[applied.Current].Source)
	if err != nil {
		return at, false, err
	}
	for _, r := range c.Repositories {
		if !filepath.IsAbs(r.Path) {
			r.Path = filepath.Join(root, r.Path)
		}
		if commonOf(ctx, r.tree()) == common || address != "" && (sameAddress(r.URL) == address || sameAddress(addressAt(ctx, r.Path)) == address) {
			return FactoryAt{c.Name, root}, true, nil
		}
	}
	return at, false, nil
}

func commonOf(ctx context.Context, t tree) string {
	common, err := t.line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	if common, err = filepath.EvalSymlinks(common); err != nil {
		return ""
	}
	return common
}

func sameAddress(address string) string {
	return strings.TrimSuffix(strings.TrimRight(address, "/"), ".git")
}
