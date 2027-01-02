package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

type taggedRuns struct {
	*session
	w    *world
	tags map[string][]string
}

func (w *world) onTagged() *taggedRuns {
	r := &taggedRuns{&session{w.loop, map[string]job{}, map[string]bool{}, map[string]bool{}, make(chan job, 9)}, w, map[string][]string{}}
	w.loop.Runners = nil
	w.loop.Tags = func(worker string) []string { return r.tags[worker] }
	return r
}

func (r *taggedRuns) begins(id, gate, worker string, tags ...string) Action {
	r.w.t.Helper()
	a := r.w.starting(id, gate)
	r.tags[worker] = tags
	began, err := r.begin(r.w.t.Context(), a, worker, Author{Session: r.w.newSession(), Family: "second"})
	r.w.must(err)
	if !began {
		r.w.t.Fatalf("%q of %s does not begin: %q", gate, id, r.w.told)
	}
	r.tags[worker] = []string{"later"}
	return a
}

func (w *world) newSession() string {
	id, err := w.newID()
	w.must(err)
	return "session " + id
}

func TestTheStartAndEveryEndOfARunKeepTheTagsThatItsMachineHadAtTheStart(t *testing.T) {
	t.Parallel()
	const code = "code"
	atCode := func(t *testing.T) *world {
		set := judging(startingAt(t, code), 2)
		set.Actions.Allow = &ActionReview{Agent: "checker", Skill: "judge-allow", Refusals: 1}
		w := newWorld(t, set)
		w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
		return w
	}
	atGates := func(t *testing.T) (*world, *taggedRuns) {
		w := atCode(t)
		w.passed(w.startsGate("sto_1", ""))
		return w, w.onTagged()
	}
	inReview := func(t *testing.T, call *Call) (*world, *taggedRuns, Action) {
		w := atCode(t)
		asks := w.startsGate("sto_1", "").Answer("", "")
		asks.Report = Report{Call: call}
		w.must(w.book.Finish(asks, satelle))
		r := w.onTagged()
		return w, r, r.begins("sto_1", ReviewGate, "host 1", "a", "b")
	}
	ends := func(verdict Verdict) func(t *testing.T) *world {
		return func(t *testing.T) *world {
			w := atCode(t)
			w.must(w.book.Finish(w.onTagged().begins("sto_1", "", "host 1", "a", "b").Answer(verdict, "so it is"), satelle))
			return w
		}
	}
	working := func(then func(w *world, a Action)) func(t *testing.T) *world {
		return func(t *testing.T) *world {
			w := atCode(t)
			then(w, w.onTagged().begins("sto_1", "", "host 1", "a", "b"))
			return w
		}
	}
	for name, c := range map[string]struct {
		by  string
		run func(t *testing.T) *world
	}{
		"it passed": {OpFinished, ends(Passed)},
		"it failed": {OpFinished, ends(Failed)},
		"its agent is at a limit": {OpLimited, working(func(w *world, a Action) {
			r := a.Answer("", "enough")
			r.Limit = &Limit{Account: Account{Agent: "coder"}, Until: w.now().Add(time.Hour)}
			w.must(w.book.limited(r, satelle))
		})},
		"it asks for an action": {OpAsked, working(func(w *world, a Action) {
			r := a.Answer("", "")
			r.Report = Report{Call: toDo()}
			w.must(w.book.Finish(r, satelle))
		})},
		"its attempt is lost": {OpLapsed, working(func(w *world, a Action) { w.must(w.book.lose(a, "it is gone", satelle)) })},
		"its story is held":   {OpPaused, working(func(w *world, _ Action) { w.pause("sto_1") })},
		"its story is moved by hand": {OpMoved, working(func(w *world, _ Action) {
			w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
		})},
		"an action is added": {OpAsked, working(func(w *world, _ Action) { w.asks("sto_1", toDo()) })},
		"its machine has gone with two runs": {OpLapsed, func(t *testing.T) *world {
			w, r := atGates(t)
			r.begins("sto_1", "scope", "host 1", "a")
			r.begins("sto_1", "vet", "host 1", "b", "a")
			w.must(w.book.Lapse("sto_1", "host 1", "it is gone", satelle))
			return w
		}},
		"another revision comes under a gate": {OpRevised, func(t *testing.T) *world {
			w, r := atGates(t)
			r.begins("sto_1", "scope", "host 1", "a", "b")
			w.must(w.book.Revise("sto_1", Revision{ID: "r2"}, satelle))
			return w
		}},
		"the work brings another revision under a gate of a move": {OpFinished, func(t *testing.T) *world {
			w := atCode(t)
			r := w.onTagged()
			done := r.begins("sto_1", "", "host 1", "a").Answer(Passed, "")
			w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
			r.begins("sto_1", "cancel-review", "host 2", "b")
			done.After = &Revision{ID: "r2"}
			w.must(w.book.Finish(done, satelle))
			return w
		}},
		"its limit comes with another revision under a gate of a move": {OpLimited, func(t *testing.T) *world {
			w := atCode(t)
			r := w.onTagged()
			done := r.begins("sto_1", "", "host 1", "a").Answer("", "enough")
			w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
			r.begins("sto_1", "cancel-review", "host 2", "b")
			done.Limit, done.After = &Limit{Account: Account{Agent: "coder"}, Until: w.now().Add(time.Hour)}, &Revision{ID: "r2"}
			w.must(w.book.limited(done, satelle))
			return w
		}},
		"the action that it reviews is withdrawn": {OpWithdrawn, func(t *testing.T) *world {
			w, _, _ := inReview(t, toAllow())
			w.must(w.book.Withdraw(w.called("sto_1").ID, "use the copy", orchestrator))
			return w
		}},
		"the action that it reviews is taken back": {OpRecalled, func(t *testing.T) *world {
			w := atCode(t)
			w.asks("sto_1", toDo())
			w.onTagged().begins("sto_1", ReviewGate, "host 1", "a", "b")
			w.takesBack(w.called("sto_1").ID)
			return w
		}},
		"it sends an action back": {OpFinished, func(t *testing.T) *world {
			w, _, review := inReview(t, toDo())
			w.end(review, Failed)
			if w.item("sto_1").Refused == nil {
				t.Error("the action does not go back")
			}
			return w
		}},
		"an action is answered under a gate of a move": {OpReplied, func(t *testing.T) *world {
			w := newWorld(t, manned(startingAt(t, code)))
			w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
			r := w.onTagged()
			asks := r.begins("sto_1", "", "host 1", "a", "b").Answer("", "")
			asks.Report = Report{Call: toDo()}
			w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
			r.begins("sto_1", "cancel-review", "host 2", "a", "b")
			w.must(w.book.Finish(asks, satelle))
			w.replies("sto_1", ReplyDone, "")
			return w
		}},
		"its story takes the workflow that is applied": {OpAdopted, func(t *testing.T) *world {
			w := newWorld(t, nil)
			letters := func(source string) *Set { return governed(t, source, ungoverned, func(s *Set) { s.Applies = nil }) }
			w.applies(letters("one"))
			w.create("sto_1", Created{Repository: "child", Revision: Revision{ID: "r1"}})
			w.must(w.book.Move("sto_1", "yard", "", "", owner))
			w.onTagged().begins("sto_1", "", "host 1", "a", "b")
			next := letters("two")
			next.Workflows["letter"].Steps["sent"] = Step{End: true, Carried: "pass"}
			w.applies(next)
			w.must(w.book.Adopt("sto_1", "", "it is better", owner))
			return w
		}},
		"its trial is over": {OpEnded, func(t *testing.T) *world {
			w := newWorld(t, allows(startingAt(t, code), "aaa", "approval"))
			w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
			tried := startingAt(t, code)
			tried.Source = "r1"
			w.try("try_1", tried, Created{Revision: Revision{ID: "r1"}})
			w.onTagged().begins("try_1", "", "host 1", "a", "b")
			w.must(w.book.Revise("sto_1", Revision{ID: "r2"}, satelle))
			w.does(KindEnd, "try_1")
			return w
		}},
		"another commit is handed in for its story": {OpReceived, func(t *testing.T) *world {
			w := newWorld(t, takesCode(t))
			w.sorts(func(string) *Given { return w.gives(aStory("sto_1", "child")) })
			w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Agent != "coder", false })
			again := handedCode()
			w.handsIn("req_1", again)
			w.reads("req_1", Reading{Author: "Cy"})
			w.settle()
			w.onTagged().begins("sto_1", "", "host 1", "a", "b")
			again.Commit = newCommit
			w.must(w.book.HandIn("req_1", again, owner))
			w.reads("req_1", Reading{Author: "Cy"})
			return w
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := c.run(t)
			events, err := w.store.Read(0)
			w.must(err)
			tags := func(e ledger.Event) (tags []string) {
				w.must(with(e, func(v struct{ MachineTags []string }) { tags = v.MachineTags }))
				slices.Sort(tags)
				return tags
			}
			open, last := map[uint64][]string{}, ""
			_, _, err = Replay(events, func(e ledger.Event, s State) error {
				now := map[uint64][]string{}
				for _, it := range s.Items {
					for _, a := range it.Open {
						if a.Worker != "" {
							now[a.Event()] = a.MachineTags
						}
					}
				}
				var want []string
				for seq, had := range open {
					if _, goesOn := now[seq]; !goesOn {
						for _, tag := range had {
							want = include(want, tag)
						}
					}
				}
				slices.Sort(want)
				if got := tags(e); e.Operation != OpStarted && !slices.Equal(got, want) {
					t.Errorf("event %d, %s, holds the tags %q, and the runs that it ends began with %q", e.Sequence, e.Operation, got, want)
				}
				if len(want) != 0 {
					if last = e.Operation; !slices.Equal(want, []string{"a", "b"}) {
						t.Errorf("the runs that %s ends began with %q", e.Operation, want)
					}
				}
				open = now
				return nil
			})
			w.must(err)
			if last != c.by {
				t.Errorf("the run is ended by %q, and not by %s\n%s", last, c.by, w.history(""))
			}
		})
	}
}
