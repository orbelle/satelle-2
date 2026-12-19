package driver

import (
	"errors"
	"fmt"

	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/policy"
)

const controlRemote = "origin"

func (d *Driver) appliedPolicy(rev string) (*policy.Policy, error) {
	if _, err := gitx.GitDir(d.Control); err == nil && !gitx.HasCommit(d.Control, rev) {
		if err := fetchRevision(d.Control, rev); err != nil {
			d.policyWait(fmt.Sprintf("policy: waiting for the applied revision %s: it is not in the control checkout and cannot be fetched from %s: %v; no new work starts until it is, tried again each sweep",
				rev, controlRemote, err))
			return nil, nil
		}
		d.logf("policy: fetched the applied revision %s from %s", short(rev), controlRemote)
	}
	d.policyWait("")
	return policy.Load(d.Control, rev)
}

func (d *Driver) policyWait(why string) {
	d.mu.Lock()
	same := d.policyWaiting == why
	d.policyWaiting = why
	d.mu.Unlock()
	if !same && why != "" {
		d.logf("%s", why)
	}
}

func (d *Driver) waitingForPolicy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.policyWaiting != ""
}

func fetchRevision(control, rev string) error {
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	_, byRefs := gitx.Raw(control, env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", controlRemote)
	if byRefs == nil && gitx.HasCommit(control, rev) {
		return nil
	}
	_, byID := gitx.Raw(control, env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", controlRemote, rev)
	if byID == nil && gitx.HasCommit(control, rev) {
		return nil
	}
	if byRefs == nil && byID == nil {
		return fmt.Errorf("%s fetched without the commit %s", controlRemote, rev)
	}
	return errors.Join(byRefs, byID)
}
