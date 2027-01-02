package factory_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/host/factory"
)

func TestTheTriesForALostConnectionGrowToAMinuteAndComeApart(t *testing.T) {
	const machines, refused = 20, 12
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		lost := make(chan struct{})
		var loops sync.WaitGroup
		defer loops.Wait()
		defer stop()
		all, tries := make([]factory.NoticeLine, machines), make([][]time.Time, machines)
		for i := range all {
			all[i].Goes(client.SignIn{Hub: "https://example.com", Token: "token"}, "trial")
			loops.Go(func() {
				all[i].Keeps(ctx, func(ctx context.Context, _ factory.Speaker, opened func()) {
					tries[i] = append(tries[i], time.Now())
					switch len(tries[i]) {
					case 1:
						opened()
						<-lost
					case refused + 2:
						opened()
						<-ctx.Done()
					}
				})
			})
		}
		listening := func() (n int) {
			synctest.Wait()
			for i := range all {
				if all[i].Listens() {
					n++
				}
			}
			return n
		}
		if n := listening(); n != machines {
			t.Fatalf("%d machines listen at first", n)
		}
		time.Sleep(time.Hour)
		cut := time.Now()
		close(lost)
		if n := listening(); n != 0 {
			t.Fatalf("%d machines listen after the loss", n)
		}
		time.Sleep(time.Hour)
		if n := listening(); n != machines {
			t.Fatalf("%d machines listen once the server answers again", n)
		}
		firsts := map[time.Time]bool{}
		var first, last time.Duration
		for i, at := range tries {
			if len(at) != refused+2 {
				t.Fatalf("machine %d tried %d times", i, len(at))
			}
			firsts[at[1]] = true
			var latest time.Duration
			for n, before := 1, cut; n < len(at); n++ {
				pause := at[n].Sub(before)
				if pause > time.Minute {
					t.Errorf("the pause before try %d is %s", n, pause)
				}
				if n == 1 {
					first += pause
				}
				before, latest = at[n], pause
			}
			last += latest
		}
		if last < 3*first {
			t.Errorf("the pauses do not grow: the first of all machines come to %s, and the last to %s", first, last)
		}
		if len(firsts) < machines/2 {
			t.Errorf("%d machines try again at only %d moments", machines, len(firsts))
		}
	})
}
