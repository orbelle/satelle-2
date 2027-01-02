package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

type inMemory struct {
	sequence uint64
	hash     string
	rest     []byte
	past     []byte
	items    map[string]KeptItem
	sets     map[string][]byte
	acts     map[string]KeptAct
	unread   error
}

func (s *inMemory) puts(k *Kept) {
	s.sequence, s.hash, s.rest, s.past = k.Sequence, k.Hash, k.Rest, k.Past
	for _, it := range k.Items {
		s.items[it.ID] = it
	}
	for version, set := range k.Sets {
		s.sets[version] = set
	}
	if s.acts == nil {
		s.acts = map[string]KeptAct{}
	}
	for _, a := range k.Acts {
		s.acts[a.Act] = a
	}
}

func (s *inMemory) Act(act string) (string, uint64, bool, error) {
	a, ok := s.acts[act]
	return a.Subject, a.Sequence, ok, s.unread
}

func (s *inMemory) Acts() ([]KeptAct, error) { return slices.Collect(maps.Values(s.acts)), s.unread }

func (s *inMemory) Sets() (map[string][]byte, error) { return s.sets, nil }

func (s *inMemory) Past() ([]byte, error) { return s.past, nil }

func (s *inMemory) Head() (uint64, string) { return s.sequence, s.hash }

func (s *inMemory) Rest() ([]byte, error) { return s.rest, nil }

func (s *inMemory) Rows() ([]ShelfRow, error) {
	rows := make([]ShelfRow, len(s.items))
	for id, it := range s.items {
		data := it.Whole
		if it.Small {
			data = it.Row
		}
		rows[it.Place] = ShelfRow{ID: id, Small: it.Small, Data: data}
	}
	return rows, nil
}

func (s *inMemory) Row(id string) ([]byte, bool, error) {
	it, ok := s.items[id]
	return it.Row, ok, nil
}

func (s *inMemory) Item(id string) ([]byte, error) {
	if it, ok := s.items[id]; ok {
		return it.Whole, nil
	}
	return nil, errors.New("no item " + id)
}

func (s *inMemory) Set(version string) ([]byte, error) {
	if set, ok := s.sets[version]; ok {
		return set, nil
	}
	return nil, errors.New("no set " + version)
}

type inFull struct{ *inMemory }

func (s inFull) Rows() ([]ShelfRow, error) {
	rows := make([]ShelfRow, len(s.items))
	for id, it := range s.items {
		rows[it.Place] = ShelfRow{ID: id, Data: it.Whole}
	}
	return rows, nil
}

type inPieces struct {
	pieces  map[string][]byte
	puts    int
	full    bool
	damaged bool
}

func (s *inPieces) Put(id string, whole []byte) error {
	if s.full {
		return errors.New("no room is left")
	}
	if s.pieces == nil {
		s.pieces = map[string][]byte{}
	}
	s.pieces[id] = slices.Clone(whole)
	s.puts++
	return nil
}

func (s *inPieces) Item(id string) ([]byte, error) {
	data, ok := s.pieces[id]
	if !ok {
		return nil, errors.New("no item " + id)
	}
	if s.damaged {
		return data[:len(data)/2], nil
	}
	return data, nil
}

