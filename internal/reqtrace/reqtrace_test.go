package reqtrace

import (
	"sync"
	"testing"
	"time"
)

func TestStepsAttributeToTheirRequestAC1(t *testing.T) {
	trace, end := Begin()
	stop := Time(Load)
	inner := Time(Load)
	Add(Postgres, 3*time.Millisecond)
	time.Sleep(2 * time.Millisecond)
	inner()
	loaded := stop()
	Add(Postgres, 5*time.Millisecond)
	var other sync.WaitGroup
	other.Go(func() {
		Add(Commit, time.Hour)
		Add(Postgres, time.Hour)
	})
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

func TestAC1StatementsAndWrittenBytesCountForTheirRequestOnly(t *testing.T) {
	trace, end := Begin()
	Statement(0)
	Statement(120)
	var other sync.WaitGroup
	other.Go(func() { Statement(1 << 20) })
	other.Wait()
	end()
	Statement(1 << 20)
	if trace.Statements() != 2 || trace.Written() != 120 {
		t.Errorf("AC1: %d statements and %d bytes written, want 2 and 120 from this goroutine only", trace.Statements(), trace.Written())
	}
}
