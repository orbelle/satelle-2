package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// driverBuild is the build the local satelle serve runs, from its runtime
// record in the control repository, compared with a member's main: the
// applied [driver] member, else the member whose checkout on this host holds
// the build's commit (several: the one the last landed release candidate
// landed on), else the member of the last landing. Main's tip is the most
// advanced of the member's last landed revision, its remote-tracking main
// and its local main, as far as the checkout knows them (status never
// fetches). It is nil when no satelle serve recorded itself here.
func driverBuild(s *factory.State, project string) *frame.Driver {
	if project == "" {
		return nil
	}
	control := filepath.Dir(project)
	r, ok := hostServe(project)
	if !ok {
		return nil
	}
	d := &frame.Driver{Version: r.Version, Commit: r.Commit, Modified: r.Modified, Running: true, PID: r.PID,
		Started: r.Started, State: frame.DriverUnknown, Build: r.Kind}
	if r.ReloadHold != nil {
		d.ReloadHold = r.ReloadHold.Describe()
	}
	if a, err := driver.ReadAttempt(control); err == nil && a != nil {
		d.Upgrade = a.UnprovenLine()
	}
	if s == nil || s.Policy == nil {
		d.Why = "no policy is applied"
		return d
	}
	pol, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		d.Why = "the applied policy cannot be read: " + err.Error()
		return d
	}
	local, _ := policy.LoadLocal(control)
	checkout := func(member string) string {
		c := local.Members[member].Checkout
		if c == "" && member == "self" {
			c = control
		}
		if fi, err := os.Stat(c); c == "" || err != nil || !fi.IsDir() {
			return ""
		}
		return c
	}
	landed := lastLanded(s)
	member := pol.Driver.Member
	if member == "" {
		var holding []string
		for _, name := range slices.Sorted(maps.Keys(pol.Members)) {
			if c := checkout(name); c != "" && d.Commit != "" && gitx.HasCommit(c, d.Commit) {
				holding = append(holding, name)
			}
		}
		switch {
		case len(holding) == 1:
			member = holding[0]
		case len(holding) > 1 && slices.Contains(holding, landed.member):
			member = landed.member
		case len(holding) > 1:
			member = holding[0]
		default:
			member = landed.member
		}
	}
	d.Member = member
	switch {
	case member == "":
		d.Why = "no member's checkout holds the build's commit and nothing has landed; set [driver] member"
		return d
	case d.Commit == "":
		d.Why = "the driver's build records no commit (build it with make build, or go build inside the repository)"
		return d
	}
	c := checkout(member)
	if c == "" {
		d.Why = fmt.Sprintf("member %s has no checkout on this host", member)
		return d
	}
	if !gitx.HasCommit(c, d.Commit) {
		d.Why = fmt.Sprintf("the build's commit %.7s is not in %s's checkout", d.Commit, member)
		return d
	}
	main := cmp.Or(pol.Members[member].Main, "main")
	var tips []string
	if landed.revisions[member] != "" {
		tips = append(tips, landed.revisions[member])
	}
	tips = append(tips, "refs/remotes/origin/"+main, "refs/heads/"+main)
	compared := false
	for _, ref := range tips {
		tip, err := gitx.Commit(c, ref)
		if err != nil || tip == "" {
			continue
		}
		out, err := gitx.Run(c, "rev-list", "--count", d.Commit+".."+tip)
		n, convErr := strconv.Atoi(strings.TrimSpace(out))
		if err != nil || convErr != nil {
			continue
		}
		if !compared || n > d.Ahead {
			d.Ahead, d.Main = n, tip
		}
		compared = true
	}
	switch {
	case !compared:
		d.Why = fmt.Sprintf("%s's checkout has no %s to compare", member, main)
	case d.Ahead > 0:
		d.State = frame.DriverBehind
	default:
		d.State = frame.DriverCurrent
	}
	return d
}