func putTogether(t *testing.T, b *Book) *Kept {
	t.Helper()
	k, err := b.Keep()
	if err == nil {
		err = b.EachAside(func(it KeptItem) error {
			k.Items = append(k.Items, it)
			return nil
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(k.Items, func(a, b KeptItem) int { return a.Place - b.Place })
	slices.SortFunc(k.Acts, func(a, b KeptAct) int { return strings.Compare(a.Act, b.Act) })
	return k
}

func asideLike(t *testing.T, events []ledger.Event, all *Book, want map[string]any, now time.Time, same func(what string, got, want any)) {
	t.Helper()
	b, err := OpenAside(&memory{events: events}, &inPieces{}, 1, "host", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	const where = " of a book that puts aside after each event"
	same("what is kept"+where, putTogether(t, b), putTogether(t, all))
	due, err := b.Due()
	if err != nil {
		t.Fatal(err)
	}
	for what, got := range seenIn(b.f.applied, b.f.state, due, now) {
		same(what+where, got, want[what])
	}
	same("the acts"+where, b.f.acts, all.f.acts)
	for _, id := range all.f.state.Order {
		got, _, err := b.Item(id)
		if err != nil {
			t.Fatal(err)
		}
		same(id+where, got, *all.f.state.Items[id])
	}
}

func goesLike(t *testing.T, events []ledger.Event, kept *inMemory, all *Book, at func() time.Time, same func(what string, got, want any)) {
	t.Helper()
	b, err := Reopen(&memory{events: events}, inFull{kept}, "host", at)
	if err != nil {
		t.Fatal(err)
	}
	where := fmt.Sprintf(" of a book that goes on from event %d of %d", kept.sequence, len(events))
	holds := func(b *Book) map[string]any {
		f, state := b.f, b.f.state
		state.Ends = slices.DeleteFunc(slices.Clone(state.Ends), func(e End) bool { it := state.Items[e.ID]; return !it.Ended || it.end.seq != e.seq })
		return map[string]any{"what is applied": f.applied, "the state": state, "the acts": f.acts, "what is called": f.called, "what has a place": f.placed,
			"the places": f.places, "the time": f.at, "the head": []any{f.head.Sequence, f.head.Hash}}
	}
	want := holds(all)
	for what, got := range holds(b) {
		if what == "the state" && len(got.(State).Ends) == 0 && len(want[what].(State).Ends) == 0 {
			state := got.(State)
			state.Ends = want[what].(State).Ends
			got = state
		}
		same(what+where, got, want[what])
	}
}

func seenIn(applied Applied, state State, due []Action, now time.Time) map[string]any {
	rows := map[string]any{}
	for _, id := range state.Order {
		it := state.Items[id]
		rows[id] = []any{it.ID, it.Title, it.Workflow, it.Step, it.Ended, it.Category, it.Tags, it.Repository, it.Branch, it.Queue, it.Carries, it.Trial, it.From,
			state.Linked(it.Stories), it.New(), it.Process, Became(state, it), it.Source(func(kind, host string) string { return kind + host }), applied.set(it.Version).Source,
			it.Run, it.Finished(), len(it.Open), it.Call}
		if story := UnderTrial(applied, state, id); story != nil {
			rows["under "+id] = story.ID
		}
	}
	ended := []string{}
	for _, it := range state.back(func(End) bool { return true }, func(*Item) bool { return true }) {
		ended = append(ended, it.ID)
	}
	seen := map[string]any{"order": state.Order, "live": state.Live, "ended": ended, "unheard": state.Unheard, "rows": rows, "due": due, "views": Views(applied, state, due, now, nil), "next": WhatNext(applied, state, now), "progress": ProgressOf(applied, state, now),
		"holding": Holding(applied, state, now), "intake": applied.Intake(state, now), "flow": applied.Flow(state, now), "waiting": WaitingStories(applied, state),
		"wishes": UnansweredWishes(state), "stuck": StuckTrials(applied, state, now),
		"strays": append([]Stray{}, state.Strays()...), "current": applied.Current, "brought": applied.Brought, "set": applied.Sets[applied.Current], "running": applied.Running, "ended settings": append([]EndedSettings{}, state.Ended()...),
		"pace": state.Pace, "line": state.Line, "limits": state.Limits, "probes": state.Probes, "finished": state.Finished, "moved": state.Moved, "timetables": state.Schedules, "troubles": append([]Trouble{}, state.Troubles...),
		"orchestrating": append([]Begun{}, state.Orchestrating...), "orchestrated": state.Orchestrated, "removed": state.Removed, "questions": state.Questions, "asks": append([]Asked{}, state.Asks...), "exceptions": append([]Exception{}, state.Exceptions...), "pool": state.Pool, "roll": state.Roll}
	if set := applied.Sets[applied.Current]; set != nil {
		for name := range set.Schedules {
			if state.Schedules[name] == nil {
				return seen
			}
		}
		seen["schedules"] = Schedules(applied, state, now, []string{"host 1"}, []string{"host 2"})
		seen["failures"] = Failures(applied, state, nil)
	}
	return seen
}

func goesOnFrom(t *testing.T, events []ledger.Event, now time.Time, cuts ...int) {
	t.Helper()
	at := func() time.Time { return now }
	all, err := Open(&memory{events: events}, "host", at)
	if err != nil {
		return
	}
	due, err := all.Due()
	if err != nil {
		t.Fatal(err)
	}
	want := seenIn(all.f.applied, all.f.state, due, now)
	same := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			a, _ := json.Marshal(got)
			b, _ := json.Marshal(want)
			t.Errorf("%s is\n%.3000s\nand by the whole ledger\n%.3000s", what, a, b)
		}
	}
	if asideLike(t, events, all, want, now, same); t.Failed() {
		return
	}
	for _, of := range [][2]int{{0, 1}, {0, 7}, {len(events) / 2, 1}} {
		if livesLike(t, events, all, want, now, of[0], of[1]); t.Failed() {
			return
		}
	}
	shelf := &inMemory{items: map[string]KeptItem{}, sets: map[string][]byte{}}
	for i, cut := range append(cuts, len(events)) {
		first := &memory{events: events[:cut]}
		var b *Book
		if i == 0 {
			b, err = Open(first, "host", at)
		} else {
			b, err = Restore(first, shelf, 0, "host", at)
		}
		if err != nil {
			t.Fatal(err)
		}
		k, err := b.Keep()
		if err != nil {
			t.Fatal(err)
		}
		if i != 0 && b.Anew() {
			t.Fatalf("what was kept before event %d was given up", cut)
		}
		shelf.puts(k)
		if goesLike(t, events, shelf, all, at, same); t.Failed() {
			return
		}
		b, err = Restore(&memory{events: events}, shelf, 0, "host", at)
		if err != nil {
			t.Fatal(err)
		}
		where := fmt.Sprintf(" of a state kept at event %d of %d", cut, len(events))
		applied, err := b.Applied()
		wanted, _ := all.Applied()
		if err != nil {
			t.Fatal(err)
		}
		same("what is applied"+where, applied, wanted)
		for _, id := range all.f.state.Order {
			got, _, err := b.Born(id)
			want, _, _ := all.Born(id)
			if err != nil {
				t.Fatal(err)
			}
			got.Stories, want.Stories = takenUp(events, id, got.Stories), takenUp(events, id, want.Stories)
			same("how "+id+" began"+where, got, want)
		}
		due, err := b.Due()
		if err != nil {
			t.Fatal(err)
		}
		if b.Anew() {
			t.Fatalf("what was kept at event %d was given up", cut)
		}
		for what, got := range seenIn(b.f.applied, b.f.state, due, now) {
			same(what+where, got, want[what])
		}
		for _, id := range all.f.state.Order {
			got, _, err := b.Item(id)
			if err != nil {
				t.Fatal(err)
			}
			same(id+where, got, *all.f.state.Items[id])
			same("the criteria of "+id+where, b.f.applied.Criteria(got), all.f.applied.Criteria(*all.f.state.Items[id]))
			commit, err := b.BroughtBy(id)
			wanted, _ := all.BroughtBy(id)
			if err != nil {
				t.Fatal(err)
			}
			same("what "+id+" applied"+where, commit, wanted)
		}
		if b.Anew() {
			t.Fatalf("the items kept at event %d were given up", cut)
		}
		if t.Failed() {
			return
		}
	}
}

func takenUp(events []ledger.Event, id string, stories []string) (by []string) {
	for _, e := range events {
		if takes := TakenBy(e); takes != nil && slices.Contains(takes.Requests, id) && slices.Contains(stories, e.Subject) {
			by = append(by, e.Subject)
		}
	}
	return by
}

func TestABookThatGoesOnFromAKeptStateDecidesAndShowsWhatTheWholeLedgerDoes(t *testing.T) {
	t.Parallel()
	set := governed(t, "one", func(s *Set) {
		s.Depends = Depends{Tag: "after", MetBy: []string{"sent"}}
		s.Schedules = map[string]Schedule{"tidy": {Workflow: "upkeep", Every: Duration(time.Hour), On: OnFactory, Repository: "child"}}
		s.Workflows["upkeep"] = Workflow{Name: "upkeep", Start: "clean", Steps: map[string]Step{"clean": {Command: "vet", Pass: "over"}, "over": {End: true}}}
		s.Workflows["steering"] = Workflow{Name: "steering", Start: "steer", Steps: map[string]Step{"steer": {Agent: "steward", Prime: true, Orchestrates: true, Pass: "over"}, "over": {End: true}}}
		s.Rules.Rule = append(s.Rules.Rule, Rule{Category: "steer", Workflow: "steering"})
		s.StandIn = &StandIn{GoneAfter: Duration(time.Minute), YieldsAfter: Duration(time.Minute)}
		s.Workflows["batch"] = Workflow{Name: "batch", Start: "land", Steps: map[string]Step{"land": {Command: "vet", Pass: "sent"}, "sent": {End: true, Carried: "pass"}}}
		s.Queues = map[string]Queue{"boat": {Workflow: "batch", Min: 1, Start: "auto"}}
		letter := s.Workflows["letter"]
		letter.Steps["yard"] = Step{Command: "vet", Pass: "quay", Queue: ""}
		letter.Steps["quay"] = Step{Queue: "boat", Pass: "sent"}
		letter.Routes = append(letter.Routes, Route{From: []string{"sent"}, To: "yard"}, Route{From: []string{"*"}, To: "lost"})
		letter.Steps["lost"] = Step{End: true}
		s.Workflows["letter"] = letter
		s.Workflows["guarded"] = Workflow{Name: "guarded", Start: "door", Steps: map[string]Step{"door": {Gates: [][]string{{"guard"}, {"count"}}, Pass: "sent"}, "sent": {End: true}}}
		s.Gates = maps.Clone(s.Gates)
		if s.Gates == nil {
			s.Gates = map[string]Gate{}
		}
		s.Gates["guard"], s.Gates["count"] = Gate{Person: "ann", CarryPaths: true, When: When{Paths: []string{"deploy/**"}}}, Gate{Command: "vet"}
	})
	if _, err := Check(set); err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, nil)
	w.appliedFirst(set)
	ann, cy := w.person("ann"), w.person("cy")
	does := func(id string, r Report) {
		t.Helper()
		a := w.starting(id, "")
		w.must(w.book.Do(a, satelle, "host 1"))
		w.pass(time.Minute)
		w.must(w.book.Finish(w.item(id).Open[""].Answer(r.Verdict, r.Reason), satelle))
	}
	moves := func(id, op string) {
		t.Helper()
		due, err := w.book.Due()
		w.must(err)
		i := slices.IndexFunc(due, func(a Action) bool { return a.Item == id && a.Kind == KindMove })
		if i < 0 {
			t.Fatalf("%s has no move that is due %s: %+v", id, op, due)
		}
		w.must(w.book.Do(due[i], satelle, ""))
	}
	w.asksProcess("ask_1", "a shorter line", "cy")
	w.asksProcess("ask_2", "a longer line", "cy")
	w.must(w.book.Take([]string{"ask_1"}, "pro_1", Created{Reason: "agreed"}, ann))
	w.must(w.book.Decline("ask_2", "it is long enough", ann))
	w.proposes("let_1", Created{Title: "a letter", Text: "AC1: it is sent", Repository: "child", Tags: []string{"red"}}, ann)
	w.proposes("let_2", Created{Title: "another", Repository: "child"}, ann)
	seen, err := w.book.TellWith("let_1", "is it seen", []ledger.Attachment{picture("a.png"), picture("b.png")}, cy)
	w.must(err)
	wish, err := w.book.Tell("let_2", "hurry", cy)
	w.must(err)
	question := w.asksOther("north", "which lamp", orchestrator)
	w.must(w.book.AskStands(question, Stance{Request: "sto_9", State: "open"}, satelle))
	w.must(w.book.HearAnswers(question, []Heard{{Text: "the red one", At: w.now()}, {Text: "or the blue one", At: w.now()}}, satelle))
	w.must(w.book.ReadAnswer(w.heard()[0], orchestrator))
	w.must(w.book.Note("remote.started", "rem_1", map[string]any{"Name": "far", "Version": "one", "Reason": "work waits"}, satelle))
	w.must(w.book.Note("remote.joined", "rem_1", map[string]any{"Host": "host 7"}, satelle))
	for _, id := range []string{"let_1", "let_2"} {
		w.must(w.book.Move(id, "yard", "", "", ann))
		w.must(w.book.Revise(id, Revision{ID: "r1 " + id, Base: "b", Paths: []string{"a"}}, ann))
		does(id, Report{Verdict: Passed})
		moves(id, "to the quay")
		w.pass(time.Minute)
	}
	w.must(w.book.Pause("pro_1", "let_1", time.Time{}, "it waits", ann))
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a Action) bool { return a.Kind == KindTask })
	if i < 0 {
		t.Fatalf("no task is due: %+v", due)
	}
	task := due[i]
	task.Item = "tsk_1"
	w.must(w.book.Do(task, satelle, ""))
	w.must(w.book.Revise("tsk_1", Revision{ID: "r2"}, satelle))
	does("tsk_1", Report{Verdict: Passed})
	moves("tsk_1", "to its end")
	for _, id := range []string{"let_1", "let_2"} {
		moves(id, "to its end")
	}
	w.must(w.book.Note(OpMessageReceived, "let_1", wordsOfMessage{From: "eve", To: "us", Way: "mail", Text: "thanks"}, satelle))
	ids, err := w.book.StartSchedule("tidy", "", []string{"host 1"}, w.newID, ann)
	w.must(err)
	w.must(w.book.Revise(ids[0], Revision{ID: "r3"}, satelle))
	does(ids[0], Report{Verdict: Passed})
	moves(ids[0], "to its end")
	w.must(w.book.HoldSchedule("tidy", "a rest", ann))
	w.must(w.book.CallsPool(PoolCall{ID: "one", Act: PoolStart, Role: "builder", Host: "host 1", Reason: "work waits"}, satelle))
	w.must(w.book.PoolAnswered("one", Passed, "it comes", satelle))
	w.must(w.book.PoolJoined(PoolJoin{"builder-1", "host 7", "builder", "2.3.9"}, satelle))
	w.must(w.book.PoolJoined(PoolJoin{"builder-2", "host 6", "builder", "2.3.9"}, satelle))
	w.must(w.book.CallsPool(PoolCall{ID: "roll", Act: PoolReplace, Machine: "builder-2", Worker: "host 6", Host: "host 1", Reason: "its image is old"}, satelle))
	w.must(w.book.PoolAnswered("roll", Passed, "it is gone\nbuilder-3", satelle))
	w.must(w.book.CallsPool(PoolCall{ID: "two", Act: PoolStop, Machine: "builder-1", Worker: "host 7", Host: "host 1", Reason: "it had no work"}, satelle))
	w.must(w.book.Note("remote.ending", "rem_1", map[string]any{"Reason": "idle"}, satelle))
	w.must(w.book.Note("remote.ended", "rem_1", map[string]any{"Reason": "idle"}, satelle))
	w.must(w.book.Note("remote.started", "rem_2", map[string]any{"Name": "far", "Version": "one", "Reason": "more waits"}, satelle))
	w.must(w.book.Note(OpRemoved, "", Removal{Worker: "host 7", Host: "attic (host 7)", At: w.now()}, ann))
	w.must(w.book.Note(OpRemoved, "", Removal{Worker: "host 8", Host: "shed (host 8)", At: w.now()}, ann))
	if got := w.book.f.state.Named("host 7") + ", " + w.book.f.state.Named("host 9"); got != "attic (host 7), host 9" {
		t.Errorf("a removed machine and another are named %s", got)
	}
	past := func(commit string) Past {
		return Past{Repository: "home", Branch: "main", Commit: commit, Author: "eve", At: w.now(), Subject: "x"}
	}
	w.must(w.book.Strayed([]Past{past("one"), past("two")}, satelle))
	w.must(w.book.SawPast(w.book.f.state.strays[0].Event, ann))
	for _, commit := range []string{"five", "six"} {
		w.must(w.book.Note(OpRunningSet, "", runningEvent{Changes: []RunningChange{{Key: RunningMax, Machine: "nut", From: "0"}}, Reason: "the file changes", Ends: commit}, ann))
	}
	w.must(w.book.SawPast(w.book.f.state.unseen[0].Event, ann))
	_, err = w.book.Tag([]string{"let_2"}, []string{"blue"}, nil, "", ann)
	w.must(err)
	w.must(w.book.Detach("let_1", seen, "a.png", cy))
	w.must(w.book.Move("let_1", "yard", "", "once more", ann))
	w.must(w.book.Note(OpWishAnswered, "let_2", wordsOfWish{Message: wish, Text: "it is there"}, ann))
	w.must(w.book.Settle(w.entry("let_2", FindingUnchecked, "no quill to try it"), "it writes", ann))
	tried := governed(t, "two")
	w.must(w.book.Try("try_1", toProcess("tried"), tried, ann))
	w.must(w.book.Move("try_1", "burnt", "", "enough", ann))
	w.must(w.book.Unpause("pro_1", "go on", ann))
	w.must(w.book.Create("gua_1", Created{Title: "a door", Workflow: "guarded", Revision: changedAs("one", guarded)}, ann))
	guard := w.starting("gua_1", "guard")
	w.must(w.book.Do(guard, satelle, ""))
	w.must(w.book.Finish(guard.Answer(Passed, "it is safe"), ann))
	w.must(w.book.Revise("gua_1", changedAs("two", guarded, beside), satelle))
	w.proposes("let_3", Created{Title: "a third", Tags: []string{"after:let_2"}}, ann)
	w.proposes("let_4", Created{Title: "a fourth"}, ann)
	w.proposes("ste_1", Created{Category: "steer", Revision: Revision{ID: "r"}}, ann)
	w.must(w.book.begin(w.starting("ste_1", ""), satelle, "host 1", Author{Session: "s"}))
	steward := Actor{Name: "steward", Kind: ledger.KindAgent, Roles: []string{Orchestrator}, StandsIn: &StandsIn{Item: "ste_1", Session: "s"}}
	w.must(w.book.BeginOn("let_3", steward))
	w.must(w.book.BeginOn("let_4", orchestrator))
	w.must(w.book.Move("let_3", "yard", "", "", ann))
	for _, source := range []string{"three", "four"} {
		next, how := governed(t, source, func(s *Set) { s.Depends = Depends{Tag: "after", MetBy: []string{"sent"}} }), Brought{}
		if source == "three" {
			how = Brought{Item: "gua_1", Revision: w.item("gua_1").Revision.ID}
		}
		w.must(w.book.Note(OpApplied, next.Version(), appliedEvent{Version: next.Version(), Set: next, Brought: how}, satelle))
	}
	if commit, err := w.book.BroughtBy("gua_1"); err != nil || commit != "three" {
		t.Fatalf("gua_1 applied %q, %v", commit, err)
	}
	w.pass(time.Hour)
	events, err := w.store.Read(0)
	w.must(err)
	for cut := range events {
		goesOnFrom(t, events, w.now(), cut)
		if t.Failed() {
			return
		}
	}
	each := make([]int, len(events))
	for i := range each {
		each[i] = i
	}
	goesOnFrom(t, events, w.now(), each...)
}

