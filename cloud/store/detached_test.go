package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

type shelf struct {
	*desk
	gives   *store.Hub
	deleted []string
}

var theDoor, theKey = strings.Repeat("0a", 32), strings.Repeat("0b", 32)

func newShelf(t *testing.T) *shelf {
	t.Helper()
	s := &shelf{desk: newDesk(t)}
	hub, err := store.OpenHub(t.Context(), s.Server, nil)
	must(t, err)
	t.Cleanup(hub.Close)
	s.gives = hub
	s.keeps()
	return s
}

func (s *shelf) keeps() []cloud.Act {
	s.t.Helper()
	return s.with(s.t, s.prime, cloud.Beat{Term: s.term, Acts: true, AnswerAttachments: true}).Acts
}

func files(sums ...string) (all []ledger.Attachment) {
	for i, sum := range sums {
		all = append(all, ledger.Attachment{Name: string(rune('a'+i)) + ".png", Type: "image/png", Size: 3, SHA256: sum})
	}
	return all
}

func (s *shelf) answers(what, id string, since time.Time, sums ...string) error {
	s.t.Helper()
	return s.server.SendKept(s.t.Context(), s.ann, "trial", cloud.Act{ID: id, What: what, About: "sto_1", For: 7, Answer: cloud.Yes, Attachments: files(sums...)}, since)
}

func (s *shelf) takesAway(act string, n int, sum string, event uint64) {
	s.t.Helper()
	_, err := s.server.Detach(s.t.Context(), s.ann, "trial", cloud.Act{ID: cloud.DetachOf(act, n), What: cloud.ActDetach, About: "sto_1", For: event, At: "a.png"}, act, n, sum)
	must(s.t, err)
}

func (s *shelf) clears() {
	s.t.Helper()
	due, err := s.server.DueContent(s.t.Context())
	must(s.t, err)
	for _, c := range due {
		must(s.t, s.server.DropContent(s.t.Context(), c, func(_ context.Context, key string) error {
			s.deleted = append(s.deleted, key)
			return nil
		}))
	}
}

func (s *shelf) records(act string, evidence string) {
	s.t.Helper()
	s.events = ledger.Append(s.events, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "ann", ActorKind: ledger.KindPerson, Session: act, Host: cloud.Web, Operation: "noted", Subject: "sto_1", Evidence: evidence})
	_, err := s.hub.Add(s.t.Context(), s.prime, "trial", s.term, s.events[len(s.events)-1:])
	must(s.t, err)
}

func TestContentStaysUntilItsLastAttachmentIsTakenAway(t *testing.T) {
	t.Parallel()
	s := newShelf(t)
	must(t, s.answers(cloud.ActAnswer, "act_twice", time.Time{}, theDoor, theDoor))
	must(t, s.answers(cloud.ActAnswer, "act_other", time.Time{}, theDoor, theKey))
	held := func(when, sum string, want error) {
		t.Helper()
		key, err := s.gives.Content(t.Context(), s.prime, "trial", sum)
		if !errors.Is(err, want) || want == nil && !strings.HasSuffix(key, "/"+sum) {
			t.Errorf("%s a machine is given %q %v", when, key, err)
		}
	}
	for i, one := range []struct {
		act string
		n   int
	}{{"act_twice", 1}, {"act_other", 1}} {
		s.takesAway(one.act, one.n, theDoor, 0)
		s.clears()
		held("while an attachment still has it,", theDoor, nil)
		if len(s.deleted) != 0 {
			t.Errorf("after %d of 3 were taken away %q is deleted", i+1, s.deleted)
		}
	}
	s.takesAway("act_twice", 2, theDoor, 0)
	held("before the store deleted it,", theDoor, store.ErrNoContent)
	s.clears()
	s.clears()
	held("after the last was taken away,", theDoor, store.ErrNoContent)
	held("with another content,", theKey, nil)
	if len(s.deleted) != 1 || !strings.HasSuffix(s.deleted[0], "/"+theDoor) {
		t.Errorf("deleted is %q", s.deleted)
	}
}

