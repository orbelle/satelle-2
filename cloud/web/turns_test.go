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
		gate := newTurns().gate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-leave }))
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