func TestAnItemThatWasNotKeptWholeIsReadFromTheLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t, far())
	w.must(w.book.Create("sto_1", Created{Title: "one", Revision: Revision{ID: "r"}}, owner))
	w.must(w.book.Do(w.starting("sto_1", ""), satelle, "host 1"))
	w.must(w.book.Finish(w.item("sto_1").Open[""].Answer(Passed, "good"), satelle))
	due, err := w.book.Due()
	w.must(err)
	w.must(w.book.Do(due[0], satelle, ""))
	if !w.item("sto_1").Ended {
		t.Fatal(w.history("sto_1"))
	}
	k, err := w.book.Keep()
	w.must(err)
	broken := func(change func(*inMemory)) *Book {
		s := &inMemory{items: map[string]KeptItem{}, sets: map[string][]byte{}}
		s.puts(k)
		change(s)
		b, err := Restore(w.store, s, 0, "host", w.now)
		w.must(err)
		return b
	}
	want := w.item("sto_1")
	for what, change := range map[string]func(*inMemory){
		"an item": func(s *inMemory) {
			it := s.items["sto_1"]
			it.Whole = it.Whole[:len(it.Whole)/2]
			s.items["sto_1"] = it
		},
		"a row": func(s *inMemory) {
			it := s.items["sto_1"]
			it.Row = nil
			s.items["sto_1"] = it
		},
		"the sets": func(s *inMemory) { clear(s.sets) },
		"the rest": func(s *inMemory) { s.rest, _ = whole.Write("no rest") },
		"the past": func(s *inMemory) { s.past = nil },
	} {
		b := broken(change)
		if born, found, err := b.Born("sto_1"); err != nil || !found || born.Raised != want.Raised {
			t.Errorf("without %s the story began as %+v, %v, %v", what, born, found, err)
		}
		if a, err := b.Applied(); err != nil || a.Current == "" || a.Sets[a.Current] == nil {
			t.Errorf("without %s nothing is applied: %v", what, err)
		}
		it, _, err := b.Item("sto_1")
		if err != nil || !reflect.DeepEqual(it, want) {
			t.Errorf("without %s the story is %+v, %v", what, it, err)
		}
		if !b.Anew() {
			t.Errorf("without %s the book does not say that it was made anew", what)
		}
	}
}

