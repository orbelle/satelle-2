package pages

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type FoundItem struct {
	Factories []ItemIn `json:"factories"`
	Only      string   `json:"only,omitempty"`
	Unread    []string `json:"unread,omitempty"`
	Says      string   `json:"says"`
}

type ItemIn struct {
	Factory string         `json:"factory"`
	Title   string         `json:"title"`
	Text    string         `json:"text"`
	Step    string         `json:"step"`
	Results []ItemResult   `json:"results,omitempty"`
	Log     []ledger.Event `json:"log,omitempty"`
	LeftOut string         `json:"left_out,omitempty"`
}

type ItemResult struct {
	Gate     string    `json:"gate"`
	JudgedBy string    `json:"judged_by"`
	Verdict  string    `json:"verdict"`
	Reason   string    `json:"reason"`
	At       time.Time `json:"at"`
}

func (h *Pages) Item(ctx context.Context, id string, fails func(factory string, err error)) ([]ItemIn, error) {
	list, err := h.source.Factories(ctx)
	if err != nil {
		return nil, err
	}
	found := []ItemIn{}
	for _, f := range list {
		access := h.source.Access(ctx, f.ID)
		if !access.May(engine.RightFollow) {
			continue
		}
		_, err := h.of(ctx, f, func(f Factory, k *kept) (Answer, error) {
			it := k.state.Items[id]
			sees := access.May(engine.RightSee)
			if it == nil || !sees && !it.RaisedBy(h.who(ctx, f.ID)) {
				return Answer{}, nil
			}
			in := ItemIn{Factory: f.ID, Title: it.Title, Text: it.Text, Step: it.Step}
			if !sees {
				in.LeftOut = fmt.Sprintf("the results and the log: they need the right %s in this factory", engine.RightSee)
				found = append(found, in)
				return Answer{}, nil
			}
			t, err := k.tell(ctx, id, nil)
			if err != nil {
				return Answer{}, err
			}
			for _, g := range t.Gates {
				in.Results = append(in.Results, ItemResult{Gate: g.Name, JudgedBy: g.Who, Verdict: g.Verdict, Reason: g.Reason, At: g.At.UTC()})
			}
			err = k.each(id, ledger.Span{To: k.head}, func(e ledger.Event) bool {
				in.Log = append(in.Log, e)
				return true
			})
			if err != nil {
				return Answer{}, err
			}
			found = append(found, in)
			return Answer{}, nil
		})
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil && !errors.Is(err, cloud.ErrNotFound) && !errors.Is(err, ErrNotFound):
			fails(f.ID, err)
		}
	}
	return found, nil
}
