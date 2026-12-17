package factory

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// A driver that upgrades itself (SPEC 22.1 decision 5): a post-land station
// declaring settle = "upgrade" records the digest of the executable its
// install command installed and the candidate waits there, in flight, until
// the driver running that executable proves it healthy (driver.upgraded,
// which moves the candidate to its next station) or the service's guard
// restores the previous build (driver.rolled-back, a fault with cause
// upgrade that holds the candidate at the station with the evidence). An
// upgrade never recorded within the infrastructure bound (WaitBound) holds
// the candidate as infrastructure naming the digest.

const (
	// OpDriverUpgraded records a re-executed driver that completed its
	// health window on the build it was upgraded to.
	OpDriverUpgraded = "driver.upgraded"
	// OpDriverRolledBack records a build the service's guard replaced by the
	// previous one, recorded by the restored driver.
	OpDriverRolledBack = "driver.rolled-back"
	// UpgradeCause is the cause of a rolled-back upgrade's fault and hold.
	UpgradeCause = "upgrade"
)

// digestShape is an executable's SHA-256, as driver.Digest gives it.
var digestShape = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Upgrade is what the driver reports of one binary upgrade: the host it
// ran on, the digests it went from and to, the commit the new build was
// built from, the candidate whose install step installed it and, for a
// rollback, the exit status the service reported for the new build.
type Upgrade struct {
	Host      string `json:"host,omitempty"`
	From      string `json:"from"`
	To        string `json:"to"`
	Commit    string `json:"commit,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Status    string `json:"status,omitempty"`
}

// Awaiting is the candidate awaiting the upgrade to digest (nil if none).
func (s *State) Awaiting(digest string) *Item {
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if it := s.Items[id]; it.Train != nil && it.Train.Upgrade != nil && it.Train.Upgrade.Digest == digest {
			return it
		}
	}
	return nil
}

func (u Upgrade) check() error {
	if !digestShape.MatchString(u.To) || u.From != "" && !digestShape.MatchString(u.From) {
		return fmt.Errorf("an upgrade names the SHA-256 digests of the executables it went from and to (got %q -> %q)", u.From, u.To)
	}
	return nil
}

// awaitingOf is the candidate u settles: the one it names, when that one
// awaits u.To, else whichever awaits it.
func (s *State) awaitingOf(u Upgrade) *Item {
	if it := s.Items[u.Candidate]; it != nil && it.Train != nil && it.Train.Upgrade != nil && it.Train.Upgrade.Digest == u.To {
		return it
	}
	return s.Awaiting(u.To)
}

// Upgraded records driver.upgraded: the build u.To completed its health
// window. The candidate awaiting that digest moves to its station's next
// (done at the terminal station, its lease cleared).
func (f *Factory) Upgraded(actor string, u Upgrade) error {
	if err := u.check(); err != nil {
		return err
	}
	return f.update(func(s *State) error {
		if err := s.trainDriver(actor); err != nil {
			return err
		}
		it := s.awaitingOf(u)
		ev := map[string]any{"host": u.Host, "from": u.From, "to": u.To, "commit": u.Commit, "candidate": u.Candidate}
		if it == nil {
			s.record(actor, OpDriverUpgraded, u.Candidate, "", mustJSON(ev))
			return nil
		}
		ev["candidate"] = it.ID
		s.record(actor, OpDriverUpgraded, it.ID, it.Station, mustJSON(ev))
		it.Train.Upgrade = nil
		flow, ok := s.Policy.Workflow(it.Workflow)
		if !ok || !active(it) || it.Hold != nil {
			return nil // held or finished meanwhile: the record stands, nothing moves
		}
		if err := s.advance(it, flow, it.Train.Landed, s.Policy.Revision); err != nil {
			return err
		}
		if it.Done {
			it.Lease = nil
		}
		return nil
	})
}

// RolledBack records driver.rolled-back: the service's guard replaced the
// build u.To by the previous one, which records this. The candidate
// awaiting that digest gets a fault with cause upgrade (a repeat raises a
// correction, as any classified fault does) and holds at its station with
// the evidence; its landing stands.
func (f *Factory) RolledBack(actor string, u Upgrade) error {
	if err := u.check(); err != nil {
		return err
	}
	return f.update(func(s *State) error {
		if err := s.trainDriver(actor); err != nil {
			return err
		}
		it := s.awaitingOf(u)
		ev := map[string]any{"host": u.Host, "from": u.From, "to": u.To, "commit": u.Commit, "candidate": u.Candidate,
			"status": cmp.Or(u.Status, "unknown")}
		if it == nil {
			s.record(actor, OpDriverRolledBack, u.Candidate, "", mustJSON(ev))
			return nil
		}
		ev["candidate"] = it.ID
		s.record(actor, OpDriverRolledBack, it.ID, it.Station, mustJSON(ev))
		it.Train.Upgrade = nil
		if !active(it) || it.Hold != nil {
			return nil
		}
		why := fmt.Sprintf("the build %.12s installed at %s was rolled back to %.12s by the service's guard (exit status %s); the landing stands",
			u.To, it.Station, u.From, cmp.Or(u.Status, "unknown"))
		if _, err := s.fault(actor, it, FaultReport{Gate: it.Station, Cause: UpgradeCause, Evidence: mustJSON(ev),
			Findings: []string{"upgrade-rolled-back"}}); err != nil {
			return err
		}
		return s.trainHold(it, UpgradeCause, TrainStep{Why: why})
	})
}

// HoldOverdueUpgrade holds a candidate whose upgrade was not settled within
// the infrastructure bound (WaitBound) since its install step, as
// infrastructure naming the digest. It reports whether it held; a candidate
// not awaiting an upgrade, or still within the bound, is left alone.
func (f *Factory) HoldOverdueUpgrade(actor, id string) (bool, error) {
	held := false
	err := f.update(func(s *State) error {
		held = false // a stale-head retry starts over (transact)
		if err := s.trainDriver(actor); err != nil {
			return err
		}
		it := s.Items[id]
		if it == nil || it.Train == nil || it.Train.Upgrade == nil || !active(it) || it.Hold != nil {
			return errUnchanged
		}
		u := it.Train.Upgrade
		since := time.UnixMilli(u.Since)
		if f.now().Sub(since) < WaitBound {
			return errUnchanged
		}
		it.Train.Upgrade = nil
		why := fmt.Sprintf("the upgrade to %s installed at %s on %s was neither recorded upgraded nor rolled back within %s: the driver never re-executed into it (is [driver] reload = [\"binary\"] in force, and serve running from the installed path?)",
			u.Digest, it.Station, since.UTC().Format(time.RFC3339), WaitBound)
		held = true
		return s.trainHold(it, "infrastructure", TrainStep{Why: why, Findings: []Finding{{ID: "upgrade-awaited", Text: "awaited " + u.Digest}}})
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return held, err
}

// SettlesOnUpgrade reports whether station st waits for the upgrade its
// command installs.
func SettlesOnUpgrade(st kernel.Station) bool { return st.Settle == kernel.SettleUpgrade }
