package pages_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *world) workedOut() int {
	w.source.mu.Lock()
	defer w.source.mu.Unlock()
	return w.source.states
}

func (w *world) opening(do func(context.Context) error) {
	w.source.mu.Lock()
	defer w.source.mu.Unlock()
	w.source.opening = do
}

func (w *world) asksFor(ctx context.Context, path, person string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.WithValue(ctx, personKey{}, person), "GET", path, nil)
	r.Header.Set("Person", person)
	return w.answered(r)
}

func (w *world) holdsOpening() (release func()) {
	held := make(chan struct{})
	w.opening(func(ctx context.Context) error {
		select {
		case <-held:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	return func() {
		w.opening(nil)
		close(held)
	}
}

func TestManyWhoAskTogetherHaveASectionWorkedOutOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		w.source.beat(cloud.Host{ID: 4, Machine: "nut", Prime: true, Serves: true})
		p := w.answers()
		page := func(path string) func(string) (string, error) {
			return func(person string) (string, error) {
				rec := w.asksFor(t.Context(), path, person)
				body := rec.Body.String()
				if own := person + "@example.com"; rec.Code != http.StatusOK || !strings.Contains(body, own) || strings.Count(body, "@example.com") != 1 {
					return "", fmt.Errorf("the page of %s answers %d without the name of that person, or with another:\n%s", person, rec.Code, words(body))
				}
				return strings.ReplaceAll(strings.ReplaceAll(body, person, ""), `aria-hidden="true">`+strings.ToUpper(person[:1]), ""), nil
			}
		}
		question, err := query.ReadShort(map[string]json.RawMessage{"stories": json.RawMessage(`{}`), "actions": json.RawMessage(`{}`)}, false)
		w.must(err)
		for what, asks := range map[string]func(person string) (string, error){
			"Active":              page(home),
			"the list of stories": page(listed),
			"Status":              page(home + "status"),
			"an answer": func(string) (string, error) {
				a, err := p.Overview(t.Context(), "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)
				return fmt.Sprintf("%+v", a.Data.(pages.OverviewAnswer).Runs), err
			},
			"an answer with rows": func(string) (string, error) {
				all := p.Read(t.Context(), []pages.Reading{{Factory: "fac_1", Question: question}}, false, func(_ string, err error) error { return err })
				text, err := json.Marshal(all)
				return string(text), errors.Join(err, all[0].Err)
			},
		} {
			before := w.workedOut()
			release := w.holdsOpening()
			var wait sync.WaitGroup
			got := make([]string, 50)
			ask := func(i int) {
				var err error
				if got[i], err = asks(fmt.Sprintf("zoe%02d", i)); err != nil {
					t.Errorf("%s: %v", what, err)
				}
			}
			for i := range 25 {
				wait.Go(func() { ask(i) })
			}
			synctest.Wait()
			first := w.workedOut() - before
			release()
			wait.Wait()
			for i := 25; i < 50; i++ {
				ask(i)
			}
			most := 1
			if what == "an answer with rows" {
				most = 2
			}
			if all := w.workedOut() - before; first != 1 || all != most {
				t.Errorf("for 50 who ask within a second %s is read %d times, and %d times while the first is under way", what, all, first)
			}
			if same := slices.Compact(got); len(same) != 1 || same[0] == "" {
				t.Errorf("50 who ask for %s within a second get %d different answers", what, len(same))
			}
			time.Sleep(time.Second)
		}
		time.Sleep(time.Hour)
	})
}

func TestWhoeverWaitsGetsTheSectionWhenTheFirstCallBreaksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		w.page(home)
		for _, others := range []int{3, 0} {
			time.Sleep(time.Minute)
			before, release := w.workedOut(), w.holdsOpening()
			ctx, breaks := context.WithCancel(t.Context())
			var wait sync.WaitGroup
			wait.Go(func() { w.asksFor(ctx, listed, "ann") })
			synctest.Wait()
			for range others {
				wait.Go(func() {
					if rec := w.asksFor(t.Context(), listed, "bo"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Ode to rain") {
						t.Errorf("who waits is answered %d: %s", rec.Code, rec.Body)
					}
				})
			}
			synctest.Wait()
			breaks()
			synctest.Wait()
			want := 1
			if others == 0 {
				want = 2
				wait.Wait()
				w.opening(nil)
				w.page(listed)
			}
			release()
			wait.Wait()
			if n := w.workedOut() - before; n != want {
				t.Errorf("with %d who wait, the list is worked out %d times, and not %d", others, n, want)
			}
		}
		time.Sleep(time.Hour)
	})
}

func TestASectionIsGivenToNobodyAfterASecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		w.page(home)
		for _, took := range []time.Duration{0, 600 * time.Millisecond} {
			time.Sleep(time.Minute)
			before := w.workedOut()
			is := func(when string, want int) {
				t.Helper()
				w.page(listed)
				if n := w.workedOut() - before; n != want {
					t.Errorf("when it took %s, %s the list has been worked out %d times, and not %d", took, when, n, want)
				}
			}
			w.opening(func(context.Context) error {
				time.Sleep(took)
				return nil
			})
			is("at once", 1)
			w.opening(nil)
			time.Sleep(999*time.Millisecond - took)
			is("just before the second is over", 1)
			time.Sleep(time.Millisecond)
			is("after a second", 2)
		}
		time.Sleep(time.Hour)
	})
}

func TestAFaultIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		w.page(home)
		p := w.answers()
		answers := func() int {
			if _, err := p.Stories(t.Context(), "fac_1", pages.Filter{}, 1); err != nil {
				return http.StatusInternalServerError
			}
			return http.StatusOK
		}
		for what, fault := range map[string]func(context.Context) error{
			"a fault":  func(context.Context) error { return errors.New("the store does not answer") },
			"a broken": func(context.Context) error { panic("the store is broken") },
		} {
			time.Sleep(time.Minute)
			w.opening(fault)
			if page, answer := w.get(listed).Code, answers(); page != http.StatusInternalServerError || answer != page {
				t.Errorf("with %s store the list answers %d and a client %d", what, page, answer)
			}
			w.opening(nil)
			if page, answer := w.get(listed).Code, answers(); page != http.StatusOK || answer != page {
				t.Errorf("right after %s store the list answers %d and a client %d", what, page, answer)
			}
		}
		time.Sleep(time.Hour)
	})
}

func TestWhatIsKeptOfSectionsStaysWithinItsMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const most, size = 16 << 20, 2 << 20
		w := newWorld(t)
		w.create("sto_1", engine.Created{Title: "Ode", Text: strings.Repeat("It pours. ", size/10)})
		at := listed + "/sto_1?load="
		heap := func() int64 {
			var now runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&now)
			return int64(now.HeapAlloc)
		}
		w.page(at + "first")
		time.Sleep(time.Minute)
		before := heap()
		const pages = 3 * most / size
		for i := range pages {
			if n := len(w.page(fmt.Sprint(at, i))); n < size {
				t.Fatalf("the page of a long story has %d bytes", n)
			}
		}
		if grown := heap() - before; grown > 2*most {
			t.Errorf("after %d pages of %d bytes within a second the server holds %d bytes more", pages, size, grown)
		}
		made := w.workedOut()
		if w.page(fmt.Sprint(at, pages-1)); w.workedOut() != made {
			t.Error("the newest page is not kept")
		}
		if w.page(at + "0"); w.workedOut() != made+1 {
			t.Error("the oldest page is still kept")
		}
		time.Sleep(time.Hour)
	})
}
