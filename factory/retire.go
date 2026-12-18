package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RetiredTo is durable even if the process loses the import acknowledgement.
// Never automatically reactivate an authority: the other writer may be live.
func (f *Factory) RetiredTo() (string, error) {
	b, err := os.ReadFile(filepath.Join(f.Dir, "RETIRED"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || len(b) == 0 {
		return "", fmt.Errorf("cannot verify retirement marker: %v", err)
	}
	return string(b), nil
}

// Retire prepares a consistent seed before disabling writes, under the same
// lock as every ledger and credential change. Retry only to the pinned URL.
func (f *Factory) Retire(actor, url string, prepare func(*State) error) error {
	return f.locked(false, func() error {
		if _, err := os.Lstat(filepath.Join(f.Dir, "replica")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot seed from a replica")
		}
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		if err := VerifyReplica(s); err != nil {
			return err
		}
		if err := requirePerson(s.Authority, actor, "owner", "hub seed"); err != nil {
			return err
		}
		target, err := f.RetiredTo()
		if err != nil {
			return err
		}
		if !s.Blank || url == "" || target != "" && url != target {
			return errors.New("seed requires an owned kernel ledger and a single destination")
		}
		if err := prepare(s); err != nil {
			return err
		}
		return publishOnce(filepath.Join(f.Dir, "RETIRED"), []byte(url))
	})
}

const OpHubSeeded = "hub.seeded"

const OpHubRetired = "hub.retired"

var ErrHostedRetired = errors.New("the hub retired this factory")

type Seeded struct {
	Hub       string   `json:"archived_hub"`
	Seq       uint64   `json:"archived_seq"`
	Hash      string   `json:"archived_hash"`
	Stories   []string `json:"archived_stories,omitempty"`
	Principal string   `json:"principal,omitempty"`
	GrantKind string   `json:"grant_kind,omitempty"`
	Host      string   `json:"host,omitempty"`
	Archive   string   `json:"archive,omitempty"`
}

type Retirement struct {
	Host string `json:"host"`
	Seq  uint64 `json:"seeded_seq"`
	Hash string `json:"seeded_hash"`
}

func SeedBookkeeping(op string) bool { return op == OpHubSeeded || op == OpSeal }

func HostedRetired(s *State) (Retirement, bool) {
	var r Retirement
	if s == nil || len(s.Events) == 0 {
		return r, false
	}
	last := s.Events[len(s.Events)-1]
	if last.Operation != OpHubRetired {
		return r, false
	}
	_ = json.Unmarshal([]byte(last.Evidence), &r)
	return r, true
}

func InitOnly(s *State) error {
	owner := false
	for i, e := range s.Events {
		switch {
		case i == 0 && e.Operation == "init", i > 0 && e.Operation == OpSeal:
			continue
		case i > 0 && !owner && e.Operation == "principal.add" && e.Subject == s.Events[0].Actor && s.Authority[e.Subject].Person:
			owner = true
			continue
		}
		return fmt.Errorf("the hub's ledger holds more than its init events: event %d is %s %s by %s", e.Sequence, e.Operation, e.Subject, e.Actor)
	}
	switch {
	case len(s.Events) == 0:
		return errors.New("the hub holds no ledger")
	case len(s.Items) != 0 || s.Policy != nil || len(s.Authority) != 1:
		return errors.New("the hub's ledger holds work beyond its init events")
	}
	return nil
}

var ErrBlankHoldsBlobs = errors.New("the hub's ledger holds blobs")

func (f *Factory) ReplaceBlank(swap func(blank *State) error) error {
	return f.serialized(func() error {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		if err := f.NeverSeeded(); err != nil {
			return err
		}
		if err := InitOnly(s); err != nil {
			return err
		}
		if held, err := f.HoldsBlobs(); err != nil {
			return err
		} else if held {
			return ErrBlankHoldsBlobs
		}
		return swap(s)
	})
}

func (f *Factory) serialized(run func() error) error {
	if f.Store == nil {
		return f.locked(false, run)
	}
	if x, ok := f.Store.(Serialized); ok {
		return x.Serialize(run)
	}
	return run()
}

func (f *Factory) RecordSeeded(actor string, archived Seeded) error {
	return f.update(func(s *State) error {
		if err := requirePerson(s.Authority, actor, "owner", "hub seed"); err != nil {
			return err
		}
		s.record(actor, OpHubSeeded, s.HubID, "", mustJSON(archived))
		s.leaveObservationsUnanchored()
		return nil
	})
}

func (f *Factory) RetireHosted(actor, hub string, seeded Head, host string) error {
	return f.update(func(s *State) error {
		if err := requirePerson(s.Authority, actor, "owner", "hub retire"); err != nil {
			return err
		}
		if strings.TrimSpace(host) == "" {
			return errors.New("hub retire names the host that restores the factory")
		}
		if hub != s.HubID {
			return fmt.Errorf("the seeded head names hub %s, this hub holds %s", hub, s.HubID)
		}
		if seeded.Seq == 0 || seeded.Seq > uint64(len(s.Events)) || s.Events[seeded.Seq-1].Hash != seeded.Hash {
			return fmt.Errorf("the hub's ledger does not hold the seeded head %d %s", seeded.Seq, seeded.Hash)
		}
		for _, e := range s.Events[seeded.Seq:] {
			if !SeedBookkeeping(e.Operation) {
				return fmt.Errorf("the hub recorded event %d (%s %s by %s) after the seeded head %d: its ledger is the factory's and the backup is evidence", e.Sequence, e.Operation, e.Subject, e.Actor, seeded.Seq)
			}
		}
		s.record(actor, OpHubRetired, s.HubID, "", mustJSON(Retirement{Host: host, Seq: seeded.Seq, Hash: seeded.Hash}))
		s.leaveObservationsUnanchored()
		return nil
	})
}
