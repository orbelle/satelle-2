package reqtrace

import (
	"sync"
	"testing"
	"time"
)

func TestStepsAttributeToTheirRequestAC1(t *testing.T) {
	work := make(chan struct{})
	var other sync.WaitGroup
	other.Go(func() {
		<-work
		Add(Commit, time.Hour)
		Add(Postgres, time.Hour)
	})
	trace, end := Begin()
	stop := Time(Load)
	inner := Time(Load)
	Add(Postgres, 3*time.Millisecond)
	time.Sleep(2 * time.Millisecond)
	inner()
	loaded := stop()
	Add(Postgres, 5*time.Millisecond)
	close(work)
	other.Wait()
	end()
	Add(Postgres, time.Hour)

	if got := trace.Spent(Load); got != loaded || got < 2*time.Millisecond {
		t.Errorf("AC1: load %s, the outer step took %s", got, loaded)
	}
	if got := trace.Spent(Postgres); got != 8*time.Millisecond {
		t.Errorf("AC1: postgres %s, want 8ms from this goroutine only", got)
	}
	if got := trace.PostgresOutside(); got != 5*time.Millisecond {
		t.Errorf("AC1: postgres outside load and commit %s, want 5ms", got)
	}
	if got := trace.Spent(Commit); got != 0 {
		t.Errorf("AC1: another goroutine's commit counted: %s", got)
	}
}

func TestADetachedGoroutineARequestStartsCountsNothingToIt(t *testing.T) {
	trace, end := Begin()
	defer end()
	var watcher sync.WaitGroup
	watcher.Go(func() {
		Detach()
		Add(Postgres, time.Hour)
		Time(Load)()
	})
	watcher.Wait()
	if got := trace.Spent(Postgres) + trace.Spent(Load); got != 0 {
		t.Errorf("a detached goroutine counted %s to the request that started it", got)
	}
}

func TestTracesEndWithTheirRequestAndLeaveTheGoroutineUnlabelled(t *testing.T) {
	first, end := Begin()
	end()
	second, end := Begin()
	Add(Postgres, time.Millisecond)
	end()
	Add(Postgres, time.Hour)
	if first.Spent(Postgres) != 0 || second.Spent(Postgres) != time.Millisecond {
		t.Errorf("postgres %s then %s, want 0 then 1ms", first.Spent(Postgres), second.Spent(Postgres))
	}
	if profLabel() != nil {
		t.Error("the goroutine keeps its request's label after the request ends")
	}
}

func TestNoTraceMeasuresNothing(t *testing.T) {
	stop := Time(Commit)
	time.Sleep(time.Millisecond)
	if d := stop(); d < time.Millisecond {
		t.Errorf("an untraced step still times itself: %s", d)
	}
	Add(Postgres, time.Second)
	if count.Load() != 0 {
		t.Errorf("%d traces open", count.Load())
	}
}
