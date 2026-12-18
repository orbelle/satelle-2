package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const backupDir = "runtime.local.bak"

type precondition struct {
	Name, Detail, Repair string
	Met, Advisory        bool
}

type seedCheck struct {
	runtime, project, repo string
	factory                *factory.Factory
	state                  *factory.State
	owner                  string
	info                   *hub.HubInfo
	principal              string
	reached                error
	signedIn, tokenFile    bool
	replaceUnseeded        bool
	agent                  string
	protocol               int
	now                    int64
}

const seedRequest = `an agent raises an action request instead: satelle ask --file F with kind = "action", why_unsettled, evidence from satelle hub seed URL --check and act = ["hub", "seed", "URL"], which the owner approves in the Requests tab of satelle tui (satelle help andon)`

var seedCheckRoles = []string{factory.OrchestratorRole, factory.OperatorRole}

func seedRefusal(err error) error {
	return fmt.Errorf("%w; %s", err, seedRequest)
}

func seedCheckAgent(g globals) (string, error) {
	marker := agentSession()
	if marker == "" {
		if g.actor != "" || os.Getenv("SATELLE_ITEM") != "" {
			return "", refused(errors.New("hub seed --check runs as the local owner, or in an agent session as its principal with role " + strings.Join(seedCheckRoles, " or ")))
		}
		return "", nil
	}
	f, _, err := hubFactory(g.dir)
	if err != nil {
		return "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return "", err
	}
	self, err := sessionPrincipal(s, marker, os.Getenv("SATELLE_ITEM"), os.Getenv("SATELLE_EPOCH"), os.Getenv(principalEnv), f.Now().UnixMilli())
	if err != nil {
		return "", refused(err)
	}
	if g.actor != "" && g.actor != self {
		return "", refused(fmt.Errorf("-actor %s is not %s, this agent session's principal; an agent session acts only as itself", g.actor, self))
	}
	if !slices.ContainsFunc(s.Authority[self].Roles, func(r string) bool { return slices.Contains(seedCheckRoles, r) }) {
		return "", refused(fmt.Errorf("hub seed --check in an agent session needs its principal to hold role %s; %s holds %s; the owner grants it with satelle principal add %s --kind agent --roles %s",
			strings.Join(seedCheckRoles, " or "), self, cmp.Or(strings.Join(s.Authority[self].Roles, ","), "no role"), self, factory.OrchestratorRole))
	}
	return self, nil
}

func runSeedCheck(ctx context.Context, w io.Writer, url, ca, tokenFile, dir string, replaceUnseeded bool) error {
	return runSeedCheckAs(ctx, w, url, ca, tokenFile, dir, replaceUnseeded, "")
}

func runSeedCheckAs(ctx context.Context, w io.Writer, url, ca, tokenFile, dir string, replaceUnseeded bool, agent string) error {
	c, err := loadSeedCheck(dir)
	if err != nil {
		return err
	}
	c.replaceUnseeded, c.agent = replaceUnseeded, agent
	if agent != "" {
		fmt.Fprintf(w, "checked by agent principal %s: read-only, never refreshes a sign-in; the seed itself is the owner's act\n", agent)
	}
	c.askHub(ctx, url, ca, tokenFile)
	results := c.results()
	failed := printPreconditions(w, results)
	if failed > 0 {
		return refused(fmt.Errorf("%d of the seed's preconditions are not met; nothing was changed", failed))
	}
	fmt.Fprintln(w, "every precondition is met; nothing was changed")
	return nil
}

func printPreconditions(w io.Writer, results []precondition) int {
	failed := 0
	for _, p := range results {
		mark := "met"
		switch {
		case p.Advisory && !p.Met:
			mark = "advisory"
		case !p.Met:
			mark = "NOT MET"
			failed++
		}
		fmt.Fprintf(w, "%-8s %s: %s\n", mark, p.Name, p.Detail)
		if !p.Met && p.Repair != "" {
			fmt.Fprintf(w, "         repair: %s\n", p.Repair)
		}
	}
	return failed
}

