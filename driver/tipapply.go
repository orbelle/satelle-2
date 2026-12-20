package driver

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func (d *Driver) applyTip() map[string]string {
	f := d.primaryLedger()
	s, err := f.Snapshot()
	if err != nil || s.Policy == nil {
		return nil
	}
	waiting := s.AtApply()
	if len(waiting) == 0 {
		return nil
	}
	if _, err := gitx.GitDir(d.Control); err != nil {
		return nil
	}
	branch := cmp.Or(s.Policy.Branch, factory.DefaultBranch)
	tip, err := controlTip(d.Control, branch)
	if err != nil {
		d.logf("policy: the apply of %s's tip waits: %v", branch, err)
		return causeFor(waiting, fmt.Sprintf("the apply of %s's tip waits: %v", branch, err))
	}
	var carried []string
	for _, id := range waiting {
		if ok, _ := gitx.IsAncestor(d.Control, s.LandedRevision(id), tip); ok {
			carried = append(carried, id)
		}
	}
	if len(carried) == 0 {
		return nil
	}
	if p := s.Pending; p != nil && p.Revision == tip && slices.Equal(p.Items, carried) {
		return nil
	}
	rep, err := f.RecordTipApply(carried, d.tipSource(tip))
	if err != nil {
		cause := factory.TipApplyCause(tip, err)
		d.logf("policy %s: %s", short(tip), cause)
		return causeFor(carried, cause)
	}
	switch {
	case rep.Pending != nil:
		d.logf("policy %s: recorded the apply of %s's tip carrying %s", short(tip), branch, strings.Join(carried, ", "))
	default:
		d.logf("policy %s: already applied; %s move on", short(tip), strings.Join(carried, ", "))
	}
	return nil
}

func (d *Driver) tipSource(tip string) factory.PolicySource {
	return func(auth kernel.Authority, control string) (kernel.Process, string, error) {
		p, _, err := policy.Validate(d.Control, tip, auth)
		if err != nil {
			return kernel.Process{}, "", fmt.Errorf("satelle validate fails on %s: %w", short(tip), err)
		}
		if declared := cmp.Or(p.Members["self"].Main, factory.DefaultBranch); declared != control {
			return kernel.Process{}, "", fmt.Errorf("%s declares members.self.main = %q, but the control branch is %q", short(tip), declared, control)
		}
		return p.Process, p.Revision, nil
	}
}

func controlTip(control, branch string) (string, error) {
	_, _ = gitx.Raw(control, []string{"GIT_TERMINAL_PROMPT=0"}, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", controlRemote)
	tips := policy.MainTips(control, branch)
	if len(tips) == 0 {
		return "", fmt.Errorf("the control checkout has no branch %s", branch)
	}
	for _, tip := range tips {
		newest := true
		for _, other := range tips {
			if ok, _ := gitx.IsAncestor(control, other, tip); !ok {
				newest = false
			}
		}
		if newest {
			return tip, nil
		}
	}
	return "", fmt.Errorf("%s and origin/%s have diverged (%s)", branch, branch, strings.Join(tips, ", "))
}

func causeFor(ids []string, cause string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = cause
	}
	return out
}
