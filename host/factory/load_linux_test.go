package factory_test

import (
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestTheFullestMemoryDiskCounts(t *testing.T) {
	temporary := filepath.Join(t.TempDir(), "in memory", "deep")
	measures := factory.FullOf
	hosttest.Disks(t)
	at := filepath.Dir(temporary)
	hosttest.Write(t, filepath.Join(temporary, "a"), "")
	t.Setenv("TMPDIR", temporary)
	full := func(at, percent string) { hosttest.Write(t, filepath.Join(factory.ProcDir, "full", at), percent) }
	full("tmp", "20")
	full(factory.SharedMemory, "30.04")
	full(at, "85")
	mounted := "/dev/sda1 / ext4 rw 0 0\ntmpfs /tmp tmpfs rw 0 0\nshm /dev/shm tmpfs rw 0 0\n"
	escaped := filepath.Join(filepath.Dir(at), `in\040memory`)
	for what, c := range map[string]struct {
		mounts string
		want   cloud.Measure
		has    bool
	}{
		"the temporary folder of the service": {mounted + "ramfs " + escaped + " ramfs rw 0 0\n", cloud.Measure{Name: "memory disk", Value: 85, Of: at}, true},
		"that folder on a disk":               {mounted + "/dev/sdb1 " + escaped + " ext4 rw 0 0\n", cloud.Measure{Name: "memory disk", Value: 30, Of: factory.SharedMemory}, true},
		"no file system in memory":            {"/dev/sda1 / ext4 rw 0 0\n", cloud.Measure{}, false},
		"one without a size":                  {"none / tmpfs rw 0 0\n", cloud.Measure{}, false},
	} {
		hosttest.Write(t, filepath.Join(factory.ProcDir, "mounts"), c.mounts)
		if got, has := factory.MemoryDisk(); got != c.want || has != c.has {
			t.Errorf("%s: %+v, %t, and not %+v", what, got, has, c.want)
		}
	}
	if percent, sized, err := measures(factory.SharedMemory); err != nil || !sized || percent < 0 || percent > 100 {
		t.Errorf("%s is %v%% full, sized %t: %v", factory.SharedMemory, percent, sized, err)
	}
}
