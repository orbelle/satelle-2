package ledgerpg

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// bearer authenticates one token as bob.
type bearer struct{}

func (bearer) Authenticate(token string) (string, error) {
	if token == "bob-token" {
		return "bob", nil
	}
	return "", hub.ErrUnauthenticated
}

// serve is process A's /v1: its own pool, cached State and listener.
func serve(t *testing.T, u, id string) (*httptest.Server, *Listener) {
	t.Helper()
	db := openDB(t, u)
	l := db.Listen()
	t.Cleanup(l.Close)
	f := &factory.Factory{Store: factory.NewCachedLedger(db.Store(id)), Dir: t.TempDir()}
	srv := httptest.NewServer(hub.Server{Factory: f, Auth: bearer{}, Changes: func() <-chan struct{} { return l.Changed(id) }})
	t.Cleanup(srv.Close)
	listening(t, l)
	return srv, l
}

// listening waits until l listens and returns its backend PID.
func listening(t *testing.T, l *Listener) uint32 {
	t.Helper()
	for {
		ch, pid := l.Listening()
		if pid != 0 {
			return pid
		}
		select {
		case <-ch:
		case <-time.After(30 * time.Second):
			t.Fatal("the listener never listened")
		}
	}
}

type polled struct {
	at    time.Time
	reply hub.Reply
	err   error
}

// poll long-polls srv for the events after after, answering on the channel.
func poll(srv *httptest.Server, after uint64) <-chan polled {
	out := make(chan polled, 1)
	go func() {
		req, _ := http.NewRequest("GET", fmt.Sprintf("%s/v1/events?after=%d&wait=25s", srv.URL, after), nil)
		req.Header.Set("Authorization", "Bearer bob-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			out <- polled{time.Now(), hub.Reply{}, err}
			return
		}
		defer resp.Body.Close()
		var rep hub.Reply
		err = json.NewDecoder(resp.Body).Decode(&rep)
		if err == nil && resp.StatusCode != 200 {
			err = fmt.Errorf("%s: %s", resp.Status, rep.Error)
		}
		out <- polled{time.Now(), rep, err}
	}()
	return out
}

func headOf(t *testing.T, s *Store) uint64 {
	t.Helper()
	h, _, err := s.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	return h.Seq
}

// AC3: an append committed by one process wakes a long poll waiting on the
// other within 1s of the commit.
func TestAppendWakesLongPollOnAnotherProcess(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db) // process B
	srv, _ := serve(t, u, store.ID())
	after := headOf(t, store)
	waiting := poll(srv, after)
	// A fixed window, not a poll: the hub exposes no count of waiting polls,
	// and the assertion is that this one does NOT return before an append.
	time.Sleep(300 * time.Millisecond)
	select {
	case p := <-waiting:
		t.Fatalf("AC3: the poll returned before any append: %+v %v", p.reply, p.err)
	default:
	}
	grant(t, f, "ada")
	committed := time.Now()
	select {
	case p := <-waiting:
		if p.err != nil {
			t.Fatal(p.err)
		}
		if took := p.at.Sub(committed); testutil.Overran(took, time.Second) {
			t.Fatalf("AC3: the poll returned %s after the commit", took)
		}
		if len(p.reply.Events) != 1 || p.reply.Events[0].Seq != after+1 {
			t.Fatalf("AC3: the poll returned %+v", p.reply.Events)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AC3: the poll was not woken by the append")
	}
}

// AC3: when the listener's connection drops, every waiting poll is woken
// and reads what it missed: here an append whose notice never came.
func TestListenerDropWakesEveryPoll(t *testing.T) {
	db, u := newDB(t)
	store, _ := initFactory(t, db)
	id := store.ID()
	srv, l := serve(t, u, id)
	pid := listening(t, l)
	after := headOf(t, store)
	var polls []<-chan polled
	for range 3 {
		polls = append(polls, poll(srv, after))
	}
	// A fixed window, not a poll: the hub exposes no count of waiting polls,
	// so this gives the three time to reach it before the quiet commit.
	time.Sleep(300 * time.Millisecond)

	// Process B commits without a notice: the polls keep waiting.
	quiet := openDB(t, u)
	quiet.quiet = true
	if err := (&factory.Factory{Store: quiet.Store(id), Dir: t.TempDir()}).AddPrincipal("bob", "ada", kernelDeveloper); err != nil {
		t.Fatal(err)
	}
	// A fixed window, not a poll: the assertion is that no poll returns
	// without a notice or a drop, which no condition can signal.
	time.Sleep(1500 * time.Millisecond)
	for i, p := range polls {
		select {
		case got := <-p:
			t.Fatalf("poll %d returned without a notice or a drop: %+v %v", i, got.reply, got.err)
		default:
		}
	}

	// The listener's connection drops.
	if err := exec(t, u, `SELECT pg_terminate_backend($1)`, int64(pid)); err != nil {
		t.Fatal(err)
	}
	dropped := time.Now()
	for i, p := range polls {
		select {
		case got := <-p:
			if got.err != nil {
				t.Fatal(got.err)
			}
			if took := got.at.Sub(dropped); testutil.Overran(took, time.Second) {
				t.Fatalf("AC3: poll %d woke %s after the drop", i, took)
			}
			if len(got.reply.Events) != 1 || got.reply.Events[0].Seq != after+1 {
				t.Fatalf("AC3: poll %d read %+v", i, got.reply.Events)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("AC3: poll %d was not woken by the drop", i)
		}
	}

	// The listener listens again, and the next append wakes a poll.
	if again := listening(t, l); again == pid {
		t.Fatalf("listening on the dropped connection %d", pid)
	}
	waiting := poll(srv, after+1)
	// A fixed window, not a poll: the hub exposes no count of waiting polls,
	// so this lets the poll wait before the append that should wake it.
	time.Sleep(200 * time.Millisecond)
	if err := (&factory.Factory{Store: openDB(t, u).Store(id), Dir: t.TempDir()}).AddPrincipal("bob", "cy", kernelDeveloper); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-waiting:
		if got.err != nil || len(got.reply.Events) != 1 {
			t.Fatalf("AC3: after reconnecting: %+v %v", got.reply.Events, got.err)
		}
	case <-time.After(time.Second + 500*time.Millisecond):
		t.Fatal("AC3: an append after reconnecting did not wake the poll")
	}

}
