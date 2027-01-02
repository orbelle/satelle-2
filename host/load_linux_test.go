package host

import (
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
)

func TestTheFullestMemoryDiskCounts(t *testing.T) {
	temporary := filepath.Join(t.TempDir(), "in memory", "deep")
	measures := fullOf
	disks(t)
	at := filepath.Dir(temporary)
	write(t, filepath.Join(temporary, "a"), "")
	t.Setenv("TMPDIR", temporary)
	full := func(at, percent string) { write(t, filepath.Join(procDir, "full", at), percent) }
	full("tmp", "20")
	full(sharedMemory, "30.04")
	full(at, "85")
	mounted := "/dev/sda1 / ext4 rw 0 0\ntmpfs /tmp tmpfs rw 0 0\nshm /dev/shm tmpfs rw 0 0\n"
	escaped := filepath.Join(filepath.Dir(at), `in\040memory`)
	for what, c := range map[string]struct {
		mounts string
		want   cloud.Measure
		has    bool
	}{
		"the temporary folder of the service": {mounted + "ramfs " + escaped + " ramfs rw 0 0\n", cloud.Measure{Name: "memory disk", Value: 85, Of: at}, true},
		"that folder on a disk":               {mounted + "/dev/sdb1 " + escaped + " ext4 rw 0 0\n", cloud.Measure{Name: "memory disk", Value: 30, Of: sharedMemory}, true},
		"no file system in memory":            {"/dev/sda1 / ext4 rw 0 0\n", cloud.Measure{}, false},
		"one without a size":                  {"none / tmpfs rw 0 0\n", cloud.Measure{}, false},
	} {
		write(t, filepath.Join(procDir, "mounts"), c.mounts)
		if got, has := memoryDisk(); got != c.want || has != c.has {
			t.Errorf("%s: %+v, %t, and not %+v", what, got, has, c.want)
		}
	}
	if percent, sized, err := measures(sharedMemory); err != nil || !sized || percent < 0 || percent > 100 {
		t.Errorf("%s is %v%% full, sized %t: %v", sharedMemory, percent, sized, err)
	}
}
