package host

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
	data, err := os.ReadFile(filepath.Join(dir, ownFile))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err == nil {
		err = toml.Unmarshal(data, &file)
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", ownFile, err)
	}
	if file.RunMemory == nil {
		return 0, nil
	}
	n, err := memoryOf(file.RunMemory)
	if err != nil {
		return 0, fmt.Errorf("%s: %s is %w", ownFile, memoryKey, err)
	}
	return n, nil
}

func (f *Factory) runMemory(c Config) (m RunMemory) {
	own, err := readRunMemory()
	if err != nil {
		m.Fault = err.Error()
	}
	if m.Most = c.Machine.Memory; m.Most != 0 {
		m.From = machinesFile
	}
	if own != 0 && (m.Most == 0 || own < m.Most) {
		m.Most, m.From = own, ownFile
	}
	return m
}

func (f *Factory) limited(through []string, c Config) []string {
	limit := f.runMemory(c).Most
	if limit == 0 {
		return through
	}
	return slices.Insert(through, slices.Index(through, Keeping)+1, ofMemory+strconv.FormatInt(limit, 10))
}

func (f *Factory) holdsMemory(ctx context.Context, c Config, limit int64) error {
	program, err := itself()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, trying)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, Keeping, ofMemory+strconv.FormatInt(limit, 10), onlyTries)
	cmd.Env = f.environ(c)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("a run starts without its limit of memory: %s", strings.TrimSpace(string(out)+" ("+err.Error()+")"))
	}
	return nil
}

func (f *Factory) outOfMemory(program string, limit int64) string {
	return fmt.Sprintf("%s was ended: the limit of %s of memory for one run ended it on %s", program, memorySaid(limit), f.fullName())
}