func hostServe(project string) (driver.Runtime, bool) {
	serves, readable := driver.HostServes()
	if !readable {
		r, err := driver.ReadRuntime(filepath.Dir(project))
		return r, err == nil && r.Alive()
	}
	own := filepath.Join(project, "runtime")
	slices.SortStableFunc(serves, func(a, b driver.HostServe) int {
		return cmp.Compare(boolRank(!driver.SameDir(a.Runtime, own)), boolRank(!driver.SameDir(b.Runtime, own)))
	})
	name := factoryName(project)
	host, _ := os.Hostname()
	for _, sv := range serves {
		if !driver.SameDir(sv.Runtime, own) && (name == "" || factoryName(filepath.Dir(sv.Runtime)) != name) {
			continue
		}
		r, err := driver.ReadRuntime(filepath.Dir(filepath.Dir(sv.Runtime)))
		if err == nil && r.PID == sv.PID && r.Host == host {
			return r, true
		}
	}
	return driver.Runtime{}, false
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func factoryName(project string) string {
	cfg, err := readSettings(project)
	if err != nil || cfg == nil {
		return ""
	}
	return cfg.Name
}

func driverRole(fr frame.Frame, s *factory.State) string {
	host, _ := os.Hostname()
	switch {
	case fr.Primary != nil && fr.Primary.Live && fr.Primary.Host == host:
		return "primary"
	case s != nil && host != "" && s.Drivers[host] != nil:
		return "joined"
	}
	return "local"
}

func compareRelease(d *frame.Driver, c release.Check) {
	if d == nil {
		return
	}
	d.Latest, d.Releases, d.LatestWhy = "", 0, ""
	latest, ok := release.Parse(c.Latest)
	if !ok || latest.Dev {
		d.LatestWhy = cmp.Or(c.Error, "no release check has answered yet")
		return
	}
	d.Latest = latest.String()
	v, ok := release.Parse(d.Version)
	if !ok {
		d.LatestWhy = fmt.Sprintf("the driver's version %q cannot be compared", d.Version)
		return
	}
	d.Releases = release.Behind(v, latest)
}

func cachedLatest() release.Check {
	return release.NewSource().Cached(context.Background(), false, time.Now())
}

func refreshLatest(ctx context.Context, project string) {
	if project == "" {
		return
	}
	if _, ok := hostServe(project); !ok {
		return
	}
	release.NewSource().Cached(ctx, true, time.Now())
}

// driverCache keeps the last driver build a few seconds: the comparison
// reads the policy and runs git.
var driverCache struct {
	sync.Mutex
	key string
	at  time.Time
	d   *frame.Driver
}

// cachedDriverBuild is driverBuild, recomputed when the runtime record, the
// applied policy or the ledger changed, and at least every few seconds.
func cachedDriverBuild(s *factory.State, project string) *frame.Driver {
	if project == "" {
		return nil
	}
	key := driverCacheKey(s, project)
	driverCache.Lock()
	defer driverCache.Unlock()
	if driverCache.key == key && time.Since(driverCache.at) < 5*time.Second {
		if driverCache.d == nil {
			return nil
		}
		d := *driverCache.d
		return &d
	}
	d := driverBuild(s, project)
	driverCache.key, driverCache.at, driverCache.d = key, time.Now(), d
	if d == nil {
		return nil
	}
	c := *d
	return &c
}

func driverCacheKey(s *factory.State, project string) string {
	key := project
	if fi, err := os.Stat(driver.RuntimeFile(filepath.Dir(project))); err == nil {
		key += fmt.Sprintf(" %d %d", fi.Size(), fi.ModTime().UnixNano())
	}
	if s != nil && s.Policy != nil {
		key += fmt.Sprintf(" %s %d", s.Policy.Revision, s.Sequence)
	}
	return key
}

// reloadCache keeps the effective reload and the declared agents of the
// last applied revision read: a committed revision never changes.
var reloadCache struct {
	sync.Mutex
	key, summary string
	agents       map[string]kernel.Agent
}

// appliedReload is the applied policy's effective [driver] reload and
// whether it is the default or declared ("binary, policy (default)"), read
// at the applied revision in the control checkout; empty with no project,
// no applied policy, or a policy that cannot be read.
func appliedReload(s *factory.State, project string) string {
	summary, _ := appliedPolicy(s, project)
	return summary
}

// appliedAgents is the applied policy's declared agents, read as
// appliedReload reads it (nil when it cannot be).
func appliedAgents(s *factory.State, project string) map[string]kernel.Agent {
	_, agents := appliedPolicy(s, project)
	return agents
}

func appliedPolicy(s *factory.State, project string) (string, map[string]kernel.Agent) {
	if project == "" || s == nil || s.Policy == nil || s.Policy.Revision == "" {
		return "", nil
	}
	control := filepath.Dir(project)
	key := control + " " + s.Policy.Revision
	reloadCache.Lock()
	defer reloadCache.Unlock()
	if reloadCache.key == key {
		return reloadCache.summary, reloadCache.agents
	}
	pol, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return "", nil
	}
	reloadCache.key, reloadCache.summary, reloadCache.agents = key, pol.Driver.ReloadSummary(), pol.Agents
	return reloadCache.summary, reloadCache.agents
}

