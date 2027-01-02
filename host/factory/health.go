package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Question   = "The verdict is passed. The reason is ok."
	brief      = 300
	ChecksFile = "agents.json"
)

type Slowly struct {
	At  time.Time
	Why string
}

func (s Slowly) Error() string { return s.Why }

func Short(text string) string {
	text = strings.Join(strings.FieldsFunc(Veil(text), func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if long := []rune(text); len(long) > brief {
		return string(long[:brief])
	}
	return text
}

type Lately = offers.Lately

func (f *Factory) Results() (map[string]Lately, error) {
	kept := map[string]Lately{}
	data, err := os.ReadFile(f.Runtime(ChecksFile))
	if errors.Is(err, os.ErrNotExist) {
		return kept, nil
	}
	if err == nil && json.Unmarshal(data, &kept) != nil {
		kept = map[string]Lately{}
	}
	return kept, err
}

func ResultOf(name string, a Agent, r engine.Report, now time.Time) cloud.Agent {
	n := cloud.Agent{Name: name, Program: a.Program, Model: a.Model, Effort: a.Effort, State: cloud.Failing, Reason: Short(r.Reason), Checked: now}
	switch {
	case r.Limit != nil:
		n.State, n.Until = cloud.AtLimit, r.Limit.Until
	case r.Verdict == engine.Passed:
		n.State, n.Reason = cloud.Working, ""
	}
	return n
}

func (a Agent) Interval(state string) time.Duration {
	switch {
	case a.Check != 0:
		return time.Duration(a.Check)
	case state == cloud.Failing:
		return AgentBad
	}
	return AgentGood
}

func (a Agent) AgainAfter() time.Duration { return time.Duration(cmp.Or(a.Again, a.Limit)) }

func (a Agent) Is(kept cloud.Agent) bool { return kept.Program == a.Program && kept.Model == a.Model }

func (a Agent) Counts(kept cloud.Agent) bool {
	return a.Is(kept) && (kept.Effort == a.Effort || kept.State == cloud.AtLimit)
}

func StateOf(name string, a Agent, kept cloud.Agent, limit engine.Limit, now time.Time) cloud.Agent {
	n := cloud.Agent{Name: name, Program: a.Program, Model: a.Model, Effort: a.Effort, Change: a.instead(), Fallback: a.Fallback, State: cloud.Unchecked}
	if a.Counts(kept) {
		n.Checked = kept.Checked
		fresh := kept.Until
		if kept.State != cloud.AtLimit {
			fresh = kept.Checked.Add(2*a.Interval(kept.State) + time.Duration(a.Limit))
		}
		if now.Before(fresh) {
			n.State, n.Reason, n.Until = kept.State, kept.Reason, kept.Until
		}
	}
	if limit.Until.After(now) && limit.Until.After(n.Until) {
		n.State, n.Reason, n.Until = cloud.AtLimit, Short(limit.Reason), limit.Until
	}
	return n
}

func (f *Factory) OnlyAsker(name string) (done func()) {
	found, _ := f.questions.LoadOrStore(name, &sync.Mutex{})
	found.(*sync.Mutex).Lock()
	return found.(*sync.Mutex).Unlock
}

type Health struct {
	ID      int64
	Host    string
	Agent   string
	Program string
	Model   string
	State   string
	Until   time.Time `json:",omitzero"`
	Reason  string    `json:",omitempty"`
}

type Spot struct {
	ID    int64
	Agent string
}

type Told struct {
	Last uint64
	Of   map[Spot]Health
	At   map[Spot]time.Time
}

func (t *Told) Read(events []ledger.Event) error {
	if t.Of == nil {
		t.Of, t.At = map[Spot]Health{}, map[Spot]time.Time{}
	}
	for _, e := range events {
		if e.Operation == OpChecked {
			var said Health
			if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
				return err
			}
			at := Spot{said.ID, said.Agent}
			t.Of[at] = said
			t.At[at], _ = time.Parse(time.RFC3339Nano, e.At)
		}
		t.Last = e.Sequence
	}
	return nil
}

func (f *Factory) ToldNow() (now Told, err error) {
	if kept := f.SaidAt.Load(); kept != nil {
		now = Told{kept.Last, maps.Clone(kept.Of), maps.Clone(kept.At)}
	}
	last, err := f.Store.Last()
	if err != nil {
		return Told{}, err
	}
	events, err := f.Store.did(OpChecked, now.Last)
	if err != nil {
		return Told{}, err
	}
	err = now.Read(events)
	now.Last = last
	return now, err
}

const OpChecked = "host.checked"
