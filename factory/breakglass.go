package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	OpBreakGlassOpen  = "breakglass.open"
	OpBreakGlassClose = "breakglass.close"
)

type BreakGlass struct {
	ID     string `json:"id"`
	Person string `json:"person"`
	Why    string `json:"why"`
	Since  string `json:"since"`
	Until  string `json:"until"`
	Closed string `json:"closed,omitempty"`
}

func (b BreakGlass) Line() string {
	return fmt.Sprintf("BREAK-GLASS %s open by %s since %s until %s: %s; hooks allow out-of-scope acts and record each one naming it", b.ID, b.Person, b.Since, b.Until, b.Why)
}

func breakGlassUntil(e Event) (time.Time, bool) {
	var b BreakGlass
	if json.Unmarshal([]byte(e.Evidence), &b) != nil {
		return time.Time{}, false
	}
	until, err := time.Parse(time.RFC3339, b.Until)
	return until, err == nil
}

func (s *State) BreakGlassAt(now time.Time) *BreakGlass {
	var open *BreakGlass
	for _, e := range s.PinnedEvents(OpBreakGlassOpen, OpBreakGlassClose) {
		if !s.ownerPerson(e.Actor) {
			continue
		}
		var b BreakGlass
		if json.Unmarshal([]byte(e.Evidence), &b) != nil {
			continue
		}
		switch e.Operation {
		case OpBreakGlassOpen:
			open = &b
		case OpBreakGlassClose:
			if open != nil && open.ID == b.ID {
				open = nil
			}
		}
	}
	if open == nil {
		return nil
	}
	if until, err := time.Parse(time.RFC3339, open.Until); err != nil || !now.Before(until) {
		return nil
	}
	return open
}

func (f *Factory) OpenBreakGlass(actor, why string, d time.Duration) (BreakGlass, error) {
	why = strings.TrimSpace(why)
	now := f.now().UTC()
	var out BreakGlass
	err := f.update(func(s *State) error {
		if err := requirePerson(s.Authority, actor, OwnerRole, "opening a break-glass"); err != nil {
			return err
		}
		if why == "" {
			return errors.New("a break-glass needs --why REASON")
		}
		if d <= 0 {
			return fmt.Errorf("a break-glass lasts more than 0, not %s", d)
		}
		if s.Policy != nil && s.Policy.BreakGlassMax != "" {
			limit, err := time.ParseDuration(s.Policy.BreakGlassMax)
			if err != nil || d > limit {
				return fmt.Errorf("a break-glass lasts at most %s, the applied policy's [breakglass] max_duration, not %s", s.Policy.BreakGlassMax, d)
			}
		}
		if live := s.BreakGlassAt(now); live != nil {
			return fmt.Errorf("break-glass %s is already open until %s; satelle breakglass close first", live.ID, live.Until)
		}
		seq, _ := s.Head()
		out = BreakGlass{ID: fmt.Sprintf("bg-%d", seq+1), Person: actor, Why: why,
			Since: now.Format(time.RFC3339), Until: now.Add(d).Format(time.RFC3339)}
		s.record(actor, OpBreakGlassOpen, out.ID, "", mustJSON(out))
		return nil
	})
	return out, err
}

func (f *Factory) CloseBreakGlass(actor string) (BreakGlass, error) {
	now := f.now().UTC()
	var out BreakGlass
	err := f.update(func(s *State) error {
		if err := requirePerson(s.Authority, actor, OwnerRole, "closing a break-glass"); err != nil {
			return err
		}
		live := s.BreakGlassAt(now)
		if live == nil {
			return errors.New("no break-glass is open")
		}
		out = *live
		out.Closed = now.Format(time.RFC3339)
		s.record(actor, OpBreakGlassClose, out.ID, "", mustJSON(out))
		return nil
	})
	return out, err
}
