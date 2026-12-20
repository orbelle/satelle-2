//go:build perf

package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestAC2ACommandAnswersAsFastWhileAnotherHostStreamsObservations(t *testing.T) {
	h := newHostedHub(t)
	primary, nuc := streamingClients(t, h)
	toggle := parkToggle(t, primary, busyStory(t, h))
	command := func() time.Duration {
		t.Helper()
		return perf.Span(toggle).Wall
	}
	median := func(d []time.Duration) time.Duration {
		d = slices.Clone(d)
		slices.Sort(d)
		return d[len(d)/2]
	}
	var streaming atomic.Bool
	var sent, idle atomic.Int64
	done := make(chan struct{})
	stopped := make(chan error, 1)
	go func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				stopped <- nil
				return
			case <-tick.C:
			}
			if !streaming.Load() {
				idle.Add(1)
				continue
			}
			n := sent.Add(1)
			o := factory.Observation{ID: fmt.Sprintf("obs_stream_%d", n), Op: factory.OpTripwire, Item: "sess-nuc", At: time.Now(),
				Evidence: json.RawMessage(`{"harness":"claude","path":"/home/nuc/outside"}`)}
			origin := factory.Origin{Host: "nuc", Session: "sess-nuc"}
			if _, err := nuc.Command(context.Background(), hub.Command{Op: "observe", Observation: &o, Origin: origin}); err != nil {
				stopped <- err
				return
			}
		}
	}()
	for range 10 {
		command()
	}
	const rounds, per = 3, 9
	var quiet, busy []time.Duration
	for range rounds {
		var q, b []time.Duration
		for range per {
			q = append(q, command())
			time.Sleep(20 * time.Millisecond)
		}
		streaming.Store(true)
		until(t, sent.Load()+1, &sent)
		for range per {
			b = append(b, command())
			time.Sleep(20 * time.Millisecond)
		}
		streaming.Store(false)
		until(t, idle.Load()+1, &idle)
		quiet, busy = append(quiet, median(q)), append(busy, median(b))
	}
	close(done)
	if err := <-stopped; err != nil {
		t.Fatalf("AC2: the streaming host failed: %v", err)
	}
	t.Logf("AC2: %d observations streamed at 10 a second", sent.Load())
	perf.ReportDuration(t, "median-command-answer-with-no-observations-streaming", slices.Min(quiet), 2, 3*time.Millisecond)
	perf.ReportDuration(t, "median-command-answer-while-observations-stream", slices.Min(busy), 2, 3*time.Millisecond)
}

func TestAC3AnOutboxOfFiveThousandObservationsReachesTheHubWithinTheCommandTimeout(t *testing.T) {
	h := newHostedHub(t)
	nuc := h.host(t, "nuc")
	const queued = 5000
	queueOutbox(t, h, nuc, queued)
	var err error
	took := perf.Span(func() { err = nuc.Sync(t.Context(), false) }).Wall
	if err != nil {
		t.Fatalf("AC3: the sync of %d queued observations: %v", queued, err)
	}
	t.Logf("AC3: %d observations in %d commands, the client's command timeout being %v", queued, h.commands.Load(), nuc.Timeout)
	perf.ReportDuration(t, "sync-of-five-thousand-queued-observations", took, 2, 500*time.Millisecond)
}

func until(t *testing.T, want int64, n *atomic.Int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for n.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("the streaming host did not reach %d in 10s", want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