func loadSeedCheck(dir string) (*seedCheck, error) {
	f, project, err := hubFactory(dir)
	if err != nil {
		return nil, err
	}
	runtime, err := filepath.Abs(f.Dir)
	if err != nil {
		return nil, err
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, err
	}
	c := &seedCheck{runtime: runtime, project: project, factory: f, state: s, now: f.Now().UnixMilli()}
	if project != "" {
		c.repo = filepath.Dir(project)
	}
	c.owner, _ = principalForOSUser(f)
	return c, nil
}

func (c *seedCheck) askHub(ctx context.Context, url, ca, tokenFile string) {
	var client *hub.Client
	var err error
	switch {
	case tokenFile != "":
		var token []byte
		if token, err = os.ReadFile(tokenFile); err == nil {
			client, err = hub.NewClientCA(url, strings.TrimSpace(string(token)), ca)
			c.signedIn, c.tokenFile = err == nil, err == nil
		}
	case c.agent != "":
		var cred hub.Credential
		if cred, err = hub.SignedIn(url, c.owner); err == nil {
			client, err = hub.NewClientCA(url, cred.AccessToken, ca)
			c.signedIn = err == nil
		} else if errors.Is(err, hub.ErrNotSignedIn) {
			client, err = hub.AnonymousClient(url, ca)
		}
	default:
		client, _, err = hub.SignInClient(url, c.owner, ca)
		if errors.Is(err, hub.ErrNotSignedIn) {
			client, err = hub.AnonymousClient(url, ca)
		} else {
			c.signedIn = err == nil
		}
	}
	if err != nil {
		c.reached = err
		return
	}
	rep, err := client.Info(ctx)
	if err != nil {
		c.reached = err
		return
	}
	c.info, c.principal, c.protocol = rep.Info, rep.Principal, rep.Protocol
}

func (c *seedCheck) results() []precondition {
	out := c.hubPreconditions()
	out = append(out, c.quiet()...)
	out = append(out, c.integrity(), c.ownerPrincipal(), c.driverPrincipal(), c.agentPrincipals(),
		c.appliedOnOrigin(), c.seedArchive(), c.backupIgnored(), c.hostPaths())
	return out
}

