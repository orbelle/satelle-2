package factory

import (
	"encoding/json"
	"errors"

	"github.com/orbelle/satelle/v2/kernel"
)

// ApplyPolicyTree carries an uploaded manifest through the same transaction
// as a direct or station apply. The hub guard additionally requires an owner.
func (f *Factory) ApplyPolicyTree(actor, via string, epoch uint64, branch string, load PolicySource, tree string) (ApplyReport, error) {
	return f.applyPolicy(actor, ApplyRequest{Via: via, Epoch: epoch, Branch: branch, Tree: tree}, load, false)
}

// A commit can recur (including after a rollback). Never let an upload
// redefine its tree, even on the already-applied fast path. Older local
// applies recorded only the digest of the decoded process.
func checkPolicyTree(s *State, rev, tree string, proc kernel.Process) error {
	if !ValidBlobDigest(tree) {
		return errors.New("invalid policy tree digest")
	}
	for _, event := range s.Events {
		if event.Operation != "policy.apply" || event.Subject != rev {
			continue
		}
		var previous struct{ Tree, Digest string }
		if json.Unmarshal([]byte(event.Evidence), &previous) != nil ||
			previous.Tree != "" && previous.Tree != tree ||
			previous.Digest != digest(proc) {
			return errors.New("commit already bound to a different policy")
		}
	}
	return nil
}