func endedAndOpen(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, far())
	for _, id := range []string{"sto_1", "sto_2"} {
		w.must(w.book.Create(id, Created{Title: id, Revision: Revision{ID: "r"}}, owner))
	}
	w.must(w.book.Do(w.starting("sto_1", ""), satelle, "host 1"))
	w.must(w.book.Finish(w.item("sto_1").Open[""].Answer(Passed, "good"), satelle))
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a Action) bool { return a.Item == "sto_1" && a.Kind == KindMove })
	if i < 0 {
		t.Fatalf("sto_1 is not due to move: %+v", due)
	}
	w.must(w.book.Do(due[i], satelle, ""))
	_, err = w.book.Tag([]string{"sto_1"}, []string{"blue"}, nil, "", orchestrator)
	w.must(err)
	return w
}

func TestABookWhoseItemsCannotBePutAsideOrReadBackSaysTheSame(t *testing.T) {
	t.Parallel()
	w := endedAndOpen(t)
	all, err := Open(w.store, "host", w.now)
	w.must(err)
	for what, c := range map[string]struct {
		aside *inPieces
		puts  bool
	}{
		"has no room":             {&inPieces{full: true}, false},
		"gives back damaged text": {&inPieces{damaged: true}, true},
	} {
		b, err := OpenAside(w.store, c.aside, 1, "host", w.now)
		if err != nil {
			t.Errorf("a place that %s: %v", what, err)
			continue
		}
		if (c.aside.puts != 0) != c.puts {
			t.Errorf("in a place that %s %d items were put", what, c.aside.puts)
		}
		for _, id := range []string{"sto_1", "sto_2"} {
			it, found, err := b.Item(id)
			if want := *all.f.state.Items[id]; err != nil || !found || !reflect.DeepEqual(it, want) {
				t.Errorf("with a place that %s %s is\n%+v, %v\nand by the whole ledger\n%+v", what, id, it, err, want)
			}
		}
		if got, want := putTogether(t, b), putTogether(t, all); !reflect.DeepEqual(got, want) {
			t.Errorf("with a place that %s the state to keep is another", what)
		}
	}
}

