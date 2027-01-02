package host

import (
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/engine"
)

const reasonsFile = "reasons.json"

type reason struct {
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

func (r reason) isOf(a engine.Action) bool {
	return piece{r.Item, r.Gate, r.Part} == pieceOf(a) && pieceNow{r.Visit, r.Attempt, r.Kind, r.Revision} == nowOf(a)
}

type reasons struct {
	mu   sync.Mutex
	kept map[piece]reason
}

func (r *reasons) notes(f *Factory, a engine.Action, why string, full bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, now := pieceOf(a), reason{a.Item, a.Gate, a.Part, a.Visit, a.Attempt, a.Kind, a.Revision.ID, veil(why), full}
	was, had := r.kept[p]
	if why == "" && !had || had && was == now {
		return
	}
	if r.kept == nil {
		r.kept = map[piece]reason{}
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
		if _, over := f.ended(p.item); over {
			delete(r.kept, p)
		}
	}
	if len(r.kept) != before {
		r.write(f)
	}
}

func (r *reasons) write(f *Factory) {
	all := make([]reason, 0, len(r.kept))
	for _, one := range r.kept {
		all = append(all, one)
	}
	slices.SortFunc(all, func(a, b reason) int {
		return cmp.Or(strings.Compare(a.Item, b.Item), strings.Compare(a.Gate, b.Gate), cmp.Compare(a.Part, b.Part))
	})
	text, err := json.Marshal(all)
	if err == nil {
		err = replaceFile(f.runtime(reasonsFile), string(text))
	}
	if err != nil {
		f.tell("the reasons for which work waits are not kept for satelle status: " + err.Error())
	}
}

func (f *Factory) keptReasons() (all []reason) {
	if data, err := os.ReadFile(f.runtime(reasonsFile)); err == nil {
		json.Unmarshal(data, &all)
	}
	return all
}
