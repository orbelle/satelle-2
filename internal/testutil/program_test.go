package testutil

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	stubServer   = "GO_TEST_STUB_SERVER"
	helperRuns   = "GO_TEST_HELPER_RUNS"
	stubGreeting = "a stub answers"
)

func serveAsStub() {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	fmt.Printf("listening on %s\n", l.Addr())
	panic(http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, stubGreeting) })))
}

func serving(t *testing.T, at *Address, cmd *exec.Cmd) (p *Program, address string) {
	t.Helper()
	p = Start(t, cmd)
	Await(t, "the server says where it listens", func() bool {
		if said := regexp.MustCompile(`listening on (\S+)\n`).FindStringSubmatch(p.Said()); said != nil {
			address = said[1]
		}
		return address != ""
	}, nil, p)
	at.PassTo(address)
	return p, address
}

func stub() *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), stubServer+"=1")
	return cmd
}

func answers(at *Address) bool {
	got, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Get(at.URL)
	if err != nil {
		return false
	}
	defer got.Body.Close()
	text, err := io.ReadAll(got.Body)
	return err == nil && string(text) == stubGreeting
}

func taken(t *testing.T, address string) bool {
	t.Helper()
	l, err := net.Listen("tcp4", address)
	if err == nil {
		l.Close()
	} else if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatal(err)
	}
	return err != nil
}

func TestAC1AC2TheAddressOfAServerIsHeldFromBeforeItsStartUntilTheTestEnds(t *testing.T) {
	t.Parallel()
	at := Hold(t)
	is := func(when string, answered bool) {
		t.Helper()
		if !taken(t, strings.TrimPrefix(at.URL, "http://")) {
			t.Errorf("%s another could take the address of the server", when)
		}
		if answers(at) != answered {
			t.Errorf("%s its address answers, or does not: want %t", when, answered)
		}
	}
	is("AC1: before the server starts", false)
	p, _ := serving(t, at, stub())
	is("AC1: while the server runs", true)
	at.PassToNobody()
	p.Kill()
	is("AC2: while the server is stopped", false)
	serving(t, at, stub())
	is("AC2: after the server started again", true)
}

func TestAC4AServerStartsAlthoughThePortItWouldHaveGotIsTaken(t *testing.T) {
	t.Parallel()
	at := Hold(t)
	p, had := serving(t, at, stub())
	p.Kill()
	l, err := net.Listen("tcp4", had)
	if err == nil {
		defer l.Close()
	} else if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatal(err)
	}
	if _, now := serving(t, at, stub()); now == had || !answers(at) {
		t.Errorf("AC4: the server had %s, is at %s, and does not answer", had, now)
	}
}

func helperRun(t *testing.T, name, with string) string {
	t.Helper()
	run := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.count=1", "-test.parallel=2", "-test.timeout=30m")
	run.Env = append(os.Environ(), helperRuns+"="+with)
	out, err := run.CombinedOutput()
	if err == nil {
		t.Fatalf("%s did not fail:\n%s", name, out)
	}
	return string(out)
}

func TestAServerThatEndsAtItsStart(t *testing.T) {
	if os.Getenv(helperRuns) == "" {
		return
	}
	serving(t, Hold(t), exec.Command("sh", "-c", "echo THE_SETTING is not set; exit 1"))
}

func TestAC3AServerThatEndsAtItsStartFailsTheTestAtOnceWithWhatItSaid(t *testing.T) {
	t.Parallel()
	said := helperRun(t, "TestAServerThatEndsAtItsStart", "1")
	if !strings.Contains(said, "sh ended: exit status 1\n") || !strings.Contains(said, "THE_SETTING is not set") || strings.Contains(said, "it never came to this") {
		t.Errorf("AC3: a test whose server ends at its start says\n%s", said)
	}
}

func TestAProgramOfATestThatFails(t *testing.T) {
	verdict := os.Getenv(helperRuns)
	if verdict == "" {
		return
	}
	var at *Address
	var p *Program
	t.Cleanup(func() {
		said := "all is gone"
		if left := alive([]int{p.Cmd.Process.Pid}); len(left) != 0 || taken(t, strings.TrimPrefix(at.URL, "http://")) {
			said = fmt.Sprintf("processes %v are left, or the address is held", left)
		}
		if err := os.WriteFile(verdict, []byte(said), 0o644); err != nil {
			t.Error(err)
		}
	})
	at = Hold(t)
	p, _ = serving(t, at, stub())
	if !answers(at) || !taken(t, strings.TrimPrefix(at.URL, "http://")) {
		t.Error("the server does not run")
	}
	t.Fatal("a test fails while its server runs")
}

func TestAFailedTestLeavesNoProgramAndNoAddress(t *testing.T) {
	t.Parallel()
	verdict := filepath.Join(t.TempDir(), "verdict")
	said := helperRun(t, "TestAProgramOfATestThatFails", verdict)
	got, err := os.ReadFile(verdict)
	if err != nil || string(got) != "all is gone" {
		t.Errorf("AC6: after the test %q, %v\n%s", got, err, said)
	}
	if !strings.Contains(said, "a test fails while its server runs") || strings.Contains(said, "the server does not run") || !strings.Contains(said, "listening on ") || strings.Contains(said, Leftovers) {
		t.Errorf("AC6: the test that fails does not show what its server said, or left something:\n%s", said)
	}
}

func TestOneOfTwoWaitsInVain(t *testing.T) {
	if os.Getenv(helperRuns) == "" {
		return
	}
	gaveUp := make(chan struct{})
	t.Run("one", func(t *testing.T) {
		t.Parallel()
		defer close(gaveUp)
		AwaitFor(t, time.Second, "the late one", func() bool { return false }, func() string { return "what serve said" })
	})
	t.Run("other", func(t *testing.T) {
		t.Parallel()
		<-gaveUp
		t.Error("the other test found a fault too")
	})
}

func TestAWaitInVainFailsItsOwnTestAndTheOthersGoOn(t *testing.T) {
	t.Parallel()
	said := helperRun(t, "TestOneOfTwoWaitsInVain", "1")
	for _, want := range []string{"it never came to this: the late one\n", "what serve said", "the other test found a fault too"} {
		if !strings.Contains(said, want) {
			t.Errorf("a run in which one of two tests waits in vain does not say %q:\n%s", want, said)
		}
	}
}