func (c *seedCheck) hubPreconditions() []precondition {
	reach := "satelle-server deployed at this URL, reachable over HTTPS"
	if c.info == nil {
		detail := "the hub did not answer"
		if c.reached != nil {
			detail = c.reached.Error()
		}
		return []precondition{{Name: "hub protocol and commands", Detail: detail, Repair: reach + ", at a build that serves " + hub.InfoPath}}
	}
	in := c.info
	var missing []string
	for _, op := range hub.DriverCommands {
		if !slices.Contains(in.Commands, op) {
			missing = append(missing, op)
		}
	}
	for _, f := range []string{hub.FeatureDeviceLogin, hub.FeatureLeaseCredentials} {
		if !slices.Contains(in.Features, f) {
			missing = append(missing, f)
		}
	}
	commands := precondition{Name: "hub protocol and commands",
		Detail: fmt.Sprintf("protocol %d, %d commands, features %s", c.protocol, len(in.Commands), strings.Join(in.Features, ", ")),
		Met:    c.protocol == hub.Protocol && len(missing) == 0}
	switch {
	case len(missing) > 0:
		commands.Detail += "; missing " + strings.Join(missing, ", ")
		commands.Repair = "deploy a satelle-server build with the driver commands and driver lease (SPEC 22.1 decisions 1 and 3), device login and lease credentials"
	case c.protocol != hub.Protocol:
		commands.Detail += fmt.Sprintf("; this satelle speaks protocol %d", hub.Protocol)
		commands.Repair = fmt.Sprintf("deploy a satelle-server build of protocol %d, or seed with a satelle of protocol %d", hub.Protocol, c.protocol)
	}
	storage := precondition{Name: "hub storage", Detail: fmt.Sprintf("ledger on %s, blobs on %s", in.Ledger, in.Blobs),
		Met: in.Ledger == hub.StorePostgres && in.Blobs == hub.StoreTigris}
	if !storage.Met {
		storage.Repair = "give satelle-server its Postgres database and the blob bucket (SPEC 22.4, docs/HOSTING.md) so the seed is written to Postgres and Tigris and the ledger moves once"
	}
	state := precondition{Name: "hub ledger", Detail: in.State, Met: in.State == hub.HubAwaitingOwner || in.State == hub.HubBlank}
	switch in.State {
	case hub.HubAwaitingOwner:
		state.Detail = "awaits its owner: seed it with satelle hub seed URL"
		if !slices.Contains(in.Features, hub.FeatureSeed) {
			state.Met = false
			state.Detail = "awaits its owner, but this build cannot take a seed into its " + in.Ledger + " ledger"
			state.Repair = "claim it blank with satelle hub init URL from a fresh clone, then seed with satelle hub seed URL --replace-blank"
		}
	case hub.HubBlank:
		state.Detail = "holds a blank ledger (its init events only): seed it with satelle hub seed URL --replace-blank"
		if !slices.Contains(in.Features, hub.FeatureReplaceBlank) {
			state.Met = false
			state.Detail = "holds a blank ledger, but this build does not accept a seed over it (no " + hub.FeatureReplaceBlank + ")"
			state.Repair = "deploy a satelle-server build that serves " + hub.FeatureReplaceBlank + ", then seed with satelle hub seed URL --replace-blank"
		}
	case hub.HubUnseeded:
		state = c.unseededState(in)
	default:
		if in.Detail != "" {
			state.Detail += ": " + in.Detail
		}
		state.Repair = "divergent ledgers are never merged: seed a hub that awaits its owner, holds a blank ledger or holds unseeded work"
	}
	return []precondition{commands, storage, state}
}

func (c *seedCheck) unseededState(in *hub.HubInfo) precondition {
	state := precondition{Name: "hub ledger", Detail: in.State}
	if in.Detail != "" {
		state.Detail += ": " + in.Detail
	}
	var archived []string
	if in.Unseeded != nil {
		for _, st := range in.Unseeded.Stories {
			archived = append(archived, fmt.Sprintf("%s %q", st.ID, st.Title))
		}
	}
	switch {
	case !slices.Contains(in.Features, hub.FeatureReplaceUnseeded):
		state.Repair = "deploy a satelle-server build that serves " + hub.FeatureReplaceUnseeded + ", then seed with satelle hub seed URL --replace-unseeded"
	case !c.replaceUnseeded:
		state.Repair = "seed with satelle hub seed URL --replace-unseeded, which archives the hub's ledger and the stories it holds: " + cmp.Or(strings.Join(archived, ", "), "none")
	default:
		state.Met = true
		state.Detail += "; --replace-unseeded archives the hub's ledger and the stories it holds: " + cmp.Or(strings.Join(archived, ", "), "none")
	}
	return state
}

