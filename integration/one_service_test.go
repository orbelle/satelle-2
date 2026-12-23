package integration

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func (s *service) tellsItsOwnAddress() {
	s.env = slices.DeleteFunc(s.env, func(kv string) bool { return strings.HasPrefix(kv, tellsTheHub) })
}

func (s *service) replace() {
	s.w.t.Helper()
	was := s.program
	s.start()
	s.w.stop(was)
	if strings.Contains(was.Said(), "were cut") {
		s.w.t.Errorf("%s that was replaced did not finish what it held:\n%s", s.name, was.Said())
	}
}

func (s standing) startsWork() bool {
	return s.prime() && s.Joined.Until != nil && time.Now().Before(*s.Joined.Until)
}

func (m *machine) asksTheHub() bool {
	m.w.t.Helper()
	out, _ := m.satelle("doctor")
	if !strings.Contains(out, "satelle-server") {
		m.w.t.Fatalf("satelle doctor on %s does not name the server:\n%s", m.name, out)
	}
	return strings.Contains(out, "satelle-hub")
}

func TestAFactoryGoesOnWhileItsServerMovesFromTwoServicesToOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	moves, hub := w.services[0], w.services[1]
	first := w.leads(w.newer, "items = 1")
	stays := w.pages(hub)
	stays.start()
	w.signsInAt(stays)
	second := w.joins("two", w.newer)
	await := func(what string, done func() bool) {
		t.Helper()
		w.await(what, func() bool {
			if first.status().startsWork() && second.status().startsWork() {
				t.Fatal("two machines say that new work starts on them")
			}
			return done()
		})
	}
	var ids []string
	raise := func(on *machine) {
		t.Helper()
		n := len(ids)
		ids = append(ids, on.raise(fmt.Sprintf("story %d", n), fmt.Sprintf("Do it\nmake file-%d made | changed", n)))
	}
	if !first.asksTheHub() || !second.asksTheHub() {
		t.Fatal("before the move a machine does not use the hub")
	}

	for _, moved := range []bool{false, true} {
		goOn := w.pauses("first")
		raise(first)
		raise(first)
		await("an agent works on each machine", func() bool { return first.status().workers() == 2 })
		moves.tellsItsOwnAddress()
		moves.replace()
		if !moved {
			await("the first machine uses the address of the server", func() bool { return !first.asksTheHub() })
		}
		if first.asksTheHub() || !second.asksTheHub() {
			t.Error("the first machine is back at the hub, or the second one left it")
		}
		goOn()
		await("every story ends", func() bool { return first.ended(ids...) })
	}

	w.stop(first.serving)
	await("the machine that uses the hub is prime", func() bool { return second.status().startsWork() })
	raise(second)
	await("the story that it leads ends", func() bool { return second.ended(ids...) })

	stays.tellsItsOwnAddress()
	stays.replace()
	hub.kill()
	raise(second)
	await("a story ends without the hub", func() bool { return second.ended(ids...) })
	await("every event is sent", func() bool { return second.status().Joined.Unsent == 0 })
	if second.asksTheHub() {
		t.Error("the second machine still looks for the hub that is gone")
	}
	w.endedOnce(second.log(), ids...)
}