// landings is the last landed revision of each member's release
// candidates, and the member of the last landing overall.
type landings struct {
	member    string
	revisions map[string]string
}

func lastLanded(s *factory.State) landings {
	out := landings{revisions: map[string]string{}}
	var steps []factory.Event
	for _, it := range s.Items {
		if it.Train == nil || it.Stubbed() || it.Member == "" {
			continue
		}
		for _, e := range s.ItemEvents(it.ID) {
			if e.Operation == factory.OpTrainStep {
				steps = append(steps, e)
			}
		}
	}
	slices.SortFunc(steps, func(a, b factory.Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
	for _, e := range steps {
		var step struct{ Step, Revision string }
		if json.Unmarshal([]byte(e.Evidence), &step) != nil || step.Step != factory.StepLanded || step.Revision == "" {
			continue
		}
		it := s.Items[e.Subject]
		out.member, out.revisions[it.Member] = it.Member, step.Revision
	}
	return out
}

var poolCache struct {
	sync.Mutex
	key  string
	pool *frame.Pool
}

func appliedPool(s *factory.State, project string) *frame.Pool {
	if project == "" || s == nil || s.Policy == nil || s.Policy.Revision == "" {
		return nil
	}
	control := filepath.Dir(project)
	key := control + " " + s.Policy.Revision
	poolCache.Lock()
	defer poolCache.Unlock()
	if poolCache.key == key {
		return poolCache.pool
	}
	pol, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return nil
	}
	host, _ := os.Hostname()
	poolCache.key = key
	poolCache.pool = &frame.Pool{Limit: pol.Driver.MaxParallel, Performers: pol.Process.Performers, Host: host}
	return poolCache.pool
}

var policyPresence struct {
	sync.Mutex
	key     string
	at      time.Time
	missing bool
}

func policyMissing(control, revision string) bool {
	key := control + " " + revision
	policyPresence.Lock()
	defer policyPresence.Unlock()
	if policyPresence.key == key && (!policyPresence.missing || time.Since(policyPresence.at) < 5*time.Second) {
		return policyPresence.missing
	}
	policyPresence.key, policyPresence.at, policyPresence.missing = key, time.Now(), !gitx.HasCommit(control, revision)
	return policyPresence.missing
}

func hostWarnings(fr frame.Frame, s *factory.State, project string) []frame.Warning {
	if project == "" || s == nil {
		return nil
	}
	host, _ := os.Hostname()
	h := frame.HostFacts{Host: host, Joined: host != "" && s.Drivers[host] != nil}
	if s.Policy != nil && s.Policy.Revision != "" {
		h.PolicyMissing = policyMissing(filepath.Dir(project), s.Policy.Revision)
	}
	running := fr.Driver != nil && fr.Driver.Running
	if p := fr.Primary; p != nil && p.Live && p.Host != host && (running || h.Joined) {
		h.Build = Version
		if running {
			h.Build = fr.Driver.Version
		}
		h.Behind = releasesBehindPrimary(h.Build, p.Version)
	}
	return frame.Warnings(fr, h)
}

func releasesBehindPrimary(build, primaryVersion string) int {
	installed, okBuild := release.Parse(build)
	primary, okPrimary := release.Parse(primaryVersion)
	if !okBuild || !okPrimary || primary.Dev {
		return 0
	}
	return release.Behind(installed, primary)
}
