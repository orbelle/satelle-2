package hosttest

import (
	"context"
	"net/http"
	"sync/atomic"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/work"
)

func (m *Member) Carries(then func()) *atomic.Int32 {
	ran := new(atomic.Int32)
	m.Carry = func(_ context.Context, c work.Carried) (cloud.Answer, error) {
		by, err := m.CallerOf(c)
		if err != nil {
			return cloud.Answer{}, err
		}
		id, err := m.NewID("sto")
		if err == nil {
			err = m.Book.Create(id, engine.Created{Title: c.Args[0], Category: "note", Repository: "child"}, by.Actor)
		}
		if err != nil {
			return cloud.Answer{}, err
		}
		ran.Add(1)
		then()
		return cloud.Answer{Out: []byte(id + "\n"), Exit: new(int)}, nil
	}
	return ran
}

func (m *Member) WhenAsking(do func(r *http.Request)) { m.Asked.Store(&do) }

func Hurry(all ...*Member) {
	for _, m := range all {
		m.Share.Hurry.Store(true)
	}
}

func (m *Member) Titled(title string) (found []string) {
	m.T.Helper()
	m.Book.View(func(_ engine.Applied, state engine.State) {
		for id, it := range state.Items {
			if it.Title == title {
				found = append(found, id)
			}
		}
	})
	return found
}
