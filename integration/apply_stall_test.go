package integration

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const applyStallWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, gates = ["unit"], return = "code", rounds = 3, next = "land" }
land = { command = "unit", next = "apply" }
apply = { action = "apply", next = "done" }
done = { terminal = true }
`

const applyStallGates = "[gates]\nunit = { kind = \"check\", command = \"unit\", timeout = \"5m\", mode = \"enforce\" }\n"

type hubOfCommandSet struct {
	*factory.Factory
	commands int
}

func (h *hubOfCommandSet) HubAccepts(op string) error {
	if needs := hub.Needs(op); h.commands < needs {
		return hub.UpgradeError{Op: op, Protocol: 3, Commands: h.commands, Needs: needs, Refusal: "unknown command " + op}
	}
	return nil
}

func (h *hubOfCommandSet) ApplyPending(load factory.PolicySource) (factory.ApplyReport, error) {
	if err := h.HubAccepts(hub.OpApplyPending); err != nil {
		return factory.ApplyReport{}, err
	}
	return h.Factory.ApplyPending(load)
}

func (h *hubOfCommandSet) RaiseApplyStalled(st factory.StalledApply) (string, bool, error) {
	if err := h.HubAccepts(hub.OpApplyStalled); err != nil {
		return "", false, err
	}
	return h.Factory.RaiseApplyStalled(st)
}

func TestAC1AC2ASweepWithARefusedApplyRunsTheChangedGateAndEveryStoryAtApplyNamesTheRefusalNotOnlyItsVia(t *testing.T) {
	t.Parallel()
	x := rebaseRepoWith(t, applyStallWorkflow, map[string]string{
		".satelle/agents.toml":   pendingAgents,
		".satelle/gates.toml":    applyStallGates,
		".satelle/requests.toml": "[policies.person-act]\nmode = \"person\"\nrole = \"owner\"\nversion = 1\n",
	}, nil)
	source := func(rev string) factory.PolicySource {
		return func(kernel.Authority, string) (kernel.Process, string, error) {
			p, err := policy.Load(x.repo, rev)
			if err != nil {
				return kernel.Process{}, "", err
			}
			return p.Process, rev, nil
		}
	}
	x.d.ApplySource = source
	via, other := x.presentOnly("the hub upgrade"), x.presentOnly("another process change")
	x.sweep()
	v2 := x.commitPolicy("policy v2", map[string]string{".satelle/gates.toml": strings.Replace(applyStallGates, "5m", "6m", 1)})
	for _, id := range []string{via, other} {
		if err := x.f.RecordLanding("bob", id, 0, v2); err != nil {
			t.Fatalf("%v\n%s", err, x.log)
		}
	}
	x.sweepToFixedPoint()
	for _, id := range []string{via, other} {
		if it := x.state().Items[id]; it.Station != "apply" {
			t.Fatalf("%s at %s, not apply\n%s", id, it.Station, x.log)
		}
	}
	changed := x.presentOnly("a story whose gate the apply changes")
	rep, err := x.f.ApplyPolicyWhen("bob", factory.ApplyRequest{Via: via, WhenClear: true}, source(v2))
	if err != nil || rep.Pending == nil || rep.Pending.Via != via || len(rep.Pending.Waits) != 1 || rep.Pending.Waits[0] != changed {
		t.Fatalf("when-clear via %s with %s at code: %+v %v", via, changed, rep.Pending, err)
	}
	x.d.Factory = &hubOfCommandSet{Factory: x.f, commands: hub.Needs(hub.OpApplyPending) - 1}

	x.sweep()
	x.sweep()
	s := x.state()
	if s.Pending == nil || s.Pending.Revision != v2 {
		t.Fatalf("AC1: the refused apply was dropped or applied: %+v\n%s", s.Pending, x.log)
	}
	if it := s.Items[changed]; it.Station != "land" {
		t.Fatalf("AC1: %s at %s with wait %+v: its changed gate run did not run\n%s", changed, it.Station, it.CheckWait, x.log)
	}
	for _, id := range []string{via, other} {
		w := s.Items[id].CheckWait
		if w == nil || !strings.Contains(w.Cause, "cannot complete") || !strings.Contains(w.Cause, hub.OpApplyPending) || !strings.Contains(w.Cause, "upgrade the hub") {
			t.Fatalf("AC2: %s at apply waits %+v\n%s", id, w, x.log)
		}
	}
	var stalled []*factory.Item
	for _, it := range s.Items {
		if it.Kind == factory.RequestKind && it.Andon != nil && strings.Contains(strings.Join(it.Andon.Evidence, "\n"), factory.ApplyStalledCause) {
			stalled = append(stalled, it)
		}
	}
	if len(stalled) != 1 || !strings.Contains(stalled[0].Andon.Question, hub.OpApplyPending) || !strings.Contains(stalled[0].Andon.Question, "Repair: ") {
		t.Fatalf("AC2: %d stalled-apply requests\n%s", len(stalled), x.log)
	}
}
