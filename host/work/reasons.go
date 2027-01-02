package work

import (
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const ReasonsFile = "reasons.json"

type Reason struct {
	Item     string
	Gate     string      `json:",omitempty"`
	Part     int         `json:",omitempty"`
	Visit    int         `json:",omitempty"`
	Attempt  int         `json:",omitempty"`
	Kind     engine.Kind `json:",omitempty"`
	Revision string      `json:",omitempty"`
	Why      string
	Full     bool `json:",omitempty"`
}

func (r Reason) IsOf(a engine.Action) bool {
	return factory.Piece{Item: r.Item, Gate: r.Gate, Part: r.Part} == PieceOf(a) && factory.PieceNow{Visit: r.Visit, Attempt: r.Attempt, Kind: r.Kind, Revision: r.Revision} == NowOf(a)
}

type reasons struct {
	mu   sync.Mutex
	kept map[factory.Piece]Reason
}

func (r *reasons) Notes(f *factory.Factory, a engine.Action, why string, full bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, now := PieceOf(a), Reason{a.Item, a.Gate, a.Part, a.Visit, a.Attempt, a.Kind, a.Revision.ID, factory.Veil(why), full}
	was, had := r.kept[p]
	if why == "" && !had || had && was == now {
		return
	}
	if r.kept == nil {
		r.kept = map[factory.Piece]Reason{}
	}
	if r.kept[p] = now; why == "" {
		delete(r.kept, p)
	}
	r.write(f)
}

func (r *reasons) forgets(f *Factory) {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := len(r.kept)
	for p := range r.kept {
		if _, over := f.Ended(p.Item); over {
			delete(r.kept, p)
		}
	}
	if len(r.kept) != before {
		r.write(f.Base())
	}
}

func (r *reasons) write(f *factory.Factory) {
	all := make([]Reason, 0, len(r.kept))
	for _, one := range r.kept {
		all = append(all, one)
	}
	slices.SortFunc(all, func(a, b Reason) int {
		return cmp.Or(strings.Compare(a.Item, b.Item), strings.Compare(a.Gate, b.Gate), cmp.Compare(a.Part, b.Part))
	})
	text, err := json.Marshal(all)
	if err == nil {
		err = factory.ReplaceFile(f.Runtime(ReasonsFile), string(text))
	}
	if err != nil {
		f.Say("the reasons for which work waits are not kept for satelle status: " + err.Error())
	}
}

func (f *Factory) KeptReasons() (all []Reason) {
	if data, err := os.ReadFile(f.Runtime(ReasonsFile)); err == nil {
		json.Unmarshal(data, &all)
	}
	return all
}
