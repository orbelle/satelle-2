package factory

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

const (
	memoryKey = "run_memory"
	ofMemory  = "--memory="
	onlyTries = "-"
	units     = "MGT"
)

type RunMemory struct {
	Most  int64  `json:",omitempty"`
	From  string `json:",omitempty"`
	Fault string `json:",omitempty"`
}

func (m RunMemory) String() string {
	text := "memory of one run: no limit"
	if m.Most != 0 {
		text = fmt.Sprintf("memory of one run: at most %s, from %s", memorySaid(m.Most), m.From)
	}
	if m.Fault != "" {
		text += "; " + m.Fault + ", and it does not count"
	}
	return text
}

const mountsFile = "mounts"

var memoryKinds = []string{"tmpfs", "ramfs"}

var FullOf = func(dir string) (percent float64, sized bool, err error) {
	var s unix.Statfs_t
	if err := unix.Statfs(dir, &s); err != nil || s.Blocks == 0 {
		return 0, false, err
	}
	return 100 * float64(s.Blocks-s.Bfree) / float64(s.Blocks), true, nil
}

type mount struct{ at, kind string }

func mounts() (all []mount, err error) {
	data, err := os.ReadFile(filepath.Join(ProcDir, mountsFile))
	if err != nil {
		return nil, err
	}
	plain := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for line := range strings.Lines(string(data)) {
		if fields := strings.Fields(line); len(fields) > 2 {
			all = append(all, mount{plain.Replace(fields[1]), fields[2]})
		}
	}
	return all, nil
}

func mountOf(dir string, all []mount) (m mount) {
	for _, o := range all {
		if within := o.at == "/" || dir == o.at || strings.HasPrefix(dir, o.at+"/"); within && len(o.at) >= len(m.at) {
			m = o
		}
	}
	return m
}

func MemoryDisk() (fullest cloud.Measure, has bool) {
	all, err := mounts()
	if err != nil {
		return measured(cloud.MeasureDisk, 0, err), true
	}
	for _, dir := range []string{"/tmp", SharedMemory, os.TempDir()} {
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		m := mountOf(dir, all)
		if !slices.Contains(memoryKinds, m.kind) {
			continue
		}
		percent, sized, err := FullOf(m.at)
		if err == nil && !sized {
			continue
		}
		disk := measured(cloud.MeasureDisk, percent, err)
		disk.Of = m.at
		if !has || fullest.Fault != "" || disk.Fault == "" && disk.Value > fullest.Value {
			fullest, has = disk, true
		}
	}
	return fullest, has
}

type confined struct {
	enter func(*syscall.SysProcAttr)
	spent func() bool
}

func memoryOf(value any) (int64, error) {
	wrong := fmt.Errorf("%#v, and it is a whole number above 0 with M, G or T, such as \"8G\"", value)
	text, _ := value.(string)
	if text == "" {
		return 0, wrong
	}
	last := len(text) - 1
	unit := strings.IndexByte(units, text[last])
	n, err := strconv.ParseUint(text[:last], 10, 64)
	if unit < 0 || err != nil || n == 0 || n > math.MaxInt64>>(20+10*unit) {
		return 0, wrong
	}
	return int64(n) << (20 + 10*unit), nil
}

func memorySaid(n int64) string {
	n >>= 20
	unit := 0
	for ; unit < len(units)-1 && n%1024 == 0; unit++ {
		n /= 1024
	}
	return strconv.FormatInt(n, 10) + units[unit:unit+1]
}

func readRunMemory() (int64, error) {
	dir, err := client.Folder("")
	if err != nil {
		return 0, err
	}
	var file struct {
		RunMemory any `toml:"run_memory"`
	}
	data, err := os.ReadFile(filepath.Join(dir, OwnFile))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err == nil {
		err = toml.Unmarshal(data, &file)
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", OwnFile, err)
	}
	if file.RunMemory == nil {
		return 0, nil
	}
	n, err := memoryOf(file.RunMemory)
	if err != nil {
		return 0, fmt.Errorf("%s: %s is %w", OwnFile, memoryKey, err)
	}
	return n, nil
}

func (f *Factory) RunMemory(c Config) (m RunMemory) {
	own, err := readRunMemory()
	if err != nil {
		m.Fault = err.Error()
	}
	if m.Most = c.Machine.Memory; m.Most != 0 {
		m.From = MachinesFile
	}
	if own != 0 && (m.Most == 0 || own < m.Most) {
		m.Most, m.From = own, OwnFile
	}
	return m
}

func (f *Factory) Limited(through []string, c Config) []string {
	limit := f.RunMemory(c).Most
	if limit == 0 {
		return through
	}
	return slices.Insert(through, slices.Index(through, Keeping)+1, ofMemory+strconv.FormatInt(limit, 10))
}

func (f *Factory) HoldsMemory(ctx context.Context, c Config, limit int64) error {
	program, err := itself()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Trying)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, Keeping, ofMemory+strconv.FormatInt(limit, 10), onlyTries)
	cmd.Env = f.Environ(c)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("a run starts without its limit of memory: %s", strings.TrimSpace(string(out)+" ("+err.Error()+")"))
	}
	return nil
}

func (f *Factory) OutOfMemory(program string, limit int64) string {
	return fmt.Sprintf("%s was ended: the limit of %s of memory for one run ended it on %s", program, memorySaid(limit), f.FullName())
}
