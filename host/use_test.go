package host

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

func runs(t *testing.T, pid, parent, ticks, megabytes int) {
	t.Helper()
	dir := filepath.Join(procDir, strconv.Itoa(pid))
	write(t, filepath.Join(dir, "stat"), fmt.Sprintf("%d (a (b) c) S %d 1 1 0 -1 4 0 0 0 0 %d 0 %d 0 20 0 1 0 5 0 0\n", pid, parent, ticks-ticks/2, ticks/2))
	write(t, filepath.Join(dir, "smaps_rollup"), fmt.Sprintf("0-f ---p 0 00:00 0 [rollup]\nRss: %d kB\nPss: %d kB\n", megabytes<<11, megabytes<<10))
}

func TestTheUseOfAMachineIsDividedByFactory(t *testing.T) {
	ownFolder(t)
	proc(t)
	p, self := newPool(t, nil), os.Getpid()
	a, b := t.TempDir(), t.TempDir()
	file := func(root, name string) string {
		return (&Factory{Root: root}).runtime("running", "script-"+name+byKeeper)
	}
	begins := func(root, name string, pid int) {
		write(t, file(root, name), fmt.Sprintf("%d\nMon Jan  1 00:00:00 2024\n", pid))
	}
	ends := func(pid int) { must(t, os.RemoveAll(filepath.Join(procDir, strconv.Itoa(pid)))) }
	used := func(megabytes int64, processors float64) cloud.Use {
		megabytes <<= 20
		return cloud.Use{Memory: &megabytes, Processors: &processors}
	}
	unmeasured := func(megabytes int64) cloud.Use {
		u := used(megabytes, 0)
		u.Processors = nil
		return u
	}
	reads := func(when string, inA, inB, rest cloud.Use) {
		t.Helper()
		p.now = p.now.Add(measuring)
		p.read(p.now)
		must(t, p.measure(p.now))
		s, err := readSharing()
		must(t, err)
		if want := map[string]cloud.Use{a: inA, b: inB}; !reflect.DeepEqual(s.Uses, want) || s.Rest == nil || !reflect.DeepEqual(*s.Rest, rest) {
			t.Fatalf("%s the use is %v with the rest %v, and not %v with %v", when, s.Uses, s.Rest, want, rest)
		}
		if d := p.divided(a); d == nil || !reflect.DeepEqual(*d, cloud.Division{Here: inA, Others: inB}) {
			t.Fatalf("%s one factory is told %v", when, d)
		}
	}
	p.joined(a, b)
	runs(t, 1, 0, 9000, 900)
	runs(t, self, 1, 100, 50)
	runs(t, 2000001, self, 1000, 10)
	runs(t, 2000002, 2000001, 500, 200)
	runs(t, 2000003, self, 10, 5)
	runs(t, 2000004, 1, 700, 70)
	begins(a, "long", 2000001)
	begins(b, "stale", 2000004)
	reads("at the first reading", unmeasured(210), unmeasured(0), unmeasured(55))

	runs(t, 2000002, 2000001, 2000, 300)
	runs(t, 2000005, self, 300, 20)
	runs(t, 2000004, 1, 9700, 70)
	begins(b, "new", 2000005)
	runs(t, self, 1, 850, 50)
	reads("after a run began", used(310, 1), used(20, 0.2), used(55, 0.5))

	ends(2000001)
	ends(2000002)
	p.meter.spent.notes(a, file(a, "long"), 45*time.Second)
	p.meter.spent.notes(b, file(b, "short"), 3*time.Second)
	runs(t, self, 1, 850+4500+300, 50)
	reads("after one ended and one came and went", used(0, 1), used(20, 0.2), used(55, 0))

	ends(2000005)
	runs(t, self, 1, 850+4500+300+300, 50)
	reads("while a run that ended is not counted yet", used(0, 0), used(0, 0), used(55, 0))
	p.meter.spent.notes(b, file(b, "new"), 6*time.Second)
	runs(t, self, 1, 850+4500+300+600, 50)
	reads("when it is", used(0, 0), used(0, 0.2), used(55, 0))

	runs(t, 2000006, self, 0, 0)
	begins(a, "closed", 2000006)
	must(t, os.Remove(filepath.Join(procDir, "2000006", "smaps_rollup")))
	write(t, filepath.Join(procDir, "2000006", "status"), "VmRSS: 90 kB\nRssAnon: 20480 kB\nRssFile: 9 kB\nRssShmem: 10240 kB\n")
	reads("where only the state of a program can be read", used(30, 0), used(0, 0), used(55, 0))
	write(t, filepath.Join(procDir, "2000006", "status"), "VmRSS: 90 kB\nRssAnon: some\n")
	reads("where the memory of a program cannot be read", cloud.Use{Processors: used(0, 0).Processors}, used(0, 0), used(55, 0))
	write(t, filepath.Join(procDir, "2000006", "status"), "State: Z (zombie)\n")
	reads("where a program has ended", used(0, 0), used(0, 0), used(55, 0))

	must(t, os.RemoveAll(procDir))
	reads("where nothing can be read", cloud.Use{}, cloud.Use{}, cloud.Use{})
	must(t, p.leaves(b, p.now))
	if s, err := readSharing(); err != nil || s.Uses != nil || s.Rest != nil || p.divided(a) != nil {
		t.Errorf("with one factory left the use is still divided: %+v, %v", s, err)
	}
}