func TestAnEventThatDoesNotFollowIsFoundWhereverAPartEnds(t *testing.T) {
	t.Parallel()
	w := endedAndOpen(t)
	events, err := w.store.Read(0)
	w.must(err)
	for what, change := range map[string]func(*ledger.Event){
		"its text":               func(e *ledger.Event) { e.Evidence += " " },
		"the hash before it":     func(e *ledger.Event) { e.Prev = "another"; e.Hash = ledger.HashOf(*e) },
		"its text, with its own": func(e *ledger.Event) { e.Evidence += " "; e.Hash = ledger.HashOf(*e) },
	} {
		for i := range events {
			broken := slices.Clone(events)
			change(&broken[i])
			_, want := Open(&memory{events: broken}, "host", w.now)
			aside := &inPieces{}
			_, got := OpenAside(&memory{events: broken}, aside, 1, "host", w.now)
			if i == len(events)-1 && what == "its text, with its own" {
				w.must(errors.Join(want, got))
				continue
			}
			if want == nil || !strings.Contains(want.Error(), "the chain is broken") || got == nil || got.Error() != want.Error() {
				t.Errorf("with %s changed in event %d, the parts say %v, and the whole list %v", what, i+1, got, want)
			}
			if i == len(events)-1 && aside.puts == 0 {
				t.Error("nothing was put aside, so this shows nothing")
			}
		}
	}
}

