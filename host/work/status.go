package work

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

type (
	Action   = query.StatusAction
	Load     = query.Load
	Parallel = query.Parallel
	Unpassed = query.Unpassed
	Strayed  = query.Strayed
)

type Status struct {
	Name         string
	Version      string
	Serves       string `json:",omitempty"`
	Applied      string
	Commit       engine.Commit
	Brought      engine.Brought `json:",omitzero"`
	Applies      string         `json:",omitempty"`
	Newer        string         `json:",omitempty"`
	Serving      bool
	Change       *factory.Change `json:",omitempty"`
	Items        int
	Held         []engine.Held `json:",omitempty"`
	Runs         []factory.Line
	Places       []factory.Line
	Waits        []factory.Line
	Actions      []Action         `json:",omitempty"`
	Troubles     []engine.Trouble `json:",omitempty"`
	Person       []factory.Line
	Orchestrator []factory.Line
	OnHold       []factory.Line
	Queues       []factory.Line
	Load         []Load
	Agents       []cloud.Agent
	Machine      *cloud.Load      `json:",omitempty"`
	Stories      *factory.Stories `json:",omitempty"`
	Type         string           `json:",omitempty"`
	HeavyGates   int              `json:",omitempty"`
	Tags         []string         `json:",omitempty"`
	CanRun       *factory.CanRun  `json:",omitempty"`
	Offers       []string         `json:",omitempty"`
	Intake       *engine.Intake   `json:",omitempty"`
	Waiting      []engine.Waited  `json:",omitempty"`
	Next         *engine.Next     `json:",omitempty"`
	Progress     engine.Progress
	Views        []engine.View       `json:",omitempty"`
	Joined       *factory.Joined     `json:",omitempty"`
	Shared       *Shared             `json:",omitempty"`
	RunMemory    *factory.RunMemory  `json:",omitempty"`
	Service      *factory.Service    `json:",omitempty"`
	Unread       string              `json:",omitempty"`
	Replaced     string              `json:",omitempty"`
	Others       []factory.Line      `json:",omitempty"`
	Lacks        []cloud.Lack        `json:",omitempty"`
	Parallel     *Parallel           `json:",omitempty"`
	Unpassed     []Unpassed          `json:",omitempty"`
	Settings     []factory.Setting   `json:",omitempty"`
	Unheard      []factory.Unheard   `json:",omitempty"`
	Unbrought    []factory.Unbrought `json:",omitempty"`
	Messages     []factory.Line      `json:",omitempty"`
	Past         *Strayed            `json:",omitempty"`

	EndedSettings []engine.EndedSettings `json:",omitempty"`

	Wishes []engine.Unanswered `json:",omitempty"`

	Asks []engine.Asked `json:",omitempty"`

	Exceptions []engine.Exception `json:",omitempty"`

	KeptFrom []factory.Line `json:",omitempty"`

	Attached []factory.Attachments `json:",omitempty"`

	Schedules []engine.Scheduled `json:",omitempty"`

	Session *Orchestrates `json:",omitempty"`

	Pool *factory.PoolStatus `json:",omitempty"`
}

func (s *Status) Takes(of *query.Status) {
	s.Applied, s.Commit, s.Brought, s.Applies, s.Held = of.Applied, of.Commit, of.Brought, of.Applies, of.Held
	s.Runs, s.Places, s.Waits, s.Actions, s.Troubles = of.Runs, of.Places, of.Waits, of.Actions, of.Troubles
	s.Person, s.Orchestrator, s.OnHold, s.Queues, s.Load = of.Person, of.Orchestrator, of.OnHold, of.Queues, of.Load
	s.Intake, s.Waiting, s.Next, s.Views, s.Others = of.Intake, of.Waiting, of.Next, of.Views, of.Others
	s.Parallel, s.Unpassed, s.Settings, s.Unheard, s.Messages = of.Parallel, of.Unpassed, of.Settings, of.Unheard, of.Messages
	s.EndedSettings = of.EndedSettings
	s.Past, s.Wishes, s.Asks, s.KeptFrom, s.Schedules = of.Past, of.Wishes, of.Asks, of.KeptFrom, of.Schedules
	s.Progress = of.Progress
}

func (f *Factory) Log(id string) ([]ledger.Event, error) {
	if id == "" {
		return f.Store.Read(0)
	}
	of, err := f.Store.About(id)
	if err == nil && f.Reads == nil {
		err = f.Book.Follow()
	}
	if err != nil {
		return nil, err
	}
	born, _, err := f.Book.Born(id)
	if err != nil {
		return nil, err
	}
	for _, story := range born.Stories {
		e, err := f.Store.Born(story)
		if err != nil {
			return nil, err
		}
		if takes := engine.TakenBy(e); takes != nil && slices.Contains(takes.Requests, id) {
			alone, err := json.Marshal(engine.Created{Reason: takes.Reason, Takes: &engine.Takes{Requests: []string{id}, Reason: takes.Reason}})
			if err != nil {
				return nil, err
			}
			e.Evidence = string(alone)
			of = append(of, e)
		}
	}
	slices.SortFunc(of, func(a, b ledger.Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
	return of, nil
}
