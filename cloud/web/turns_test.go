package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestAPageThatWaitsTooLongIsRefusedAndTheNextOneGetsItsTurn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		leave := make(chan struct{})
		gate := newTurns(atWork, atWait).gate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-leave }))
		ask := func() <-chan *httptest.ResponseRecorder {
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				out := httptest.NewRecorder()
				gate.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/", nil))
				done <- out
			}()
			synctest.Wait()
			return done
		}
		var under []<-chan *httptest.ResponseRecorder
		for range atWork {
			under = append(under, ask())
		}
		waits := ask()
		time.Sleep(longWait - 1)
		synctest.Wait()
		select {
		case out := <-waits:
			t.Errorf("a page is answered %d before it waited %s", out.Code, longWait)
			return
		default:
		}
		time.Sleep(1)
		synctest.Wait()
		late := <-waits
		if late.Code != http.StatusServiceUnavailable || late.Header().Get("Retry-After") != "5" || strings.Count(late.Body.String(), "\n") != 1 {
			t.Errorf("after %s a page that waits is answered %d %v %q", longWait, late.Code, late.Header(), late.Body)
		}
		next := ask()
		leave <- struct{}{}
		synctest.Wait()
		close(leave)
		for _, done := range append(under, next) {
			if out := <-done; out.Code != http.StatusOK {
				t.Errorf("a page that had its turn is answered %d", out.Code)
			}
		}
	})
}

func TestAWaitingCallLeavesItsTurnToOthers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		all, over := newTurns(atWork, atWait), make(chan struct{})
		gate := all.gate(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/waits" {
				mine := r.Context().Value(turnKey{}).(*place)
				mine.leave(false)
				<-over
				if !mine.take(r.Context()) {
					busy(out)
				}
			}
		}))
		done := make(chan int, waitsOfAll)
		for range cap(done) {
			go func() {
				out := httptest.NewRecorder()
				gate.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/waits", nil))
				done <- out.Code
			}()
			synctest.Wait()
		}
		if len(all.held)+len(all.work) != 0 {
			t.Errorf("%d waiting calls hold %d turns and %d places", cap(done), len(all.work), len(all.held))
		}
		began, out := time.Now(), httptest.NewRecorder()
		gate.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/", nil))
		if out.Code != http.StatusOK || !time.Now().Equal(began) {
			t.Errorf("a page beside waiting calls is answered %d, or only later", out.Code)
		}
		close(over)
		for range cap(done) {
			if code := <-done; code != http.StatusOK {
				t.Errorf("a call that waited is answered %d", code)
			}
		}
		left := &place{turns: all}
		if !left.take(t.Context()) {
			t.Fatal("no turn is free")
		}
		left.leave(true)
		if left.take(t.Context()) || len(all.held)+len(all.work) != 0 {
			t.Errorf("a call that is over takes a turn, or keeps one: %d and %d", len(all.work), len(all.held))
		}
	})
}

func TestOnlySoManyQuestionsWaitForAClientAndForAll(t *testing.T) {
	t.Parallel()
	w := waits{of: map[int64]int{}}
	for range waitsOfOne {
		if err := w.begin(1); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.begin(1); err == nil || !strings.Contains(err.Error(), "at most 4 of one client, and 64 in all") {
		t.Errorf("a client with %d waits begins another: %v", waitsOfOne, err)
	}
	w.end(1)
	if err := w.begin(1); err != nil {
		t.Errorf("after one ended the next is refused: %v", err)
	}
	for i := range waitsOfAll - waitsOfOne {
		if err := w.begin(int64(2 + i/waitsOfOne)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.begin(99); err == nil {
		t.Errorf("%d waits are held at once", waitsOfAll+1)
	}
}
