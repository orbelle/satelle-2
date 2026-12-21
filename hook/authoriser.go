package hook

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/release"
)

const BinEnv = "SATELLE_BIN"

var leaseEnvs = []string{"SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_AGENT", "SATELLE_RECOVERY", "SATELLE_ORCHESTRATOR"}

func (h *handler) getenv(k string) string {
	if h.Getenv == nil {
		return ""
	}
	return h.Getenv(k)
}

func declaresOrchestrator(s *factory.State, principal string) bool {
	if principal == OrchestratorRole {
		return true
	}
	p, ok := s.Authority[principal]
	return ok && !p.Person && slices.Contains(p.Roles, factory.OrchestratorRole)
}

func (h *handler) signedInPerson(s *factory.State) string {
	person := ""
	switch {
	case h.SignedIn != nil:
		person, _ = h.SignedIn(h.f)
	case h.f.Local == nil:
		person = h.f.Principal
	}
	if person == "" || !s.PersonSignIn(person) {
		return ""
	}
	return person
}

func (h *handler) authoriser(s *factory.State, principal string, held bool) string {
	if s == nil || h.f == nil || held || h.Launch.Item != "" {
		return ""
	}
	for _, k := range leaseEnvs {
		if h.getenv(k) != "" {
			return ""
		}
	}
	if principal != "" && !declaresOrchestrator(s, principal) {
		return ""
	}
	return h.signedInPerson(s)
}

func (h *handler) holdsPrincipal(s *factory.State, principal string) bool {
	if principal == "" {
		return false
	}
	if h.f.Local != nil {
		p, ok := s.Authority[principal]
		return ok && !p.Person
	}
	return h.f.Principal == principal || h.getenv(TokenFileEnv) != ""
}

func AuthorisedOrchestratorLine(person string) string {
	return fmt.Sprintf("Outside a lease this session is an orchestrator authorised by %s, the person signed in on this machine: its first orchestrator command opens an orchestrator session at the hub on %s's sign-in, and the ledger records its commands as that session. It needs no orchestrator token.", person, person)
}

func versionNumber(line string) string {
	fields := strings.Fields(line)
	if len(fields) >= 2 && fields[0] == "satelle" {
		return fields[1]
	}
	return strings.TrimSpace(line)
}

func olderBuild(have, want string) bool {
	h, okH := release.Parse(versionNumber(have))
	w, okW := release.Parse(versionNumber(want))
	return okH && okW && h.Less(w)
}

func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func (h *handler) staleBinLine() string {
	bin := h.getenv(BinEnv)
	if bin == "" || h.Version == "" {
		return ""
	}
	if _, ok := release.Parse(versionNumber(h.Version)); !ok {
		return ""
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return ""
	}
	if h.Binary != "" && resolved(path) == resolved(h.Binary) {
		return ""
	}
	line, _ := Version(path)
	if !olderBuild(line, h.Version) {
		return ""
	}
	hooks := h.Binary
	if hooks == "" {
		hooks = "an unrecorded executable"
	}
	repair := "start the session again with " + BinEnv + " unset"
	if filepath.IsAbs(h.Binary) {
		repair = "start the session again with " + BinEnv + "=" + h.Binary + ", or with " + BinEnv + " unset"
	}
	return fmt.Sprintf("%s names %s, satelle %s, older than satelle %s, which this session's hooks run (%s): the satelle commands this session runs through %s are the older build's. Repair: set %s in the session's launcher to a satelle at %s or newer, or %s.",
		BinEnv, bin, versionNumber(line), versionNumber(h.Version), hooks, BinEnv, BinEnv, versionNumber(h.Version), repair)
}