func (c *seedCheck) quiet() []precondition {
	s := c.state
	serving := serveRunning(c.runtime)
	var running, leased, between, queued []string
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Run != nil && slices.Contains([]string{factory.RunStarting, factory.RunLive, factory.RunStopping, factory.RunUnknown}, it.Run.State) {
			running = append(running, id)
		}
		if it.Lease != nil && it.Lease.Until > c.now {
			leased = append(leased, fmt.Sprintf("%s (epoch %d, %s)", id, it.Lease.Epoch, it.Lease.Owner))
		}
		if it.Station == "" || it.Done || it.Cancelled {
			continue
		}
		if it.Train != nil && it.Train.Revision != "" && it.Train.Landed == "" {
			between = append(between, id)
		}
		presented := it.Git != nil && it.Git.Presented != nil && it.Git.Presented.Station == it.Station && it.Hold == nil
		if presented || it.CheckWait != nil {
			queued = append(queued, id)
		}
	}
	drained := precondition{Name: "serve stopped and drained", Met: !serving && len(running) == 0, Detail: "no serve holds this factory and no session is recorded running"}
	switch {
	case serving:
		drained.Detail = "a satelle serve holds " + filepath.Join(c.runtime, driver.ServeLockFile)
	case len(running) > 0:
		drained.Detail = "sessions recorded running: " + strings.Join(running, ", ")
	}
	if !drained.Met {
		drained.Repair = "satelle serve --drain, wait for it to exit, then stop its service (satelle service uninstall, or stop the serve you started)"
	}
	outbox, err := os.Stat(filepath.Join(c.runtime, "outbox.jsonl"))
	empty := errors.Is(err, os.ErrNotExist) || err == nil && outbox.Size() == 0
	return []precondition{
		drained,
		listed("no live lease", leased, "no item is leased", "let each session finish (satelle serve --drain waits for them) or let the lease lapse"),
		listed("no candidate between merge and land", between, "no candidate is merged and unlanded", "let each train land or fail before seeding"),
		listed("no queued gate run", queued, "no presentation or gate wait is pending", "run satelle serve until those gates have run, then drain"),
		{Name: "outbox empty", Met: empty, Detail: map[bool]string{true: "nothing waits to be sent", false: "outbox.jsonl holds unsent observations"}[empty], Repair: "satelle sync"},
	}
}

func listed(name string, items []string, none, repair string) precondition {
	if len(items) == 0 {
		return precondition{Name: name, Met: true, Detail: none}
	}
	return precondition{Name: name, Detail: strings.Join(items, ", "), Repair: repair}
}

