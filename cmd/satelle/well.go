package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	healthPort = "SATELLE_HEALTH_PORT"
	stopping   = host.PhaseStopping
	ended      = host.PhaseEnded
)

type workerEnded struct{ code int }

func (e workerEnded) Error() string { return fmt.Sprintf("the worker ended with %d", e.code) }

type answers struct {
	start factory.Start
	end   atomic.Value
}

func (a *answers) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	phase, well := a.start.Well()
	if end, is := a.end.Load().(string); is {
		phase, well = end, end == stopping
	}
	answersWith(w, well, map[string]string{"phase": phase})
}

type severalAnswers struct {
	ctx context.Context
	of  *host.Several
}

func (a severalAnswers) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	phases, well := a.of.Phases()
	if a.ctx.Err() != nil {
		phases, well = slices.Repeat([]string{stopping}, len(phases)), true
	}
	answersWith(w, well, map[string][]string{"phases": phases})
}

func answersWith(w http.ResponseWriter, well bool, said any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if !well {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	json.NewEncoder(w).Encode(said)
}

func listens(port string) (net.Listener, error) {
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return nil, fmt.Errorf("a worker cannot start: %s is %q, which is not a port", healthPort, port)
	}
	at, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return nil, fmt.Errorf("a worker cannot start: %w", err)
	}
	return at, nil
}

func answersAt(at net.Listener, answers http.Handler) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("GET "+cloud.HealthPath, answers)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
	go server.Serve(at)
	return server
}

func (c call) answersWhile(port string) error {
	at, err := listens(port)
	if err != nil {
		return err
	}
	defer at.Close()
	a := &answers{start: factory.Start{Root: os.Getenv("SATELLE_FACTORY")}}
	if err := a.start.Forget(); err != nil {
		return err
	}
	defer answersAt(at, a).Close()

	program, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(program, "worker", "--start")
	child.Env = slices.DeleteFunc(slices.Clone(c.environment), func(e string) bool { return strings.HasPrefix(e, healthPort+"=") })
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		child.Wait()
	}()
	select {
	case <-c.ctx.Done():
		a.end.Store(stopping)
		child.Process.Signal(syscall.SIGTERM)
		<-done
		if how, is := child.ProcessState.Sys().(syscall.WaitStatus); is && how.Signaled() && how.Signal() == syscall.SIGTERM {
			return nil
		}
	case <-done:
		a.end.Store(ended)
		logged("the worker ended by itself: " + child.ProcessState.String())
		last(c.ctx)
	}
	switch code := child.ProcessState.ExitCode(); code {
	case 0:
		return nil
	case -1:
		return workerEnded{1}
	default:
		return workerEnded{code}
	}
}

func last(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(time.Minute):
	}
}
