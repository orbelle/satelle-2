package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

// bind works out the session's standing in its checkout and, at the first
// hook event from a leased worktree during the lease, records the session
// as the lease's (SPEC 8.2). It never fails the hook: a ledger it cannot
// read or write leaves the session unbound.
func (h *handler) bind(event string) {
	lf, ok := worktree.Covering(h.runtime(), h.Root)
	state, err := h.f.Snapshot()
	if !ok || err != nil {
		return
	}
	h.b.Leased = lf.Item
	if h.f.Epoch == 0 {
		h.f.Epoch = lf.Epoch
		h.f.LeaseItem = lf.Item
	}
	if l := h.Launch; l.Item != "" && (l.Item != lf.Item || l.Epoch != lf.Epoch) {
		h.b.Mismatch = fmt.Sprintf("this session was launched for %s epoch %d, but this worktree's lease is %s epoch %d", l.Item, l.Epoch, lf.Item, lf.Epoch)
		return
	}
	it := state.Items[lf.Item]
	if it == nil || it.Lease == nil || it.Lease.Epoch != lf.Epoch || it.Lease.Until <= h.Now().UnixMilli() {
		h.b.Lapsed = true
		return
	}
	switch it.Lease.Session {
	case h.in.SessionID:
		h.b.Item = it
		return
	case "":
	default:
		h.b.Other = it.Lease.Session
		return
	}
	// Pre-tool decisions must never wait on a remote lease mutation.
	if h.f.Local == nil && event != "SessionStart" {
		return
	}
	bound, err := h.f.Bind(lf.Item, lf.Epoch, h.in.SessionID)
	switch {
	case err == nil:
		h.b.Item = bound
		// The lease file mirrors the binding, only while it is still this epoch's.
		_ = worktree.Update(h.runtime(), lf.Item, lf.Epoch, func(l *worktree.Lease) { l.Session = h.in.SessionID })
	case errors.Is(err, factory.ErrBoundSession):
		h.b.Other = strings.TrimSpace(strings.TrimPrefix(err.Error(), factory.ErrBoundSession.Error()))
	default:
		h.b.Lapsed = true
	}
}

// postToolUse is the after-action point: renew an interactive lease once a
// third of it has passed, then run the tripwire. Observe mode records; it
// never refuses.
func (h *handler) postToolUse() error {
	pol := h.policy()
	if pol.p == nil {
		return pol.err // blank install: nothing to check
	}
	h.renew()
	return errors.Join(h.outsideFactory(pol), h.tripwire(pol))
}

// renew is the interactive session's renewal (SPEC 7): one call once a third
// of the lease has elapsed. A failure is not the hook's to report: a lapsed
// lease shows in the next decision and in status.
func (h *handler) renew() {
	it := h.b.Item
	if it == nil || !it.Lease.Interactive {
		return
	}
	left := it.Lease.Until - h.Now().UnixMilli()
	if left > 2*factory.LeaseSeconds*1000/3 {
		return
	}
	renewed, err := h.f.RenewBound(it.ID, it.Lease.Epoch, h.in.SessionID)
	if err != nil {
		return
	}
	h.b.Item = renewed
	_ = worktree.Update(h.runtime(), it.ID, it.Lease.Epoch, func(l *worktree.Lease) { l.Until = renewed.Lease.Until })
}

// hit is one change the tripwire saw.
type hit struct {
	Checkout, Path, Status, Rule, Reason string
}

