package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

const setupRepair = "satelle factory setup"

type startupCheck struct {
	hostCheck
	blocksServe bool
}

func startupFail(check, subject, detail string, blocks bool) startupCheck {
	return startupCheck{hostCheck: fail(check, subject, detail, setupRepair), blocksServe: blocks}
}

func unreadableLocal(check, file string, err error) startupCheck {
	return startupCheck{hostCheck: fail(check, file, err.Error(), fmt.Sprintf("correct %s, or move it aside, then %s", file, setupRepair)), blocksServe: true}
}

func startupChecks(control, runtime string) []startupCheck {
	hubSettings, hubErr := policy.LoadHubSettings(control)
	if hubErr != nil {
		return []startupCheck{unreadableLocal("hub", ".satelle/hub.local.toml", hubErr)}
	}
	state, _, err := replica.Peek(runtime)
	switch {
	case errors.Is(err, os.ErrNotExist) && hubSettings.Hub == "":
		return []startupCheck{startupFail("ledger", runtime, "this checkout has no ledger and has joined no hub", true)}
	case err != nil:
		return nil
	case state.Policy == nil:
		if head, err := policy.Load(control, "HEAD"); err != nil || len(head.Workflows) == 0 {
			return nil
		}
		return []startupCheck{startupFail("policy", "applied policy", "no policy is applied in the ledger, but this checkout declares workflows", false)}
	}
	p, err := policy.Load(control, state.Policy.Revision)
	if err != nil {
		return nil
	}
	var out []startupCheck
	members, membersErr := policy.LoadMemberPaths(control)
	if membersErr != nil {
		out = append(out, unreadableLocal("member", ".satelle/members.local.toml", membersErr))
	}
	for _, name := range slices.Sorted(maps.Keys(p.Members)) {
		if name == "self" || membersErr != nil {
			continue
		}
		co := members.Members[name].Checkout
		switch info, err := os.Stat(co); {
		case co == "":
			out = append(out, startupFail("member", name, "no entry in .satelle/members.local.toml", true))
		case err != nil || !info.IsDir():
			out = append(out, startupFail("member", name, fmt.Sprintf("checkout %s does not exist on this host", co), true))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Principals)) {
		want := p.Principals[name].Principal()
		have, ok := state.Authority[name]
		var missing []string
		for _, role := range want.Roles {
			if !ok || !slices.Contains(have.Roles, role) {
				missing = append(missing, role)
			}
		}
		if len(missing) > 0 {
			out = append(out, startupFail("principal", name, fmt.Sprintf("declared in satelle.toml [principals] but not granted %s", strings.Join(missing, ", ")), false))
		}
	}
	return out
}

func startupLines(checks []startupCheck) []string {
	var out []string
	for _, c := range checks {
		out = append(out, fmt.Sprintf("Host check failed: %s %s: %s; repair: %s.", c.Check, c.Subject, c.Detail, c.Fix))
	}
	return out
}

func printHostChecks(w io.Writer, control, runtime string) error {
	for _, l := range append(startupLines(startupChecks(control, runtime)), hookFaultLines(control, runtime)...) {
		if _, err := fmt.Fprintln(w, l); err != nil {
			return err
		}
	}
	return nil
}

func serveBlockers(control, runtime string) error {
	checks := startupChecks(control, runtime)
	var blocking []string
	for _, c := range checks {
		if c.blocksServe {
			blocking = append(blocking, fmt.Sprintf("%s %s: %s", c.Check, c.Subject, c.Detail))
		} else {
			fmt.Printf("satelle serve: %s\n", startupLines([]startupCheck{c})[0])
		}
	}
	if len(blocking) == 0 {
		return nil
	}
	return refused(fmt.Errorf("this host fails start-up checks that would make satelle serve dispatch into a broken host (%s), so serve does not drive; repair: %s, then start satelle serve again",
		strings.Join(blocking, "; "), setupRepair))
}

func serveBlockersWithoutLedger(g globals) error {
	project, ok := projectWithoutLedger(g)
	if !ok {
		return nil
	}
	return serveBlockers(filepath.Dir(project), filepath.Join(project, "runtime"))
}

func hostChecksWithoutLedger(w io.Writer, g globals) error {
	project, ok := projectWithoutLedger(g)
	if !ok {
		return nil
	}
	return printHostChecks(w, filepath.Dir(project), filepath.Join(project, "runtime"))
}

func projectWithoutLedger(g globals) (string, bool) {
	if g.dir != "" {
		return "", false
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	project, err := findProject(cwd)
	if err != nil || project == "" {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(project, "satelle.toml")); err != nil {
		return "", false
	}
	if _, err := os.Lstat(filepath.Join(project, "runtime")); !errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	return project, true
}
