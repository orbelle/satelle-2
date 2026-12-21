package driver

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

type startPlan struct {
	prompt   string
	start    kernel.Start
	worktree string
	fits     map[string]Fit
}

func (d *Driver) brief(pol *policy.Policy, s *factory.State, it *factory.Item, st kernel.Station, worktree string, epoch uint64) Brief {
	return BriefFor(pol, s, d.Control, d.Factory.Blob, it, st, worktree, epoch)
}

func BriefFor(pol *policy.Policy, s *factory.State, control string, blob func(string) ([]byte, error), it *factory.Item, st kernel.Station, worktree string, epoch uint64) Brief {
	failures := returned(s, blob, it.ID)
	name := pol.Name
	if name == "" && s.Policy != nil {
		name = s.Policy.Name
	}
	b := Brief{Factory: name, Policy: pol, Control: control, Item: it, Station: it.Station, Risk: st.Risk,
		Worktree: worktree, Situation: situation(s, it.ID, failures), Findings: failures, Orphans: orphansOf(s, it.ID),
		Retries: s.RetriesAt(it.ID, it.Station),
		Round:   s.SessionRound(it.ID, it.Station, epoch), LeaseSeconds: factory.LeaseSeconds}
	b.Records = StationRecords(s, blob, it.ID, st.Reads)
	if b.Situation == Resume && epoch >= 2 {
		b.LogTail = previousLogTail(s, blob, filepath.Join(control, ".satelle", "runtime"), it.ID, epoch-1)
	}
	return b
}

func previousLogTail(s *factory.State, blob func(string) ([]byte, error), runtimeDir, id string, epoch uint64) string {
	if r, err := readSessionLog(filepath.Join(hook.SessionDir(runtimeDir, id, epoch), hook.SessionLogFile)); err == nil && len(r.data) > 0 {
		return tail(string(r.data), 40, 4096)
	}
	l, ok := s.SessionLogOf(id, epoch)
	if !ok || blob == nil {
		return ""
	}
	b, err := blob(l.Log)
	if err != nil || len(b) == 0 {
		return ""
	}
	return tail(string(b), 40, 4096)
}

func (d *Driver) planStart(pol *policy.Policy, s *factory.State, it *factory.Item, st kernel.Station) *startPlan {
	worktree := ""
	if _, root, err := d.memberPlace(it.Member); err == nil {
		worktree = filepath.Join(root, it.ID)
	}
	prompt, start := d.brief(pol, s, it, st, worktree, it.Epoch+1).Compose()
	return &startPlan{prompt: prompt, start: start, worktree: worktree, fits: map[string]Fit{}}
}

func (d *Driver) sessionEnv(id string, epoch uint64, name, settings string) []string {
	env := []string{"SATELLE_ITEM=" + id, fmt.Sprintf("SATELLE_EPOCH=%d", epoch), "SATELLE_SESSION=" + name,
		hook.SessionDirEnv + "=" + hook.SessionDir(d.runtime(), id, epoch)}
	if settings != "" {
		env = append(env, hook.SettingsEnv+"="+settings)
	}
	if d.Bin != "" {
		env = append(env, "SATELLE_BIN="+d.Bin, "PATH="+SessionPATH(d.Control, d.Bin, os.Getenv("PATH")))
	}
	return env
}

func (d *Driver) sessionVars(it *factory.Item, epoch uint64, worktree string, agent kernel.Agent) (Vars, string) {
	name := hook.SessionName(it.ID, epoch)
	contextPath := filepath.Join(hook.SessionDir(d.runtime(), it.ID, epoch), hook.SessionContextFile)
	logPath := d.sessionLog(it.ID, epoch)
	return Vars{Session: name, Dir: worktree, Context: contextPath, Log: logPath, Model: agent.Model, Item: it.ID, Epoch: epoch}, contextPath
}

func (d *Driver) fit(pol *policy.Policy, set kernel.LauncherSet, it *factory.Item, sp *startPlan, name string) Fit {
	if f, ok := sp.fits[name]; ok {
		return f
	}
	agent := memberAgent(pol.Agents[name], it.Member)
	epoch := it.Epoch + 1
	v, contextPath := d.sessionVars(it, epoch, sp.worktree, agent)
	if slices.ContainsFunc(agent.Launch, func(a string) bool { return strings.Contains(a, "{settings}") }) {
		v.Settings = filepath.Join(d.runtime(), "harness", pol.Revision, "claude-settings.json")
	}
	launcher, _, _ := Choose(set, agent, d.installed)
	env := append(d.sessionEnv(it.ID, epoch, v.Session, v.Settings), withheldEnv(pol.Withheld(cmp.Or(it.Member, "self")), filepath.Dir(contextPath))...)
	f := FitLaunch(launcher, agent, v, sp.prompt, contextPath, env, os.Environ())
	sp.fits[name] = f
	return f
}

func (d *Driver) fitter(pol *policy.Policy, set kernel.LauncherSet, it *factory.Item, sp *startPlan) func(string) string {
	return func(name string) string {
		if over := pol.Agents[name].OverPrompt(sp.start.Total); over != "" {
			return over
		}
		return d.fit(pol, set, it, sp, name).Refused
	}
}

func (sp *startPlan) record(sel *Selection) {
	start := sp.start
	if f, ok := sp.fits[sel.Chosen]; ok {
		start.Exec, start.Delivery = f.Exec, f.Delivery
	}
	sel.Start = &start
}

func overLimitOnly(p *kernel.Process, st kernel.Station, sel Selection) bool {
	over := false
	for _, c := range sel.Candidates {
		a, declared := p.Agents[c.Agent]
		switch {
		case c.OverLimit:
			over = true
		case c.InsteadOf != "", !declared, a.Suits(st) != "":
		default:
			return false
		}
	}
	return over && sel.Chosen == ""
}

func (d *Driver) holdOverLimit(pol *policy.Policy, it *factory.Item, st kernel.Station, sel Selection, sp *startPlan) bool {
	if !overLimitOnly(&pol.Process, st, sel) {
		return false
	}
	var agents, each []string
	for _, c := range sel.Candidates {
		if c.OverLimit && !slices.Contains(agents, c.Agent) {
			agents = append(agents, c.Agent)
			each = append(each, c.Agent+": "+c.Dropped)
		}
	}
	why := fmt.Sprintf("no agent can take a start of %d bytes: %s; largest parts: %s; it is never cut to fit",
		sp.start.Total, strings.Join(each, "; "), kernel.DescribeParts(sp.start.Largest(3)))
	wrote, err := d.primaryLedger().LaunchHold(it.ID, it.Station, why, map[string]any{
		"agents": agents, "start": sp.start, "depends": d.launchDepends(pol, agents)})
	switch {
	case d.fencedOut(err):
	case err != nil:
		d.logf("%s: hold at %s: %v", it.ID, it.Station, err)
	case wrote:
		d.logf("%s: held at %s: %s", it.ID, it.Station, why)
	}
	return true
}

func StationRecords(s *factory.State, blob func(string) ([]byte, error), id string, reads []string) []factory.RecordBody {
	found, _ := s.LatestRecords(id, reads)
	out := make([]factory.RecordBody, 0, len(found))
	for _, r := range found {
		body, err := factory.ReadRecord(blob, r)
		if err != nil {
			body = []byte("unreadable: " + err.Error())
		}
		out = append(out, factory.RecordBody{Record: r, Body: body})
	}
	return out
}
