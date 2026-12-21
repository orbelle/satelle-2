package hub

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
)

const KindOrchestrator = "orchestrator-session"

type OrchestratorArgs struct {
	Host      string `json:"host,omitempty"`
	Session   string `json:"session,omitempty"`
	Principal string `json:"principal,omitempty"`
}

type OrchestratorGrant struct {
	factory.OrchestratorSession
	Token string `json:"-"`
}

var _ = RegisterOp(Op{Name: factory.OpOrchestratorOpen, Apply: applyOrchestratorOpen})
var _ = RegisterOp(Op{Name: factory.OpOrchestratorRenew, Apply: applyOrchestratorRenew})
var _ = RegisterOp(Op{Name: factory.OpOrchestratorClose, Apply: applyOrchestratorClose})
var _ = RegisterOp(Op{Name: factory.OpOrchestratorSweep, Apply: applyOrchestratorSweep})

func orchestratorArgs(c Command) (OrchestratorArgs, error) {
	var a OrchestratorArgs
	if len(c.Args) == 0 {
		return a, nil
	}
	return a, c.DecodeArgs(&a)
}

func credentialDigest(bearer string) string {
	sum := sha256.Sum256([]byte(bearer))
	return hex.EncodeToString(sum[:])
}

func applyOrchestratorOpen(c Command, f factory.Factory, actor string) (Result, error) {
	a, err := orchestratorArgs(c)
	if err != nil {
		return Result{}, err
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return Result{}, err
	}
	token := hex.EncodeToString(b[:])
	o, err := f.OpenOrchestrator(actor, factory.OrchestratorOpen{Host: cmp.Or(a.Host, c.Origin.Host), Session: cmp.Or(a.Session, c.Origin.Session), Credential: credentialDigest(token)})
	if err != nil {
		return Result{}, err
	}
	r, err := ResultData(o)
	r.Token = token
	return r, err
}

func applyOrchestratorRenew(c Command, f factory.Factory, actor string) (Result, error) {
	o, err := f.RenewOrchestrator(actor)
	if err != nil {
		return Result{}, err
	}
	return ResultData(o)
}

func applyOrchestratorClose(c Command, f factory.Factory, actor string) (Result, error) {
	a, err := orchestratorArgs(c)
	if err != nil {
		return Result{}, err
	}
	return Result{}, f.CloseOrchestrator(actor, cmp.Or(a.Principal, actor))
}

func applyOrchestratorSweep(c Command, f factory.Factory, actor string) (Result, error) {
	a, err := f.SweepOrchestrators(actor)
	if err != nil {
		return Result{}, err
	}
	return ResultData(a)
}

func orchestratorCredential(dir, bearer string) (string, bool) {
	if dir == "" || len(bearer) != 64 {
		return "", false
	}
	b, err := os.ReadFile(filepath.Join(dir, factory.OrchestratorCredentialDir, credentialDigest(bearer)))
	if err != nil || !factory.IsOrchestratorSession(string(b)) {
		return "", false
	}
	return string(b), true
}

func ParseOrchestratorGrant(res Result) (OrchestratorGrant, error) {
	var g OrchestratorGrant
	if res.Token == "" || json.Unmarshal(res.Data, &g.OrchestratorSession) != nil || g.Principal == "" {
		return g, errors.New("the hub opened no orchestrator session: its reply names no session credential")
	}
	g.Token = res.Token
	return g, nil
}
