//go:build unix

package testutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const (
	placesEnv   = "GO_TEST_PLACES"
	programsEnv = "GO_TEST_PLACES_PROGRAMS"
	mostEnv     = "GO_TEST_PLACES_MOST"
	allPlaces   = 4
)

type placed struct{ dir string }

func inPlaces(t *testing.T) placed {
	t.Helper()
	dir := os.Getenv(placesEnv)
	if dir == "" {
		t.Skip("a program of another test runs this one")
	}
	return placed{dir}
}

func (p placed) marked(name string) bool {
	_, err := os.Stat(filepath.Join(p.dir, name))
	return err == nil
}

func (p placed) mark(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, name), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (p placed) enters(t *testing.T) (beside int, leaves func()) {
	t.Helper()
	file, err := os.CreateTemp(filepath.Join(p.dir, "run"), "")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	all, err := os.ReadDir(filepath.Dir(file.Name()))
	if err != nil {
		t.Fatal(err)
	}
	switch beside = len(all); {
	case beside > allPlaces:
		p.mark(t, "over")
	case beside == allPlaces:
		p.mark(t, "full")
	}
	return beside, func() { os.Remove(file.Name()) }
}

func (p placed) meets(t *testing.T) {
	t.Helper()
	_, leaves := p.enters(t)
	defer leaves()
	Until(t, 5*time.Millisecond, "every place is in use", func() bool { return p.marked("full") || p.marked("over") }, nil)
}

func TestARunInPlaces(t *testing.T) {
	p := inPlaces(t)
	t.Run("alone", func(t *testing.T) {
		_, leaves := p.enters(t)
		defer leaves()
		p.mark(t, fmt.Sprint("began-", os.Getpid()))
		Until(t, 5*time.Millisecond, "every program is at work", func() bool {
			began, _ := filepath.Glob(filepath.Join(p.dir, "began-*"))
			return fmt.Sprint(len(began)) == os.Getenv(programsEnv)
		}, nil)
	})
	t.Run("beside", func(t *testing.T) {
		for n := range allPlaces {
			t.Run(fmt.Sprint(n), func(t *testing.T) {
				Beside(t)
				p.meets(t)
				for part := range 2 {
					t.Run(fmt.Sprint(part), func(t *testing.T) {
						Beside(t)
						p.meets(t)
					})
				}
			})
		}
	})
	t.Run("alone again", func(t *testing.T) {
		_, leaves := p.enters(t)
		leaves()
	})
}

func TestARunOnTheRealClock(t *testing.T) {
	p := inPlaces(t)
	for n := range realClocks {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			OnTheRealClock(t, "it counts the tests beside it")
			p.meets(t)
		})
	}
}

func TestARunThatIsKilledInItsPlaces(t *testing.T) {
	p := inPlaces(t)
	for range allPlaces {
		t.Run("one", func(t *testing.T) {
			Beside(t)
			if beside, _ := p.enters(t); beside == allPlaces {
				Started(t, "")
			}
			select {}
		})
	}
}

func newPlaces(t *testing.T) placed {
	t.Helper()
	p := placed{t.TempDir()}
	if err := os.Mkdir(filepath.Join(p.dir, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p placed) runs(test string, programs, most int) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^"+test+"$", "-test.timeout=1m")
	cmd.Env = append(os.Environ(), placesEnv+"="+p.dir, fmt.Sprint(programsEnv, "=", programs), fmt.Sprint(mostEnv, "=", most))
	return cmd
}

func TestTestsOfSeveralProgramsShareOneNumberOfPlaces(t *testing.T) {
	for run, most := range map[string]int{"TestARunInPlaces": allPlaces, "TestARunOnTheRealClock": 8 * realClocks} {
		t.Run(run, func(t *testing.T) {
			p := newPlaces(t)
			var all []*Program
			for range 3 {
				all = append(all, Start(t, p.runs(run, 3, most)))
			}
			for _, program := range all {
				if err := program.Wait(); err != nil {
					t.Errorf("a program ended with %v:\n%s", err, program.Said())
				}
			}
			if p.marked("over") || !p.marked("full") {
				t.Errorf("more than %d tests ran at once: %v, and that many did: %v", allPlaces, p.marked("over"), p.marked("full"))
			}
			if _, err := os.Stat(filepath.Join(os.TempDir(), fmt.Sprintf("satelle-places-%d-%d", os.Getuid(), os.Getpid()))); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the places are left after the last program: %v", err)
			}
		})
	}
}

func TestAProgramThatWasKilledKeepsNoPlace(t *testing.T) {
	Killed(t, newPlaces(t).runs("TestARunThatIsKilledInItsPlaces", 1, allPlaces), syscall.SIGKILL)
	p := newPlaces(t)
	if program := Start(t, p.runs("TestARunInPlaces", 1, allPlaces)); program.Wait() != nil || !p.marked("full") {
		t.Errorf("the next program did not get every place:\n%s", program.Said())
	}
}
