package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func (x *pendingFixture) cleared(tree string) {
	x.t.Helper()
	one := x.present("one")
	if _, err := x.f.ApplyPolicyWhen("bob", ApplyRequest{WhenClear: true, Tree: tree}, source(x.proc, tipC, nil)); err != nil {
		x.t.Fatal(err)
	}
	x.pass(one, polA)
}

func TestAC1APendingApplyBoundToATreeRefusesAnotherUploadedTreeAndKeepsWaiting(t *testing.T) {
	x := newPendingFixture(t)
	bound, other := BlobDigest([]byte("bound tree")), BlobDigest([]byte("another tree"))
	x.cleared(bound)
	if p := x.state().Pending; p == nil || p.Tree != bound || p.Digest != digest(x.proc) {
		t.Fatalf("the pending apply does not bind its tree and policy: %+v", p)
	}
	before := ledgerBytes(t, x.f)
	_, err := x.f.ApplyPendingTree(other, source(x.proc, tipC, nil))
	if err == nil || errors.Is(err, ErrPendingRefused) || !strings.Contains(err.Error(), bound) || !strings.Contains(err.Error(), other) {
		t.Fatalf("AC1: an apply of the pending %s with another tree: %v", tipC, err)
	}
	if ledgerBytes(t, x.f) != before {
		t.Fatal("AC1: a substituted tree changed the ledger")
	}
	rep, err := x.f.ApplyPendingTree(bound, source(x.proc, tipC, nil))
	if err != nil || rep.Revision != tipC {
		t.Fatalf("AC1: the apply with the bound tree: %+v %v", rep, err)
	}
	applied := eventsOf(x.state(), "policy.apply")
	var ev struct{ Tree string }
	if json.Unmarshal([]byte(applied[len(applied)-1].Evidence), &ev) != nil || ev.Tree != bound {
		t.Fatalf("AC1: the policy.apply records tree %q, want %s", ev.Tree, bound)
	}
}

func TestAC1APendingApplyRefusesAPolicyOtherThanTheOneItWasRequestedWith(t *testing.T) {
	for name, tree := range map[string]string{"recorded without a tree": "", "recorded with a tree": BlobDigest([]byte("bound tree"))} {
		t.Run(name, func(t *testing.T) {
			x := newPendingFixture(t)
			x.cleared(tree)
			forged := process(pendingCode())
			uploaded := BlobDigest([]byte("forged tree"))
			if tree != "" {
				uploaded = tree
			}
			before := ledgerBytes(t, x.f)
			if _, err := x.f.ApplyPendingTree(uploaded, source(forged, tipC, nil)); err == nil || errors.Is(err, ErrPendingRefused) ||
				!strings.Contains(err.Error(), "requested with") {
				t.Fatalf("AC1: a forged policy for the pending %s: %v", tipC, err)
			}
			if ledgerBytes(t, x.f) != before || x.state().Policy.Revision != polA {
				t.Fatal("AC1: a forged policy changed the ledger")
			}
			if _, err := x.f.ApplyPendingTree(uploaded, source(x.proc, tipC, nil)); err != nil || x.state().Policy.Revision != tipC {
				t.Fatalf("AC1: the requested policy: %v", err)
			}
		})
	}
}