// tripwire is SPEC 9.4: git status in the session's worktree (out-of-scope
// changes) and, limited to .satelle/ with ignored files, in the control
// checkout and each member checkout declared on this host. Worktree hits go
// against the bound lease; a checkout hit goes against the bound lease, else
// the one live lease on this host, else the host. Each hit is recorded once
// per lease epoch (or once for the host).
func (h *handler) tripwire(pol applied) error {
	var hits []hit
	if it := h.b.Item; it != nil {
		if st, ok := pol.p.Workflows[it.Workflow].Stations[it.Station]; ok {
			changes, err := gitx.Status(h.Root, nil)
			if err != nil {
				return err
			}
			for _, c := range changes {
				if why := st.Scope.Outside(it.Station, c.Path); why != "" {
					hits = append(hits, hit{h.Root, c.Path, c.XY, "outside-scope", why})
				}
			}
		}
	}
	checkouts := map[string]string{h.control(): "control"}
	if local, err := policy.LoadLocal(h.control()); err == nil {
		for _, m := range local.Members {
			if m.Checkout == "" {
				continue
			}
			p := physicalPath(m.Checkout)
			if _, seen := checkouts[p]; !seen {
				checkouts[p] = "member-checkout"
			}
		}
	}
	for _, dir := range sortedKeys(checkouts) {
		if _, err := os.Stat(dir); err != nil {
			continue // declared for this host but absent: doctor's business
		}
		changes, err := gitx.Status(dir, []string{"--ignored=matching"}, ".satelle")
		if err != nil {
			continue // not a git checkout (yet)
		}
		for _, c := range changes {
			if machineLocal(c.Path) {
				continue
			}
			hits = append(hits, hit{dir, c.Path, c.XY, checkouts[dir],
				fmt.Sprintf("%s changed in the %s at %s outside any governed item; process files change only through a process item.", c.Path, checkouts[dir], dir)})
		}
	}
	if len(hits) == 0 {
		return nil
	}
	seen := h.loadTripped()
	for _, x := range hits {
		// A worktree hit is recorded once per lease epoch; a checkout hit once
		// per change, whoever it was first attributed to.
		subject, attributed, epoch := h.attribute()
		key := fmt.Sprintf("%s|%s|%s", x.Checkout, x.Path, x.Status)
		if x.Rule == "outside-scope" {
			key = fmt.Sprintf("%s|%d|%s", subject, epoch, key)
		}
		if seen[key] {
			continue
		}
		// The tripwire records; it holds nothing in this build (the hold of
		// SPEC 9.5 is not built), so its record says observe in either mode.
		if _, err := h.f.Observe(factory.OpTripwire, subject, map[string]any{
			"harness": "claude", "checkout": x.Checkout, "path": x.Path, "status": x.Status, "rule": x.Rule,
			"reason": x.Reason, "attributed": attributed, "epoch": epoch, "policy": pol.rev, "mode": string(kernel.Observe),
			"hook_mode": string(hookMode(pol.p)), "sees": "git status after the action"}, false); err != nil {
			return err
		}
		seen[key] = true
	}
	return h.saveTripped(seen)
}

// attribute names who a checkout hit is recorded against.
func (h *handler) attribute() (string, string, uint64) {
	if it := h.b.Item; it != nil {
		return it.ID, "lease", it.Lease.Epoch
	}
	state, err := h.f.Snapshot()
	if err != nil {
		return "host", "host", 0
	}
	var live []*factory.Item
	for _, lf := range worktree.All(h.runtime()) {
		if it := state.Items[lf.Item]; it != nil && it.Lease != nil && it.Lease.Epoch == lf.Epoch && it.Lease.Until > h.Now().UnixMilli() {
			live = append(live, it)
		}
	}
	if len(live) == 1 {
		return live[0].ID, "sole-lease", live[0].Lease.Epoch
	}
	return "host", "host", 0
}

// machineLocal reports paths under .satelle/ that are this machine's by
// design: the runtime (ledger, leases, logs) and *.local.toml.
func machineLocal(p string) bool {
	return p == ".satelle/runtime/" || strings.HasPrefix(p, ".satelle/runtime/") || strings.HasSuffix(p, ".local.toml")
}

func (h *handler) trippedPath() string { return filepath.Join(h.runtime(), "hook", "tripwire.json") }

func (h *handler) loadTripped() map[string]bool {
	seen := map[string]bool{}
	if b, err := os.ReadFile(h.trippedPath()); err == nil {
		_ = json.Unmarshal(b, &seen)
	}
	return seen
}

func (h *handler) saveTripped(seen map[string]bool) error {
	b, _ := json.Marshal(seen)
	p := h.trippedPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func physicalPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
