package factory

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OfScript = "script"
	OfGate   = "gate"
	OfAgent  = "agent"
)

const uuidLength = 36

var rank = []string{"", OfScript, OfGate, OfAgent}

func (f *Factory) Registered(kind, item string) (file string, through []string, err error) {
	if err := os.MkdirAll(f.Runtime("running"), 0o700); err != nil {
		return "", nil, err
	}
	program, err := itself()
	if err != nil {
		return "", nil, err
	}
	if item != "" {
		kind += "-" + item
	}
	file = f.Runtime("running", kind+"-"+NewUUID()+ByKeeper)
	return file, []string{program, Keeping, file}, nil
}

type Group struct {
	ID    int
	Began string
	kept  bool
}

func GroupIn(file string) Group {
	data, _ := os.ReadFile(file)
	id, rest, _ := strings.Cut(string(data), "\n")
	began, _, _ := strings.Cut(rest, "\n")
	n, _ := strconv.Atoi(id)
	return Group{n, strings.TrimSpace(began), isKept(file)}
}

func SpentIn(file string) (limit int64) {
	data, _ := os.ReadFile(file)
	if said := strings.Split(string(data), "\n"); len(said) > 2 {
		limit, _ = strconv.ParseInt(said[2], 10, 64)
	}
	return limit
}

func (g Group) ours() (same, known bool) {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(g.ID))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := cmd.Output()
	now, first := time.Parse("Mon Jan _2 15:04:05 2006", strings.TrimSpace(string(out)))
	began, second := time.Parse("Mon Jan _2 15:04:05 2006", g.Began)
	known = first == nil && second == nil
	return known && now.Sub(began).Abs() <= 2*time.Second, known
}

func (g Group) Alive() bool { return g.ID > 1 && syscall.Kill(-g.ID, 0) == nil }

func (g Group) signal() error {
	if g.kept {
		return syscall.Kill(-g.ID, syscall.SIGTERM)
	}
	return syscall.Kill(-g.ID, syscall.SIGKILL)
}

func (g Group) kill() {
	g.signal()
	for i := 0; i < 100 && g.Alive(); i++ {
		Pauses(nil)
	}
}

func End(file string) (left int) {
	g := GroupIn(file)
	if g.Alive() {
		same, known := g.ours()
		if same {
			g.kill()
		} else if !known {
			return g.ID
		}
	}
	os.Remove(file)
	return 0
}

func EndLeft(file string) {
	defer os.Remove(file)
	defer os.Remove(file + ".part")
	g := GroupIn(file)
	if !g.Alive() {
		return
	}
	if same, known := g.ours(); same || !known {
		g.kill()
	}
}

func (f *Factory) RunningFiles() []string {
	files, _ := filepath.Glob(f.Runtime("running", "*-*"))
	return files
}

type Caller struct {
	engine.Actor
	Inside  string
	Item    string
	OfTrial bool
	Proven  bool
	Trials  bool

	OnlyPrime bool

	run string
}

func (c Caller) IsAgentOfAStep() bool { return c.Inside == OfAgent }

func (c Caller) Orchestrates() bool { return c.StandsIn != nil }

func (c Caller) IsScript() bool { return c.Inside == OfScript }

func (f *Factory) Caller(ctx context.Context, act string) (Caller, error) {
	by, err := f.CallerHere()
	by.Trials = err == nil && by.IsScript() && by.Proven && f.mayTry(by.Item)
	if err != nil || by.Kind != ledger.KindPerson || act == "apply" || act == "join" {
		return by, err
	}
	c, err := f.Config(ctx)
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		by.Roles = append(applied.StaffOf(&engine.Set{Roles: c.Roles, People: c.People}).RolesOf(by.Name), engine.Orchestrator)
	})
	return by, err
}

func (f *Factory) CallerHere() (Caller, error) {
	inside, item, run, err := f.Inside()
	proven := run != ""
	switch {
	case err != nil:
		return Caller{}, Untold(err)
	case inside == OfScript || inside == OfGate:
		return Caller{Actor: Satelle, Inside: inside, Item: item, OfTrial: f.TrialOf(item) != "", Proven: proven, run: run}, nil
	case inside != "":
		if proven {
			if by, stands := f.standsIn(item, os.Getenv("SATELLE_SESSION")); stands {
				return Caller{Actor: by, Inside: inside, Item: item, Proven: proven, run: run}, nil
			}
		}
		return Caller{Actor: engine.Actor{Name: OfAgent, Kind: ledger.KindAgent}, Inside: inside, Item: item, OfTrial: f.TrialOf(item) != "", Proven: proven, run: run}, nil
	}
	return f.outside()
}

func Untold(err error) error { return fmt.Errorf("who asks for this cannot be told: %w", err) }

func (f *Factory) whoReads() (Caller, error) {
	inside, _, _, err := f.Inside()
	if err != nil {
		return Caller{}, Untold(err)
	}
	if inside != "" {
		return Caller{Inside: inside}, nil
	}
	return f.outside()
}

func (f *Factory) outside() (Caller, error) {
	if program, id := sessionAround(); program != "" {
		return Caller{Actor: engine.Actor{Name: program, Kind: ledger.KindAgent, Session: id, Roles: []string{engine.Orchestrator}}}, nil
	}
	work, err := f.ForWork()
	if err != nil {
		return Caller{}, err
	}
	if work {
		return Caller{Actor: engine.Actor{Name: engine.Orchestrator, Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}, OnlyPrime: true}, nil
	}
	name, err := Username()
	return Caller{Actor: engine.Actor{Name: name, Kind: ledger.KindPerson}}, err
}

func (f *Factory) ForWork() (bool, error) {
	j, err := f.Membership()
	if j == nil || err != nil {
		return false, err
	}
	s, err := client.SignedIn(j.Server)
	return err == nil && s.Work, nil
}

func (f *Factory) Inside() (inside, item, run string, err error) {
	kind := 0
	item = os.Getenv("SATELLE_ITEM")
	if item != "" {
		kind = 1
	}
	if os.Getenv("SATELLE_GATE") != "" {
		kind = 2
	}
	if os.Getenv("SATELLE_SESSION") != "" {
		kind = 3
	}
	above, err := Ancestors(os.Getpid())
	if err != nil && kind != 3 {
		return "", "", "", err
	}
	most, of, run := f.RunAmong(above)
	return rank[max(kind, most)], cmp.Or(of, item), run, nil
}

func (f *Factory) RunAmong(above []int) (kind int, item, run string) {
	for _, file := range f.RunningFiles() {
		of, rest, _ := strings.Cut(filepath.Base(file), "-")
		g := GroupIn(file)
		if !slices.Contains(above, g.ID) {
			continue
		}
		if same, known := g.ours(); same || !known {
			kind = max(kind, slices.Index(rank, of))
			if rest = strings.TrimSuffix(rest, ByKeeper); len(rest) > uuidLength {
				item = rest[:len(rest)-uuidLength-1]
				if run = ""; same && (of == OfScript || of == OfAgent) {
					run = file
				}
			}
		}
	}
	return kind, item, run
}