func TestAnEntryOfAnEndedItemIsAnsweredFromAKeptState(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	w.lets([]string{"only-contribute"}, "plain")
	found, open, answered := w.entry("plain", FindingFound, "a gap"), w.entry("plain", FindingUnchecked, "no quill"), w.entry("plain", FindingUnchecked, "no ink")
	w.must(w.book.Settle(answered, "there is ink", w.person("ann")))
	w.must(w.book.Move("plain", "burnt", "", "", w.person("only-change")))
	k, err := w.book.Keep()
	w.must(err)
	if i := slices.IndexFunc(k.Items, func(it KeptItem) bool { return it.ID == "plain" }); i < 0 || !k.Items[i].Small {
		t.Fatal("the ended item is not kept small")
	}
	bo := w.person("only-contribute")
	restored := func(change func(*KeptItem)) *Book {
		s := &inMemory{items: map[string]KeptItem{}, sets: map[string][]byte{}}
		s.puts(k)
		it := s.items["plain"]
		change(&it)
		s.items["plain"] = it
		b, err := Restore(&memory{events: slices.Clone(w.store.events)}, s, 0, "host", w.now)
		w.must(err)
		return b
	}
	whole := func(*KeptItem) {}
	for number, want := range map[uint64]string{
		found:    fmt.Sprintf("entry %d says what was found", found),
		answered: fmt.Sprintf("entry %d was answered by ann", answered),
		1:        "there is no entry 1 of what was found",
	} {
		w.refused(restored(whole).Settle(number, "it writes", bo), want)
	}
	for what, c := range map[string]struct {
		change func(*KeptItem)
		anew   bool
	}{
		"a kept item":    {whole, false},
		"a damaged item": {func(it *KeptItem) { it.Whole = it.Whole[:len(it.Whole)/2] }, true},
	} {
		b := restored(c.change)
		if err := b.Settle(open, "it writes", bo); err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		it, _, err := b.Item("plain")
		w.must(err)
		if w := it.entry(open); w == nil || w.State != EntryAnswered || w.Answer != "it writes" || w.ByRole != "only-contribute" || !it.Ended {
			t.Errorf("%s holds the entries %+v", what, it.Entries)
		}
		if b.Anew() != c.anew {
			t.Errorf("%s: that the kept state was given up is %v", what, b.Anew())
		}
	}
}

