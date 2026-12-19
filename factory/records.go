package factory

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpAttach   = "attach"
	OpCheckout = "checkout"
)

type Record struct {
	Station string
	Name    string
	SHA256  string
	Epoch   uint64
	Seq     uint64
}

var recordName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

func ValidRecordName(name string) bool { return recordName.MatchString(name) }

func (f *Factory) RecordCheckout(actor, id string, epoch uint64, revision string) error {
	return f.update(func(s *State) error {
		it, err := s.heldOrDispatched(actor, id, epoch, f.now().UnixMilli())
		if err != nil {
			return err
		}
		if err := s.recordStation(it); err != nil {
			return err
		}
		if !revisionShape.MatchString(revision) {
			return fmt.Errorf("the checkout of %s names no commit of its member's main (got %q)", it.ID, revision)
		}
		it.Git.Checkout = revision
		s.recordEpoch(actor, OpCheckout, it.ID, it.Station, epoch, mustJSON(map[string]any{"epoch": epoch, "revision": revision}))
		return nil
	})
}

func (f *Factory) Attach(actor, id string, epoch uint64, name, sum string) (Record, error) {
	var r Record
	err := f.update(func(s *State) error {
		r = Record{}
		it, err := s.held(actor, id, epoch, f.now().UnixMilli())
		if err != nil {
			return err
		}
		if err := s.recordStation(it); err != nil {
			return err
		}
		if !ValidRecordName(name) {
			return fmt.Errorf("record name %q is not a lowercase name of letters, digits and hyphens", name)
		}
		if !ValidBlobDigest(sum) {
			return fmt.Errorf("record %s: %q is not a blob digest", name, sum)
		}
		s.recordEpoch(actor, OpAttach, it.ID, it.Station, epoch, mustJSON(map[string]any{"epoch": epoch, "name": name, "sha256": sum}))
		r = Record{Station: it.Station, Name: name, SHA256: sum, Epoch: epoch, Seq: s.Sequence}
		it.Records = slices.DeleteFunc(it.Records, func(x Record) bool { return x.Station == r.Station && x.Name == r.Name && x.Epoch == r.Epoch })
		it.Records = append(it.Records, r)
		return nil
	})
	return r, err
}

func (s *State) recordStation(it *Item) error {
	st, ok := s.stationOf(it)
	switch {
	case !ok:
		return fmt.Errorf("%s is at %s/%s, which the applied policy does not declare", it.ID, it.Workflow, it.Station)
	case !st.PresentsRecords():
		return fmt.Errorf("station %s writes the tree: its work is presented as a pushed revision, not as records", it.Station)
	}
	return nil
}

func (s *State) Attached(id, station string, epoch uint64) []Record {
	it := s.Items[id]
	if it == nil {
		return nil
	}
	var out []Record
	for _, r := range it.Records {
		if r.Station == station && r.Epoch == epoch {
			out = append(out, r)
		}
	}
	return out
}

func (s *State) PresentedRecords(id string) ([]Record, bool) {
	p, ok := s.PresentedRevision(id)
	if !ok || p.Revision != "" {
		return nil, false
	}
	return s.Attached(id, p.Station, p.Epoch), true
}

func (s *State) presentRecords(actor string, it *Item, st kernel.Station, epoch uint64, revision string) (Presentation, error) {
	if revision != "" {
		return Presentation{}, fmt.Errorf("station %s declares no worktree: it presents its attached records, not a revision (%s)", it.Station, short(revision))
	}
	if it.Git == nil || it.Git.Checkout == "" {
		return Presentation{}, fmt.Errorf("%s has no recorded checkout at %s, so what its records were made from is unknown", it.ID, it.Station)
	}
	records := s.Attached(it.ID, it.Station, epoch)
	var missing []string
	for _, name := range st.Outputs {
		if !slices.ContainsFunc(records, func(r Record) bool { return r.Name == name }) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return Presentation{}, fmt.Errorf("station %s requires the records %s, and this session attached no %s; satelle attach NAME FILE first; the lease is kept",
			it.Station, strings.Join(st.Outputs, ", "), strings.Join(missing, ", "))
	}
	p := Presentation{Station: it.Station, Base: it.Git.Checkout, Policy: s.Policy.Revision, By: actor, Epoch: epoch}
	names := make([]map[string]string, 0, len(records))
	for _, r := range records {
		names = append(names, map[string]string{"name": r.Name, "sha256": r.SHA256})
	}
	s.recordEpoch(actor, OpPresent, it.ID, it.Station, epoch, mustJSON(map[string]any{
		"epoch": epoch, "base": p.Base, "policy": p.Policy, "records": names}))
	p.Seq = s.Sequence
	return p, nil
}