func TestAnAnswerIsNotTakenWhenItsContentWasDeletedMeanwhile(t *testing.T) {
	t.Parallel()
	s := newShelf(t)
	now := func() time.Time {
		at, err := s.server.Now(t.Context())
		must(t, err)
		return at
	}
	must(t, s.answers(cloud.ActAnswer, "act_first", now(), theDoor))
	before := now()
	s.takesAway("act_first", 1, theDoor, 0)
	s.clears()
	var refused cloud.Fault
	if err := s.answers(cloud.ActAnswer, "act_late", before, theDoor); !errors.As(err, &refused) || refused.Status != 409 {
		t.Errorf("an answer whose content is gone is met with %v", err)
	}
	if acts, err := s.server.Acts(t.Context(), s.ann.ID, "trial", "act_late"); err != nil || len(acts) != 0 {
		t.Errorf("it is stored: %+v %v", acts, err)
	}
	if s.clears(); len(s.deleted) != 2 {
		t.Errorf("what came again with the answer that was refused stays: %q", s.deleted)
	}
	must(t, s.answers(cloud.ActAnswer, "act_first", now(), theDoor))
	if s.clears(); len(s.deleted) != 3 {
		t.Errorf("what came again with the form of the first answer stays: %q", s.deleted)
	}
	must(t, s.answers(cloud.ActAnswer, "act_late", now(), theDoor))
	if s.clears(); len(s.deleted) != 3 {
		t.Errorf("the content of a new answer is deleted: %q", s.deleted)
	}
}

func TestTakingAwayReachesTheLedgerOnceItsAnswerIsThere(t *testing.T) {
	t.Parallel()
	s := newShelf(t)
	const attached = `{"Attachments":[{"name":"a.png"}]}`
	for _, id := range []string{"act_early", "act_refused", "act_back", "act_known"} {
		must(t, s.answers(cloud.ActAnswer, id, time.Time{}, theDoor))
	}
	must(t, s.server.Send(t.Context(), s.ann, "trial", cloud.Act{ID: "act_request", What: cloud.ActRequest, Story: &cloud.Story{Text: "A lamp"}, Attachments: files(theDoor)}))
	must(t, s.server.TakeBack(t.Context(), s.ann, "trial", "act_back"))
	s.keeps()
	s.records("act_known", attached)
	s.takesAway("act_known", 1, theDoor, uint64(len(s.events)))
	for _, id := range []string{"act_early", "act_refused", "act_back"} {
		s.takesAway(id, 1, theDoor, 0)
	}
	_, err := s.server.Detach(t.Context(), s.ann, "trial", cloud.Act{ID: cloud.DetachOf("act_request", 1), What: cloud.ActDetach, At: "a.png"}, "act_request", 1, theDoor)
	must(t, err)
	detaches := func() (found []cloud.Act) {
		t.Helper()
		must(t, s.server.SendDetached(t.Context()))
		return slices.DeleteFunc(s.keeps(), func(a cloud.Act) bool { return a.What != cloud.ActDetach })
	}
	if got := detaches(); len(got) != 1 || got[0].ID != cloud.DetachOf("act_known", 1) || got[0].For != 2 {
		t.Errorf("before its answers are recorded the prime is given %+v", got)
	}
	s.records("act_refused", `{"Reason":"it said \"Attachments\":["}`)
	s.records("act_early", attached)
	if must(t, s.server.SendDetached(t.Context())); slices.ContainsFunc(s.with(t, s.prime, cloud.Beat{Term: s.term, Acts: true}).Acts, func(a cloud.Act) bool { return a.What == cloud.ActDetach }) {
		t.Error("a prime that knows no attachments is given what takes one away")
	}
	s.keeps()
	got := detaches()
	if len(got) != 2 || got[1].ID != cloud.DetachOf("act_early", 1) || got[1].By != "ann" || got[1].About != "sto_1" || got[1].At != "a.png" || got[1].For != 4 {
		t.Errorf("once its answer is recorded the prime is given %+v", got)
	}
	s.records(cloud.DetachOf("act_early", 1), "{}")
	s.records("act_request", attached)
	if got := detaches(); len(got) != 2 || got[1].ID != cloud.DetachOf("act_request", 1) || got[1].About != "sto_1" || got[1].For != uint64(len(s.events)) {
		t.Errorf("once the request is recorded the prime is given %+v", got)
	}
	s.records(cloud.DetachOf("act_request", 1), "{}")
	s.records(cloud.DetachOf("act_known", 1), "{}")
	if got := detaches(); len(got) != 0 {
		t.Errorf("what is recorded is given again: %+v", got)
	}
	if n := count(t, connect(t, s.Owner), "SELECT count(*) FROM cloud.detached WHERE NOT sent"); n != 0 {
		t.Errorf("%d still wait for an answer that does not come", n)
	}
}
