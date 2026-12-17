package gate

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func liveWaiters(t *testing.T, ctx context.Context, resource string) int {
	t.Helper()
	q, err := Queue(ctx, resource)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range q {
		if e.Live {
			n++
		}
	}
	return n
}

func queueWaitOf(t *testing.T, err error) *QueueWaitError {
	t.Helper()
	var w *QueueWaitError
	if !errors.As(err, &w) || !errors.Is(err, ErrQueueWait) {
		t.Fatalf("want a queue wait, got %v", err)
	}
	return w
}

func TestAC1ACapacityAdmitsThatManyRunsAtOnceAndTheNextWaits(t *testing.T) {
	ctx := WithSlotDir(t.Context(), t.TempDir())
	const n = 3
	took := make(chan *os.File, n)
	failed := make(chan error, n)
	for range n {
		go func() {
			slot, err := AcquireSlot(ctx, "go-test", n, Ticket{}, 5*time.Second)
			if err != nil {
				failed <- err
				return
			}
			took <- slot
		}()
	}
	var held []*os.File
	for range n {
		select {
		case slot := <-took:
			held = append(held, slot)
		case err := <-failed:
			t.Fatalf("AC1: one of %d runs on a resource of capacity %d did not proceed: %v", n, n, err)
		}
	}
	defer func() {
		for _, f := range held {
			f.Close()
		}
	}()
	names := map[string]bool{}
	for _, f := range held {
		names[f.Name()] = true
	}
	if len(names) != n {
		t.Fatalf("AC1: %d runs share slot files: %v", n, names)
	}

	_, err := AcquireSlot(ctx, "go-test", n, Ticket{}, 50*time.Millisecond)
	if w := queueWaitOf(t, err); w.Resource != "go-test" || w.Busy != n || w.Capacity != n {
		t.Fatalf("AC1: the run past capacity waited as %+v", w)
	}

	next := make(chan error, 1)
	go func() {
		slot, err := AcquireSlot(ctx, "go-test", n, Ticket{}, 0)
		if slot != nil {
			slot.Close()
		}
		next <- err
	}()
	until(t, "the run past capacity queued", func() bool { return liveWaiters(t, ctx, "go-test") == 1 })
	select {
	case err := <-next:
		t.Fatalf("AC1: the run past capacity proceeded while %d ran: %v", n, err)
	case <-time.After(100 * time.Millisecond):
	}
	held[1].Close()
	select {
	case err := <-next:
		if err != nil {
			t.Fatalf("AC1: the waiting run after one ended: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AC1: the waiting run did not proceed when a slot freed")
	}
}

func TestAC1AResourceWithoutCapacityAdmitsOneRun(t *testing.T) {
	ctx := WithSlotDir(t.Context(), t.TempDir())
	slot, err := AcquireResourceTicket(ctx, "pr", Ticket{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	_, err = AcquireResourceTicket(ctx, "pr", Ticket{}, 50*time.Millisecond)
	if w := queueWaitOf(t, err); w.Busy != 1 || w.Capacity != 1 || w.Resource != "pr" {
		t.Fatalf("AC1: a second run on a resource without capacity: %+v", w)
	}
	_, err = AcquireSlot(ctx, "pr", 0, Ticket{}, 50*time.Millisecond)
	if w := queueWaitOf(t, err); w.Capacity != 1 {
		t.Fatalf("AC1: capacity 0 admits %d runs", w.Capacity)
	}
}

func TestAC1WaitersPastCapacityAreServedInArrivalOrder(t *testing.T) {
	ctx := WithSlotDir(t.Context(), t.TempDir())
	a, err := AcquireSlot(ctx, "go-test", 2, Ticket{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	b, err := AcquireSlot(ctx, "go-test", 2, Ticket{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	order := make(chan string, 2)
	release := make(chan struct{})
	for i, name := range []string{"first", "second"} {
		go func() {
			slot, err := AcquireSlot(ctx, "go-test", 2, Ticket{}, 0)
			if err != nil {
				t.Error(err)
				order <- ""
				return
			}
			order <- name
			<-release
			slot.Close()
		}()
		until(t, name+" queued", func() bool { return liveWaiters(t, ctx, "go-test") == i+1 })
	}
	a.Close()
	if got := <-order; got != "first" {
		t.Fatalf("AC1: a freed slot went to %q before the first waiter", got)
	}
	select {
	case got := <-order:
		t.Fatalf("AC1: %q proceeded with both slots busy", got)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if got := <-order; got != "second" {
		t.Fatalf("AC1: the second waiter: %q", got)
	}
}

func TestAC4AQueueWaitNamesTheResourceAndItsBusySlots(t *testing.T) {
	ctx := WithSlotDir(t.Context(), t.TempDir())
	for range 2 {
		slot, err := AcquireSlot(ctx, "go-test", 2, Ticket{}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer slot.Close()
	}
	prev := QueueWait
	QueueWait = 60 * time.Millisecond
	t.Cleanup(func() { QueueWait = prev })
	f := &factory.Factory{Dir: t.TempDir()}
	capacity := 2
	def := kernel.Gate{Kind: "check", Command: "test", Resource: "go-test", Capacity: &capacity}
	results, err := executeSuite(ctx, f, "", &factory.Item{}, []check{{name: "unit", definition: def}}, factory.CheckResult{Result: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	r := results[0]
	if r.Result != "wait" || r.Cause != "queue" || r.Slots == nil || *r.Slots != (factory.Slots{Resource: "go-test", Busy: 2, Capacity: 2}) {
		t.Fatalf("AC4: queue wait %+v slots %+v", r, r.Slots)
	}
	out, err := f.Blob(r.Output)
	if err != nil || !strings.Contains(string(out), "go-test, 2 of 2 slots busy") {
		t.Fatalf("AC4: wait output %q (%v)", out, err)
	}
	held, err := SlotHolders(ctx, "go-test", 2)
	if err != nil || len(held) != 2 {
		t.Fatalf("AC4: holders %+v %v", held, err)
	}
}

const holdSlotsEnv = "SATELLE_TEST_HOLD_SLOTS"

func TestAC5ASlotWhoseHolderIsKilledIsFreeForTheNextSweep(t *testing.T) {
	if dir := os.Getenv(holdSlotsEnv); dir != "" {
		ctx := WithSlotDir(context.Background(), dir)
		var slots []*os.File
		for range 2 {
			slot, err := AcquireSlot(ctx, "go-test", 2, Ticket{Key: "sto_killed@rev"}, 5*time.Second)
			if err != nil {
				os.Stdout.WriteString("failed: " + err.Error() + "\n")
				os.Exit(1)
			}
			slots = append(slots, slot)
		}
		os.Stdout.WriteString("held\n")
		time.Sleep(time.Hour)
		runtime.KeepAlive(slots)
		os.Exit(0)
	}
	dir := t.TempDir()
	ctx := WithSlotDir(t.Context(), dir)
	holder := exec.Command(os.Args[0], "-test.run=^TestAC5ASlotWhoseHolderIsKilledIsFreeForTheNextSweep$")
	holder.Env = append(os.Environ(), holdSlotsEnv+"="+dir, "TMPDIR="+t.TempDir())
	stdout, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		holder.Process.Kill()
		holder.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "held\n" {
		t.Fatalf("AC5: the holder process: %q %v", line, err)
	}
	held, err := SlotHolders(ctx, "go-test", 2)
	if err != nil || len(held) != 2 || held[0].PID != holder.Process.Pid || held[1].PID != holder.Process.Pid {
		t.Fatalf("AC5: holders before the kill %+v %v", held, err)
	}
	_, err = AcquireSlot(ctx, "go-test", 2, Ticket{}, 50*time.Millisecond)
	if w := queueWaitOf(t, err); w.Busy != 2 {
		t.Fatalf("AC5: before the kill %+v", w)
	}

	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	holder.Wait()

	held, err = SlotHolders(ctx, "go-test", 2)
	if err != nil || len(held) != 0 {
		t.Fatalf("AC5: holders after the kill %+v %v", held, err)
	}
	for i := range 2 {
		slot, err := AcquireSlot(ctx, "go-test", 2, Ticket{}, 5*time.Second)
		if err != nil {
			t.Fatalf("AC5: slot %d of the killed holder is not free: %v", i, err)
		}
		defer slot.Close()
	}
	if n := liveWaiters(t, ctx, "go-test"); n != 0 {
		t.Fatalf("AC5: %d waiters left behind", n)
	}
}

func TestAC5ARunThatEndsFreesItsSlot(t *testing.T) {
	ctx := WithSlotDir(t.Context(), t.TempDir())
	slot, err := AcquireSlot(ctx, "go-test", 2, Ticket{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if held, _ := SlotHolders(ctx, "go-test", 2); len(held) != 1 {
		t.Fatalf("AC5: holders while running %+v", held)
	}
	slot.Close()
	if held, err := SlotHolders(ctx, "go-test", 2); err != nil || len(held) != 0 {
		t.Fatalf("AC5: holders after the run ended %+v %v", held, err)
	}
}
