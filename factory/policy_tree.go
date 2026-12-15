package factory

import (
	"encoding/json"
	"errors"

	"github.com/orbelle/satelle/v2/kernel"
)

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
