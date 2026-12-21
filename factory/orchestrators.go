package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpOrchestratorOpen     = "orchestrator.open"
	OpOrchestratorRenew    = "orchestrator.renew"
	OpOrchestratorClose    = "orchestrator.close"
	OpOrchestratorSweep    = "orchestrator.sweep"
	OpOrchestratorExpired  = "orchestrator.expired"
	OpOrchestratorAllocate = "orchestrator.allocate"
	OpOrchestratorRelease  = "orchestrator.release"
)

const (
	OrchestratorLive          = 15 * time.Minute
	OrchestratorCredentialDir = "orchestrators"
	orchestratorPrefix        = "orchestrator:"
	workerSession             = "worker"
)

var OrchestratorSignInRoles = []string{OwnerRole, OperatorRole}

type OrchestratorSession struct {
	Principal string `json:"principal"`
	Session   string `json:"session,omitempty"`
	Host      string `json:"host"`
	Person    string `json:"person,omitempty"`
	Worker    string `json:"worker,omitempty"`
	Opened    int64  `json:"opened"`
	Until     int64  `json:"until"`
}

func (o *OrchestratorSession) Live(now int64) bool { return o != nil && o.Until > now }

func (o *OrchestratorSession) AuthorisedBy() string {
	if o.Person != "" {
		return o.Person
	}
	return o.Worker
}

func (o *OrchestratorSession) evidence() map[string]any {
	out := map[string]any{"principal": o.Principal, "host": o.Host, "until": time.UnixMilli(o.Until).UTC().Format(time.RFC3339)}
	if o.Session != "" {
		out["session"] = o.Session
	}
	if o.Person != "" {
		out["person"] = o.Person
	}
	if o.Worker != "" {
		out["worker"] = o.Worker
	}
	return out
}

type OrchestratorAllocation struct {
	Host   string `json:"host"`
	Worker string `json:"worker"`
	At     int64  `json:"at"`
}

type OrchestratorOpen struct {
	Host, Session string
	Credential    string
}

func OrchestratorPrincipal(authoriser, host, session string) string {
	sum := sha256.Sum256([]byte(host + "\x00" + session))
	return orchestratorPrefix + authoriser + ":" + hex.EncodeToString(sum[:6])
}

func IsOrchestratorSession(principal string) bool {
	return strings.HasPrefix(principal, orchestratorPrefix)
}

func (s *State) PersonSignIn(actor string) bool {
	p, ok := s.Authority[actor]
	return ok && p.Person && slices.ContainsFunc(OrchestratorSignInRoles, func(r string) bool { return slices.Contains(p.Roles, r) })
}

func (s *State) OrchestratorSessions(now int64) []OrchestratorSession {
	var out []OrchestratorSession
	for _, id := range slices.Sorted(maps.Keys(s.Orchestrators)) {
		if o := s.Orchestrators[id]; o.Live(now) {
			out = append(out, *o)
		}
	}
	return out
}

func (s *State) PersonOrchestratorLive(now int64) bool {
	for _, o := range s.Orchestrators {
		if o.Live(now) && o.Person != "" {
			return true
		}
	}
	return false
}

func (s *State) OrchestratorLapsed(actor string, now int64) error {
	o, ok := s.Orchestrators[actor]
	switch {
	case !ok && IsOrchestratorSession(actor):
		return fmt.Errorf("orchestrator session %s is closed", actor)
	case ok && !o.Live(now):
		return fmt.Errorf("orchestrator session %s lapsed at %s", actor, time.UnixMilli(o.Until).UTC().Format(time.RFC3339))
	}
	return nil
}

func (s *State) AllocatedHost(now int64) string {
	a := s.OrchestratorAllocation
	if a == nil || s.PersonOrchestratorLive(now) {
		return ""
	}
	return a.Host
}

func (s *State) allocatedTo(actor, host string) bool {
	a := s.OrchestratorAllocation
	return a != nil && a.Host == host && a.Worker == actor
}