func (w *world) restored(k *Kept, change func(*inMemory)) *Book {
	w.t.Helper()
	s := &inMemory{items: map[string]KeptItem{}, sets: map[string][]byte{}}
	s.puts(k)
	change(s)
	b, err := Restore(w.store, s, 0, "host", w.now)
	w.must(err)
	return b
}

func TestAnActFromBeforeAKeptStateIsNotRecordedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, far())
	by := satelle
	by.Act = "order 1"
	w.must(w.book.Create("sto_1", Created{Title: "one"}, by))
	_, made := w.book.Head()
	at := uint64(len(w.store.events))
	k, err := w.book.Keep()
	w.must(err)
	for what, change := range map[string]func(*inMemory){
		"kept":             func(*inMemory) {},
		"that cannot read": func(s *inMemory) { s.unread = errors.New("no acts") },
	} {
		if b := w.restored(k, change); !b.Did("order 1") || b.Did("order 2") {
			t.Errorf("a state %s does not say which act was done", what)
		}
		subject, sequence, ok, err := w.restored(k, change).Made("order 1")
		if err != nil || !ok || subject != "sto_1" || sequence != at {
			t.Errorf("a state %s says that the act made %q at event %d: %v, %v", what, subject, sequence, ok, err)
		}
		b := w.restored(k, change)
		if err := b.Note("host.checked", "", map[string]string{"Reason": "again"}, by); !errors.Is(err, ErrDone) {
			t.Errorf("a state %s lets the act be recorded again: %v", what, err)
		}
		if _, now := b.Head(); now != made {
			t.Errorf("a state %s recorded something", what)
		}
	}
}

