package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func answered(method, address string) (status int, body string) {
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		return 0, err.Error()
	}
	said, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer said.Body.Close()
	text, _ := io.ReadAll(said.Body)
	return said.StatusCode, strings.TrimSpace(string(text))
}

func (w *world) answering(starts func() *exec.Cmd) (p *testutil.Program, address string) {
	w.t.Helper()
	for {
		free, err := net.Listen("tcp", ":0")
		w.must(err)
		_, port, err := net.SplitHostPort(free.Addr().String())
		w.must(err)
		w.must(free.Close())
		cmd := starts()
		cmd.Env = append(slices.Clone(cmd.Env), "SATELLE_HEALTH_PORT="+port)
		p, address = testutil.Start(w.t, cmd), "http://127.0.0.1:"+port
		taken := false
		w.until("it answers", func() bool {
			if taken = p.Ended() && strings.Contains(p.Said(), "address already in use"); taken {
				return true
			}
			p.Alive()
			status, _ := answered(http.MethodGet, address+"/healthz")
			return status != 0
		})
		if !taken {
			return p, address
		}
	}
}

func (w *world) answersWith(address string, status int, body string) {
	w.t.Helper()
	if got, said := answered(http.MethodGet, address+"/healthz"); got != status || said != body {
		w.t.Errorf("it answers %d %s, and not %d %s", got, said, status, body)
	}
}

const signingIn = `{"phase":"signing in"}`

func (w *world) signingIn() (p *testutil.Program, address string) {
	w.t.Helper()
	server := newCloud(w.t)
	from := w.factory
	w.factory = w.stage
	stranger := base64.StdEncoding.EncodeToString([]byte(rand.Text() + "012345"))
	p, address = w.answering(func() *exec.Cmd {
		cmd := w.command("worker", "--start")
		cmd.Env = append(slices.Clone(cmd.Env), "SATELLE_SERVER="+server.URL, "SATELLE_FACTORY="+filepath.Join(w.stage, "new"), "SATELLE_FACTORY_URL="+from, "SATELLE_AGENT_SIGNIN_KEY="+stranger)
		return cmd
	})
	w.until("the sign-in is tried again", func() bool {
		p.Alive()
		return strings.Contains(p.Said(), "start: sign in failed, and is tried again in ")
	})
	return p, address
}

func TestAWorkerAnswersThatItIsWellWhileItsSignInIsTriedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	p, address := w.signingIn()
	w.answersWith(address, http.StatusOK, signingIn)
	if status, _ := answered(http.MethodPost, address+"/healthz"); status != http.StatusMethodNotAllowed {
		t.Errorf("a POST is answered with %d", status)
	}
	if status, _ := answered(http.MethodGet, address+"/"); status != http.StatusNotFound {
		t.Errorf("another path is answered with %d", status)
	}
	w.answersWith(address, http.StatusOK, signingIn)
	if err := p.Stop(); err != nil {
		t.Errorf("it was stopped while it signed in: %v\n%s", err, p.Said())
	}
}

func TestAWorkerThatEndedByItselfAnswersAnErrorUntilItIsStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.factory = w.stage
	p, address := w.answering(func() *exec.Cmd { return w.command("worker", "--start") })
	w.until("it answers that the worker ended", func() bool {
		p.Alive()
		status, said := answered(http.MethodGet, address+"/healthz")
		return status == http.StatusServiceUnavailable && said == `{"phase":"ended"}`
	})
	w.tells(p.Said(), "a worker cannot start: it needs a key in SATELLE_AGENT_SIGNIN_KEY")
	w.must(p.Cmd.Process.Signal(syscall.SIGTERM))
	var left *exec.ExitError
	if err := p.Wait(); !errors.As(err, &left) || left.ExitCode() != 1 {
		t.Errorf("it ends with %v, and not with the 1 of the worker", err)
	}
}

func TestAWorkerThatEndedLeavesAMinuteLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		left := make(chan struct{})
		go func() { last(ctx); close(left) }()
		time.Sleep(time.Minute - time.Second)
		synctest.Wait()
		select {
		case <-left:
			t.Error("it left before the minute was over")
		default:
		}
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case <-left:
		default:
			t.Error("it stays longer than a minute")
		}
		stop()
		began := time.Now()
		last(ctx)
		if !time.Now().Equal(began) {
			t.Error("it stays although it was told to stop")
		}
	})
}
