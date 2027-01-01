package host

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

func (f *Factory) callsWhile(by *Opener, read func() error) error {
	j, err := f.joined()
	if j == nil || err != nil {
		return read()
	}
	whole := by.Ends
	if whole == nil {
		whole = context.Background()
	}
	ctx, end := context.WithCancel(whole)
	var calls sync.WaitGroup
	calls.Go(func() { f.callsAsStarting(ctx, by, j) })
	defer calls.Wait()
	defer end()
	return read()
}

func (f *Factory) callsAsStarting(ctx context.Context, by *Opener, j *joined) {
	b, known := f.starting(by, j)
	if !known {
		return
	}
	for until := j.Until; ctx.Err() == nil; {
		leads := before(until)
		b.Leaves = !leads
		limit := time.Now().Add(answering)
		if leads && until.Before(limit) {
			limit = until
		}
		asked, n, err := f.callAsStarting(ctx, j, b, limit)
		if leads && err == nil {
			until = time.Time{}
			if n.Prime && !n.Yield && n.Term == j.Term {
				until = asked.Add(time.Duration(n.Milliseconds) * time.Millisecond)
			}
			f.amend(j, func(now *joined) { now.Until = until })
		}
		if pause := time.Until(until); leads && pause > 0 {
			wait(ctx, pause)
		} else if !leads {
			wait(ctx, again)
		}
	}
}

func (f *Factory) callAsStarting(whole context.Context, j *joined, b cloud.Beat, limit time.Time) (asked time.Time, n cloud.Naming, err error) {
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return asked, n, err
	}
	ctx, cancel := context.WithDeadline(whole, limit)
	defer cancel()
	asked = time.Now()
	n, err = s.Beat(ctx, j.Name, b)
	return asked, n, err
}

func (f *Factory) starting(by *Opener, j *joined) (b cloud.Beat, known bool) {
	this, runs := thisOf(j.Hosts), programOf(by.Runs)
	if this.ID == 0 || runs == nil {
		return b, false
	}
	b = Says()
	b.Version, b.Agents, b.Aside = runs.Version, this.Agents, this.Aside
	var drains []string
	var last struct{ Drains []string }
	json.Unmarshal(this.Offer, &last)
	drains = last.Drains
	if r, mine, err := f.handedOver(); err == nil && mine {
		for _, e := range r.Work {
			if e.Lease != nil {
				b.Holds = append(b.Holds, cloud.Lease{ID: e.Lease.ID})
			} else if e.work().Works() && !slices.Contains(drains, e.Item) {
				drains = append(drains, e.Item)
			}
		}
		for _, l := range r.Results {
			b.Holds = append(b.Holds, cloud.Lease{ID: l.ID, Result: l.Result})
		}
	}
	offer := map[string]any{}
	json.Unmarshal(this.Offer, &offer)
	if offer == nil {
		offer = map[string]any{}
	}
	delete(offer, "stops")
	delete(offer, "prepares")
	offer["making"], offer["runs"], offer["drains"] = true, runs, drains
	text, err := json.Marshal(offer)
	b.Offer = text
	return b, err == nil
}