func TestAChangeThatFindsAKeptItemDamagedAfterItRecordedSucceedsOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, far())
	w.must(w.book.Create("sto_1", Created{Title: "one", Revision: Revision{ID: "r"}}, owner))
	w.must(w.book.Do(w.starting("sto_1", ""), satelle, "host 1"))
	w.must(w.book.Finish(w.item("sto_1").Open[""].Answer(Passed, "good"), satelle))
	due, err := w.book.Due()
	w.must(err)
	w.must(w.book.Do(due[0], satelle, ""))
	k, err := w.book.Keep()
	w.must(err)
	b := w.restored(k, func(s *inMemory) {
		it := s.items["sto_1"]
		if !it.Small {
			t.Fatal("the ended item is not kept small")
		}
		it.Whole = it.Whole[:len(it.Whole)/2]
		s.items["sto_1"] = it
	})
	before := len(w.store.events)
	changed, err := b.Tag([]string{"sto_1"}, []string{"blue"}, nil, "", orchestrator)
	if err != nil || !slices.Equal(changed, []string{"sto_1"}) {
		t.Errorf("the tag was recorded, and the change says %v, %v", changed, err)
	}
	it, _, err := b.Item("sto_1")
	w.must(err)
	if len(w.store.events) != before+1 || !slices.Contains(it.Tags, "blue") {
		t.Errorf("%d events were recorded, and the tags are %v", len(w.store.events)-before, it.Tags)
	}
}

func TestABookSaysOnceWhyItGaveUpItsKeptState(t *testing.T) {
	t.Parallel()
	w := newWorld(t, far())
	early, err := w.book.Keep()
	w.must(err)
	w.must(w.book.Create("sto_1", Created{Title: "one", Revision: Revision{ID: "r"}}, owner))
	sequence, hash := w.book.Head()
	w.must(w.book.Do(w.starting("sto_1", ""), satelle, "host 1"))
	w.must(w.book.Finish(w.item("sto_1").Open[""].Answer(Passed, "good"), satelle))
	due, err := w.book.Due()
	w.must(err)
	w.must(w.book.Do(due[0], satelle, ""))
	k, err := w.book.Keep()
	w.must(err)
	cut := func(change func(*KeptItem)) func(*inMemory) {
		return func(s *inMemory) {
			it := s.items["sto_1"]
			change(&it)
			s.items["sto_1"] = it
		}
	}
	for what, c := range map[string]struct {
		kept   *Kept
		change func(*inMemory)
		says   int
		unfit  bool
	}{
		"a good state":                {k, func(*inMemory) {}, 0, false},
		"a cut item":                  {k, cut(func(it *KeptItem) { it.Whole = it.Whole[:len(it.Whole)/2] }), 1, false},
		"a cut row":                   {k, cut(func(it *KeptItem) { it.Row = it.Row[:len(it.Row)/2] }), 1, false},
		"a cut rest":                  {k, func(s *inMemory) { s.rest = s.rest[:len(s.rest)/2] }, 1, false},
		"no sets":                     {k, func(s *inMemory) { clear(s.sets) }, 1, false},
		"an entry that cannot follow": {early, func(s *inMemory) { s.sequence, s.hash = sequence, hash }, 1, true},
	} {
		b := w.restored(c.kept, c.change)
		var said []error
		b.Loses(func(why error) (done func(), err error) {
			said = append(said, why)
			return func() {}, nil
		})
		for range 2 {
			it, found, err := b.Item("sto_1")
			if err != nil || !found || !it.Ended {
				t.Errorf("with %s the story is %+v, %v, %v", what, it, found, err)
			}
			_, _, err = b.Born("sto_1")
			w.must(err)
		}
		if len(said) != c.says || c.says != 0 && errors.As(said[0], new(Unfit)) != c.unfit {
			t.Errorf("with %s the book says %v", what, said)
		}
		w.must(b.Restart())
		if len(said) != c.says {
			t.Errorf("with %s a new start on request is told as a loss: %v", what, said)
		}
	}
}
