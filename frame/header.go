package frame

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

const (
	FieldFactory  = "factory"
	FieldPolicy   = "policy"
	FieldHub      = "hub"
	FieldPrimary  = "primary"
	FieldHosts    = "hosts"
	FieldOpenWork = "open work"
)

func (f Frame) Header() []Field {
	out := []Field{
		{FieldFactory, cmp.Or(f.Factory, "-")},
		{FieldPolicy, PolicyValue(f.Policy, f.Mode)},
		{FieldHub, f.Hub.Value()},
	}
	if f.Primary != nil {
		out = append(out, Field{FieldPrimary, f.Primary.Value()})
	}
	if len(f.Hosts) > 0 {
		out = append(out, Field{FieldHosts, strings.TrimPrefix(HostsLine(f.Hosts), "hosts: ")})
	}
	if len(f.Orchestrators) > 0 || f.Allocation != nil {
		out = append(out, Field{FieldOrchestrators, OrchestratorsValue(f.Orchestrators, f.Allocation)})
	}
	if f.Flow != nil {
		out = append(out, Field{FieldOpenWork, f.Flow.OpenValue()})
	}
	return out
}

func PolicyValue(revision, mode string) string {
	if revision == "" {
		return cmp.Or(strings.TrimSpace("- "+mode), "-")
	}
	return strings.TrimSpace(fmt.Sprintf("%.12s %s", revision, mode))
}

func (h Hub) Value() string {
	switch {
	case h.UnreachableSince != "":
		return "unreachable since " + h.UnreachableSince
	case h.SlowMedianMS > 0:
		return fmt.Sprintf("slow %s", (time.Duration(h.SlowMedianMS) * time.Millisecond).Round(100*time.Millisecond))
	case !h.OK:
		return fmt.Sprintf("stale %dms", h.AgeMS)
	}
	return "ok"
}

func (p Primary) Value() string {
	return strings.TrimPrefix(p.Line(), "primary: ")
}

func (fl Flow) OpenValue() string {
	if fl.Limit <= 0 {
		return fmt.Sprintf("%d not started (no limit)", fl.Open)
	}
	state := "below the limit"
	if fl.Open >= fl.Limit {
		state = fmt.Sprintf("at the limit: an agent's story new waits unconfirmed for role %s (%d waiting)", strings.Join(fl.ConfirmRoles(), " or "), len(fl.AwaitingPerson))
	}
	if fl.InForce == nil || fl.InForce.Days <= 0 {
		return fmt.Sprintf("%d of %d not started ([flow] open_limit), %s", fl.Open, fl.Limit, state)
	}
	return fmt.Sprintf("%d of %d not started (limit in force: %s), %s", fl.Open, fl.Limit, fl.InForce.Computed(), state)
}

const (
	WarningRed   = "red"
	WarningAmber = "amber"
)

type Warning struct {
	Level string `json:"level"`
	Text  string `json:"text"`
	Act   string `json:"act"`
}

func (w Warning) Line() string {
	return w.Text + "; " + w.Act
}

type HostFacts struct {
	Host          string
	Joined        bool
	PolicyMissing bool
	Build         string
	Behind        int
}

func Warnings(f Frame, h HostFacts) []Warning {
	var out []Warning
	running := f.Driver != nil && f.Driver.Running
	if h.Joined && !running {
		out = append(out, Warning{WarningRed, fmt.Sprintf("this host (%s) is joined but its satelle serve is stopped", h.Host),
			"start it: satelle serve"})
	}
	if h.PolicyMissing {
		out = append(out, Warning{WarningRed, fmt.Sprintf("this host lacks the applied policy %.12s", f.Policy),
			"fetch it: git pull in the control checkout"})
	}
	if h.Behind > 0 && f.Primary != nil {
		n := "releases"
		if h.Behind == 1 {
			n = "release"
		}
		out = append(out, Warning{WarningAmber, fmt.Sprintf("this host runs %s, %d %s behind the primary's %s", h.Build, h.Behind, n, f.Primary.Version),
			"satelle update, then restart satelle serve"})
	}
	if running && f.Driver.Upgrade != "" {
		out = append(out, Warning{WarningAmber, "this host's satelle serve runs an unproven upgrade: " + f.Driver.Upgrade,
			"nothing to roll back: sweeps that reach the hub prove it (satelle doctor shows the attempt)"})
	}
	if running && f.Driver.ReloadHold != "" {
		out = append(out, Warning{WarningAmber, "this host's satelle serve keeps its current build: the new build rejects the applied policy",
			"repair the policy or install a build that accepts it"})
	}
	return out
}

func (fl Flow) ConfirmRoles() []string {
	if len(fl.OverLimitRoles) == 0 {
		return kernel.DefaultOverLimitRoles
	}
	return fl.OverLimitRoles
}
