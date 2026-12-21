package hook

import (
	"crypto/sha256"
	"encoding/hex"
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
	return errors.Join(h.outsideFactory(pol), h.tripwire(pol), h.runtimeTripwire(pol))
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

type hit struct {
	Checkout, Path, Status, Rule, Reason string
}

func (x hit) key() string { return x.Checkout + "|" + x.Path }

const tripwireCap = 50

func (h *handler) tripwire(pol applied) error {
	hits, err := h.tripwireHits(pol)
	if err != nil {
		return err
	}
	previous := h.loadTripped()
	current := make(map[string]string, len(hits))
	var fresh []hit
	for _, x := range hits {
		fp := fingerprint(x)
		current[x.key()] = fp
		if prev, seen := previous[x.key()]; !seen || prev != fp {
			fresh = append(fresh, x)
		}
	}
	if len(fresh) > 0 {
		if err := h.observeTripped(pol, fresh); err != nil {
			return err
		}
	}
	if len(current) == 0 && len(previous) == 0 {
		return nil
	}
	return h.saveTripped(current)
}

func (h *handler) tripwireHits(pol applied) ([]hit, error) {
	var hits []hit
	if it := h.b.Item; it != nil {
		if st, ok := pol.p.Workflows[it.Workflow].Stations[it.Station]; ok {
			changes, err := gitx.Status(h.Root, nil)
			if err != nil {
				return nil, err
			}
			for _, c := range changes {
				if st.PresentsRecords() {
					hits = append(hits, hit{h.Root, c.Path, c.XY, RuleReadOnlyCheckout, fmt.Sprintf("station %s reads a checkout of the member's main and writes no file", it.Station)})
					continue
				}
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
			continue
		}
		changes, err := gitx.Status(dir, []string{"--ignored=matching"}, ".satelle")
		if err != nil {
			continue
		}
		for _, c := range changes {
			if machineLocal(c.Path) {
				continue
			}
			hits = append(hits, hit{dir, c.Path, c.XY, checkouts[dir],
				fmt.Sprintf("%s changed in the %s at %s outside any governed item; process files change only through a process item.", c.Path, checkouts[dir], dir)})
		}
	}
	return hits, nil
}

func (h *handler) observeTripped(pol applied, fresh []hit) error {
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].key() < fresh[j].key() })
	rules := map[string]bool{}
	for _, x := range fresh {
		rules[x.Rule] = true
	}
	named := fresh
	if len(named) > tripwireCap {
		named = named[:tripwireCap]
	}
	paths := make([]map[string]string, 0, len(named))
	for _, x := range named {
		paths = append(paths, map[string]string{"checkout": x.Checkout, "path": x.Path, "status": x.Status, "rule": x.Rule, "reason": x.Reason})
	}
	ruleList := make([]string, 0, len(rules))
	for r := range rules {
		ruleList = append(ruleList, r)
	}
	sort.Strings(ruleList)
	subject, attributed, epoch := h.attribute()
	_, err := h.f.Observe(factory.OpTripwire, subject, map[string]any{
		"harness": "claude", "tool": h.in.ToolName, "count": len(fresh), "paths": paths, "truncated": len(fresh) > len(named),
		"rules": ruleList, "attributed": attributed, "epoch": epoch, "policy": pol.rev, "mode": string(kernel.Observe),
		"hook_mode": string(hookMode(pol.p)), "sees": "git status after the action, against the session's previous call"}, false)
	return err
}

func fingerprint(x hit) string {
	p := filepath.Join(x.Checkout, filepath.FromSlash(strings.TrimSuffix(x.Path, "/")))
	info, err := os.Lstat(p)
	if err != nil {
		return x.Status + "|absent"
	}
	fp := fmt.Sprintf("%s|%s|%d|%d", x.Status, info.Mode(), info.Size(), info.ModTime().UnixNano())
	if !info.Mode().IsRegular() || info.Size() > fingerprintRead {
		return fp
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return fp
	}
	sum := sha256.Sum256(b)
	return fp + "|" + hex.EncodeToString(sum[:])
}

const fingerprintRead = 1 << 20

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

func (h *handler) trippedPath() string {
	return filepath.Join(h.runtime(), "hook", "tripwire", unsafeName.ReplaceAllString(h.in.SessionID, "_")+".json")
}

func (h *handler) loadTripped() map[string]string {
	seen := map[string]string{}
	if b, err := os.ReadFile(h.trippedPath()); err == nil {
		_ = json.Unmarshal(b, &seen)
	}
	return seen
}

func (h *handler) saveTripped(seen map[string]string) error {
	b, _ := json.Marshal(seen)
	p := h.trippedPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return writeFile(p, b)
}

func (h *handler) dropTripped() error {
	if err := os.Remove(h.trippedPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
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