func validCredential(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func (f *Factory) OpenOrchestrator(actor string, req OrchestratorOpen) (OrchestratorSession, error) {
	var out OrchestratorSession
	now := f.now().UnixMilli()
	if req.Credential != "" && (!validCredential(req.Credential) || f.Dir == "") {
		return out, errors.New("this hub keeps no orchestrator session credentials")
	}
	err := f.update(func(s *State) error {
		host := strings.TrimSpace(req.Host)
		if host == "" {
			return errors.New("orchestrator.open names no host")
		}
		o := &OrchestratorSession{Host: host, Opened: now, Until: now + OrchestratorLive.Milliseconds()}
		switch {
		case s.PersonSignIn(actor):
			o.Person, o.Session = actor, req.Session
			o.Principal = OrchestratorPrincipal(actor, host, req.Session)
		case s.allocatedTo(actor, host) && !s.PersonOrchestratorLive(now) && kernel.Require(s.Authority, actor, DriverRole) == nil:
			o.Worker, o.Session = actor, workerSession
			o.Principal = OrchestratorPrincipal(actor, host, workerSession)
		default:
			return s.openRefusal(actor, host, now)
		}
		if p, ok := s.Authority[o.Principal]; ok && (p.Person || s.Orchestrators[o.Principal] == nil) {
			return fmt.Errorf("principal %s is already declared and is not an orchestrator session", o.Principal)
		}
		if prev := s.Orchestrators[o.Principal]; prev.Live(now) {
			o.Opened = prev.Opened
		}
		if req.Credential != "" {
			if err := publishOnce(filepath.Join(f.Dir, OrchestratorCredentialDir, req.Credential), []byte(o.Principal)); err != nil {
				return err
			}
		}
		if s.Orchestrators == nil {
			s.Orchestrators = map[string]*OrchestratorSession{}
		}
		if s.Authority == nil {
			s.Authority = kernel.Authority{}
		}
		s.Orchestrators[o.Principal] = o
		s.Authority[o.Principal] = kernel.Principal{Roles: []string{OrchestratorRole}}
		s.record(actor, OpOrchestratorOpen, o.Principal, "", mustJSON(o.evidence()))
		if o.Person != "" {
			s.releaseAllocation(actor, "the orchestrator session "+o.Principal+" of person "+actor+" on "+host+" is live", now)
		}
		out = *o
		return nil
	})
	return out, err
}

func (s *State) openRefusal(actor, host string, now int64) error {
	p, ok := s.Authority[actor]
	switch {
	case !ok:
		return fmt.Errorf("principal %q is not declared; an orchestrator session is opened by a person with role %s signed in", actor, strings.Join(OrchestratorSignInRoles, " or "))
	case p.Person:
		return fmt.Errorf("person %q holds neither role %s, so their sign-in opens no orchestrator session", actor, strings.Join(OrchestratorSignInRoles, " nor "))
	case s.OrchestratorAllocation == nil || s.PersonOrchestratorLive(now):
		return fmt.Errorf("principal %q is an agent and the hub has allocated the orchestrator role to no worker: an orchestrator session is opened by a person with role %s signed in", actor, strings.Join(OrchestratorSignInRoles, " or "))
	}
	a := s.OrchestratorAllocation
	return fmt.Errorf("the orchestrator role is allocated to worker %s on %s, not to %s on %s", a.Worker, a.Host, actor, host)
}

func (f *Factory) RenewOrchestrator(actor string) (OrchestratorSession, error) {
	var out OrchestratorSession
	now := f.now().UnixMilli()
	err := f.update(func(s *State) error {
		o := s.Orchestrators[actor]
		if !o.Live(now) {
			if err := s.OrchestratorLapsed(actor, now); err != nil {
				return err
			}
			return fmt.Errorf("principal %q holds no orchestrator session", actor)
		}
		if o.Worker != "" && (!s.allocatedTo(o.Worker, o.Host) || s.PersonOrchestratorLive(now)) {
			return fmt.Errorf("the orchestrator role is no longer allocated to worker %s on %s", o.Worker, o.Host)
		}
		o.Until = now + OrchestratorLive.Milliseconds()
		s.record(actor, OpOrchestratorRenew, actor, "", mustJSON(o.evidence()))
		out = *o
		return nil
	})
	return out, err
}

func (f *Factory) CloseOrchestrator(actor, principal string) error {
	err := f.update(func(s *State) error {
		o := s.Orchestrators[principal]
		if o == nil {
			return errUnchanged
		}
		if actor != principal && actor != o.Person && actor != o.Worker && !s.ownerPerson(actor) {
			return fmt.Errorf("principal %q may not close orchestrator session %s: only the session, the person whose sign-in opened it, its worker or an owner closes it", actor, principal)
		}
		f.endOrchestrator(s, actor, OpOrchestratorClose, o)
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

func (f *Factory) endOrchestrator(s *State, actor, op string, o *OrchestratorSession) {
	delete(s.Orchestrators, o.Principal)
	if len(s.Orchestrators) == 0 {
		s.Orchestrators = nil
	}
	if p, ok := s.Authority[o.Principal]; ok && !p.Person {
		delete(s.Authority, o.Principal)
	}
	f.forgetCredentials(o.Principal)
	s.record(actor, op, o.Principal, "", mustJSON(o.evidence()))
}

func (f *Factory) forgetCredentials(principal string) {
	if f.Dir == "" {
		return
	}
	dir := filepath.Join(f.Dir, OrchestratorCredentialDir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if b, err := os.ReadFile(path); err == nil && string(b) == principal {
			_ = os.Remove(path)
		}
	}
}

func (s *State) releaseAllocation(actor, why string, now int64) bool {
	a := s.OrchestratorAllocation
	if a == nil {
		return false
	}
	s.OrchestratorAllocation = nil
	s.record(actor, OpOrchestratorRelease, a.Host, "", mustJSON(map[string]any{"host": a.Host, "worker": a.Worker, "why": why}))
	return true
}

func (s *State) OrchestratorSweepDue(now int64) bool {
	for _, o := range s.Orchestrators {
		if !o.Live(now) || o.Worker != "" && !s.allocatedTo(o.Worker, o.Host) {
			return true
		}
	}
	a := s.OrchestratorAllocation
	if s.PersonOrchestratorLive(now) {
		return a != nil
	}
	if a == nil {
		return s.allocationCandidate(now) != nil
	}
	return !s.Drivers[a.Host].live(now)
}

func (s *State) allocationCandidate(now int64) *DriverReport {
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		r := s.Drivers[host]
		if r.live(now) && r.Holder != "" && kernel.Require(s.Authority, r.Holder, DriverRole) == nil {
			return r
		}
	}
	return nil
}

func (f *Factory) SweepOrchestrators(actor string) (*OrchestratorAllocation, error) {
	var out *OrchestratorAllocation
	now := f.now().UnixMilli()
	err := f.update(func(s *State) error {
		if err := kernel.Require(s.Authority, actor, DriverRole); err != nil {
			return fmt.Errorf("orchestrator.sweep is the driver's act: %w", err)
		}
		changed := false
		for _, id := range slices.Sorted(maps.Keys(s.Orchestrators)) {
			o := s.Orchestrators[id]
			switch {
			case !o.Live(now):
				f.endOrchestrator(s, actor, OpOrchestratorExpired, o)
				changed = true
			case o.Worker != "" && (!s.allocatedTo(o.Worker, o.Host) || s.PersonOrchestratorLive(now)):
				f.endOrchestrator(s, actor, OpOrchestratorClose, o)
				changed = true
			}
		}
		a := s.OrchestratorAllocation
		switch {
		case a != nil && s.PersonOrchestratorLive(now):
			changed = s.releaseAllocation(actor, "a person's orchestrator session is live", now) || changed
		case a != nil && !s.Drivers[a.Host].live(now):
			changed = s.releaseAllocation(actor, "worker host "+a.Host+" stopped reporting", now) || changed
		}
		for _, o := range s.Orchestrators {
			if o.Worker != "" && !s.allocatedTo(o.Worker, o.Host) {
				f.endOrchestrator(s, actor, OpOrchestratorClose, o)
				changed = true
			}
		}
		if s.OrchestratorAllocation == nil && !s.PersonOrchestratorLive(now) {
			if r := s.allocationCandidate(now); r != nil {
				s.OrchestratorAllocation = &OrchestratorAllocation{Host: r.Host, Worker: r.Holder, At: now}
				s.record(actor, OpOrchestratorAllocate, r.Host, "", mustJSON(map[string]any{"host": r.Host, "worker": r.Holder,
					"why": "no person-signed-in orchestrator session is live"}))
				changed = true
			}
		}
		out = s.OrchestratorAllocation
		if !changed {
			return errUnchanged
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return out, err
}
