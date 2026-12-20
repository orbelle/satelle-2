package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	scratchOwner     = "owner"
	scratchPrincipal = "load"
	scratchMember    = "load"
	scratchWorkflow  = "load"
	scratchStation   = "code"
	scratchGate      = "unit"
)

type scratchHub struct {
	URL   string
	Token string
	srv   *http.Server
}

type oneBearer struct{ token, principal string }

func (b oneBearer) Authenticate(bearer string) (string, error) {
	if bearer != b.token {
		return "", hub.ErrUnauthenticated
	}
	return b.principal, nil
}

func scratchProcess() kernel.Process {
	proc := kernel.Process{Workflows: map[string]kernel.Flow{scratchWorkflow: {
		Name: scratchWorkflow, Kind: "story", Prefix: "sto", Version: 1, Start: scratchStation,
		Stations: map[string]kernel.Station{
			scratchStation: {Role: "developer", Agent: scratchPrincipal, Worktree: true, Gates: []string{scratchGate}, Next: "done", Failure: scratchStation},
			"done":         {Terminal: true},
		},
	}}}
	proc.Name, proc.Members = "load", map[string]kernel.Member{scratchMember: {Commands: map[string]string{scratchGate: "true"}}}
	proc.Gates = map[string]kernel.Gate{scratchGate: {Kind: "check", Command: scratchGate}}
	return proc
}

func startScratchHub(dir string) (*scratchHub, error) {
	f, err := factory.InitOwned(dir, "load", factory.Owner{Name: scratchOwner})
	if err != nil {
		return nil, err
	}
	if err := f.AddPrincipal(scratchOwner, scratchPrincipal, kernel.Principal{Roles: []string{factory.DriverRole, "developer", "intake", "orchestrator"}}); err != nil {
		return nil, err
	}
	if _, err := f.ApplyPolicy(scratchOwner, "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return scratchProcess(), strings.Repeat("a", 40), nil
	}); err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(b)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: hub.Server{Factory: f, Auth: oneBearer{token, scratchPrincipal}}}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			ln.Close()
		}
	}()
	return &scratchHub{URL: "http://" + ln.Addr().String(), Token: token, srv: srv}, nil
}

func (s *scratchHub) Close() error { return s.srv.Close() }