func serveRunning(runtime string) bool {
	f, err := os.Open(filepath.Join(runtime, driver.ServeLockFile))
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func (c *seedCheck) integrity() precondition {
	p := precondition{Name: "chain and store integrity", Repair: "satelle doctor, and restore runtime/ from a backup if it reports damage"}
	if err := factory.VerifyReplica(c.state); err != nil {
		p.Detail = err.Error()
		return p
	}
	if _, err := c.state.VerifyObservations(); err != nil {
		p.Detail = "observations: " + err.Error()
		return p
	}
	entries, err := os.ReadDir(filepath.Join(c.runtime, "blobs"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		p.Detail = err.Error()
		return p
	}
	for _, e := range entries {
		if !factory.ValidBlobDigest("sha256:" + e.Name()) {
			continue
		}
		if _, err := c.factory.Blob("sha256:" + e.Name()); err != nil {
			p.Detail = err.Error()
			return p
		}
	}
	p.Met = true
	p.Detail = fmt.Sprintf("chain of %d events and %d blobs verified", c.state.Sequence, len(entries))
	return p
}

func (c *seedCheck) ownerPrincipal() precondition {
	p := precondition{Name: "owner principal"}
	a := c.state.Authority
	switch {
	case c.owner == "":
		p.Detail, p.Repair = "this OS user maps to no principal on the ledger", "run hub seed as the owner, whose OS user init recorded"
	case !isPersonOwner(a, c.owner):
		p.Detail, p.Repair = fmt.Sprintf("%s is not a person with role owner", c.owner), "satelle principal add "+c.owner+" --kind person --roles owner,operator,intake"
	case !c.signedIn:
		p.Detail, p.Repair = c.owner+" is the local owner; not signed in to the hub", "satelle login URL as "+c.owner
	case c.info == nil:
		detail := "the hub did not answer"
		if c.reached != nil {
			detail = c.reached.Error()
		}
		p.Detail, p.Repair = c.owner+" is signed in, but the hub did not say whose sign-in it holds: "+detail, "reach the hub, then run the check again"
	case !c.tokenFile && !c.info.Grant.SeedsAsOwner(c.info.Credential):
		p.Detail = fmt.Sprintf("the hub sees a %s credential, not %s's own sign-in", cmp.Or(c.info.Credential, "unknown"), c.owner)
		if g := c.info.Grant; g != nil && g.Refused != "" {
			p.Detail += ": " + g.Refused
		}
		p.Repair = fmt.Sprintf("satelle login URL as %s (a person's sign-in), or satelle login URL --device approved at /device by %s's own account within %s of a fresh sign-in, then seed within %s of the approval",
			c.owner, c.owner, hub.SeedWindow(), hub.SeedWindow())
	case c.info.Owner != "" && c.info.Owner != c.owner:
		p.Detail, p.Repair = fmt.Sprintf("the hub's owner is %s, the local owner %s", c.info.Owner, c.owner), "sign in as the owner the hub's SATELLE_SERVER_OWNER_PRINCIPAL names"
	case c.info.Owner == c.owner:
		p.Met, p.Detail = true, c.owner+" is a person with role owner here and the hub's owner"+c.deviceGrant()
	default:
		p.Met, p.Detail = true, c.owner+" is a person with role owner here; the hub names no owner, so its seed carries the owner's token"+c.deviceGrant()
	}
	return p
}

func (c *seedCheck) deviceGrant() string {
	g := c.info.Grant
	if c.tokenFile || c.info.Credential != hub.KindDevice || g == nil {
		return ""
	}
	return fmt.Sprintf("; signed in by device grant %s on host %s, approved at %s by %s's own sign-in", g.ID, g.Host, g.Approved.UTC().Format(time.RFC3339), g.Approver)
}

func isPersonOwner(a kernel.Authority, name string) bool {
	pr, ok := a[name]
	return ok && pr.Person && slices.Contains(pr.Roles, "owner")
}

func (c *seedCheck) driverPrincipal() precondition {
	var drivers []string
	for _, name := range slices.Sorted(maps.Keys(c.state.Authority)) {
		if slices.Contains(c.state.Authority[name].Roles, factory.DriverRole) {
			drivers = append(drivers, name)
		}
	}
	if len(drivers) == 0 {
		return precondition{Name: "driver principal", Detail: "no principal has role driver",
			Repair: "satelle principal add driver --kind agent --roles driver"}
	}
	return precondition{Name: "driver principal", Met: true, Detail: strings.Join(drivers, ", ") + " (role driver)"}
}

func (c *seedCheck) policy() (*policy.Policy, error) {
	if c.state.Policy == nil {
		return nil, errors.New("no policy is applied")
	}
	if c.repo == "" {
		return nil, errors.New("not run in a control checkout")
	}
	return policy.Load(c.repo, c.state.Policy.Revision)
}

func (c *seedCheck) agentPrincipals() precondition {
	p := precondition{Name: "agent principals"}
	pol, err := c.policy()
	if err != nil {
		p.Detail, p.Repair = "cannot read agents.toml at the applied revision: "+err.Error(), "apply a policy from this checkout (satelle policy apply)"
		return p
	}
	var have, missing []string
	for _, name := range slices.Sorted(maps.Keys(pol.Agents)) {
		pr, ok := c.state.Authority[name]
		switch {
		case !ok:
			missing = append(missing, name+" (no principal)")
		case pr.Person:
			missing = append(missing, name+" (a person)")
		case len(pr.Roles) == 0:
			missing = append(missing, name+" (no role)")
		default:
			have = append(have, fmt.Sprintf("%s (%s)", name, strings.Join(pr.Roles, ",")))
		}
	}
	p.Detail = strings.Join(have, ", ")
	if len(missing) > 0 {
		p.Detail = "missing " + strings.Join(missing, ", ")
		p.Repair = "satelle principal add NAME --kind agent --roles ROLE for each agent agents.toml declares, with the roles its stations need"
		return p
	}
	if len(have) == 0 {
		p.Detail = "agents.toml declares no agent"
	}
	p.Met = true
	return p
}

func (c *seedCheck) appliedOnOrigin() precondition {
	p := precondition{Name: "applied revision on origin"}
	if c.state.Policy == nil {
		p.Detail, p.Repair = "no policy is applied", "apply the factory's policy before seeding"
		return p
	}
	if c.repo == "" {
		p.Detail, p.Repair = "not run in a control checkout", "run hub seed --check in the control checkout"
		return p
	}
	rev, branch := c.state.Policy.Revision, c.state.Policy.Branch
	if branch == "" {
		branch = "main"
	}
	err := exec.Command("git", "-C", c.repo, "merge-base", "--is-ancestor", rev, "origin/"+branch).Run()
	if err != nil {
		p.Detail = fmt.Sprintf("%s is not on origin/%s as last fetched", short(rev), branch)
		p.Repair = fmt.Sprintf("git push origin %s, then git fetch origin", branch)
		return p
	}
	p.Met, p.Detail = true, fmt.Sprintf("%s is on origin/%s", short(rev), branch)
	return p
}

func (c *seedCheck) seedArchive() precondition {
	p := precondition{Name: "seed size"}
	r, err := hub.CheckSeed(c.factory, c.owner, c.tokenFile)
	if err != nil {
		p.Detail, p.Repair = "the archive does not render: "+err.Error(), "satelle doctor, and repair what it reports before seeding"
		return p
	}
	p.Met = r.Bytes <= hub.MaxSeed
	p.Detail = seedArchiveDetail(r)
	if !p.Met {
		p.Repair = "the seed cannot exceed 1 GiB; archive finished work's blobs before seeding"
	}
	return p
}

func seedArchiveDetail(r hub.SeedReport) string {
	parts := make([]string, 0, len(r.Parts))
	for _, part := range r.Parts {
		size := fmt.Sprintf("%s %d bytes", part.Name, part.Bytes)
		if part.Files > 1 {
			size = fmt.Sprintf("%s %d files, %d bytes", part.Name, part.Files, part.Bytes)
		}
		if part.Name == "state.json" {
			size += fmt.Sprintf(" (limit %d)", int64(hub.MaxState))
		}
		parts = append(parts, size)
	}
	return fmt.Sprintf("format %d at head %d %s; %s; %d bytes in all, limit %d (1 GiB)",
		r.Format, r.Head.Seq, r.Head.Hash, strings.Join(parts, ", "), r.Bytes, int64(hub.MaxSeed))
}

func (c *seedCheck) backupIgnored() precondition {
	p := precondition{Name: "backup path ignored"}
	if c.project == "" {
		p.Met, p.Detail = true, "no control checkout: the backup is kept beside the runtime"
		return p
	}
	if err := ignoredBackup(c.project); err != nil {
		p.Detail = err.Error()
		p.Repair = "add /" + backupDir + "/ to .satelle/.gitignore"
		return p
	}
	p.Met, p.Detail = true, filepath.Join(c.project, backupDir)+" is Git-ignored"
	return p
}

func ignoredBackup(project string) error {
	path := filepath.Join(project, backupDir, "state.json")
	if err := exec.Command("git", "-C", project, "check-ignore", "-q", "--", path).Run(); err != nil {
		return fmt.Errorf("%s must be Git-ignored before the seed copies the runtime there", filepath.Join(project, backupDir))
	}
	return nil
}

var hostPath = regexp.MustCompile(`(^|[\s"'=])(/home/|/Users/|/root/)[^\s"']*`)

func (c *seedCheck) hostPaths() precondition {
	p := precondition{Name: "host paths in substrate", Advisory: true}
	pol, err := c.policy()
	if err != nil {
		p.Met, p.Detail = true, "no applied substrate to read"
		return p
	}
	var found []string
	for _, member := range slices.Sorted(maps.Keys(pol.Members)) {
		commands := pol.Members[member].Commands
		for _, name := range slices.Sorted(maps.Keys(commands)) {
			if m := hostPath.FindString(commands[name]); m != "" {
				found = append(found, fmt.Sprintf("%s.%s names %s", member, name, strings.TrimLeft(m, " \t\"'=")))
			}
		}
	}
	if len(found) == 0 {
		p.Met, p.Detail = true, "no member command names a host path"
		return p
	}
	p.Detail = strings.Join(found, "; ")
	p.Repair = "before a second machine drives, use {scripts} or a path relative to the checkout"
	return p
}
