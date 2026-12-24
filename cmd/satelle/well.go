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
)

const (
	healthPort = "SATELLE_HEALTH_PORT"
	stopping   = "stopping"
	ended      = "ended"
)

type workerEnded struct{ code int }

func (e workerEnded) Error() string { return fmt.Sprintf("the worker ended with %d", e.code) }

type answers struct {
	start host.Start
	end   atomic.Value
}

func (a *answers) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	phase, well := a.start.Well()
	if end, is := a.end.Load().(string); is {
		phase, well = end, end == stopping
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if !well {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	json.NewEncoder(w).Encode(map[string]string{"phase": phase})
}

func (c call) answersWhile(port string) error {
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return fmt.Errorf("a worker cannot start: %s is %q, which is not a port", healthPort, port)
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	at, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return fmt.Errorf("a worker cannot start: %w", err)
	}
	defer at.Close()
	a := &answers{start: host.Start{Root: os.Getenv("SATELLE_FACTORY")}}
	if err := a.start.Forget(); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("GET "+cloud.HealthPath, a)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
	defer server.Close()
	go server.Serve(at)

	child := exec.Command(program, "worker", "--start")
	child.Env = slices.DeleteFunc(slices.Clone(c.environment), func(e string) bool { return strings.HasPrefix(e, healthPort+"=") })
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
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
