package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/replica/replicadb"
)

func TestAC8DoctorReplicaReportsSizeHeldItemsStubsAndIndexRows(t *testing.T) {
	sound := replica.DoctorReport{
		Report: replicadb.Report{Head: replicadb.Head{Seq: 7568, Hash: "sha256:ab"}, Size: 2_310_144, Held: 43, Stubs: 84, Index: 7568, Bodies: 1489, Pinned: 30},
		Hub:    hub.Position{Hub: "hub_0123456789abcdef", Head: hub.Head{Seq: 7568, Hash: "sha256:ab"}}, HubHash: "sha256:ab", Agrees: true,
	}
	var out bytes.Buffer
	if err := printReplicaDoctor(&out, sound); err != nil {
		t.Fatalf("AC8: a sound replica fails doctor: %v", err)
	}
	for _, want := range []string{"replica: 2.3 MB, head 7568", "43 items held, 84 stubs, 7568 index rows, 1489 event bodies (30 pinned)",
		"all 1489 re-hash to their index rows", "the index agrees with the hub"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("AC8: doctor --replica lacks %q:\n%s", want, out.String())
		}
	}
	bad := sound
	bad.FirstBad, bad.Problem = 812, "event 812 does not hash to its index row"
	bad.Agrees, bad.HubHash = false, "sha256:cd"
	out.Reset()
	err := printReplicaDoctor(&out, bad)
	if err == nil || !strings.Contains(out.String(), "event 812 does not hash") || !strings.Contains(out.String(), "the replica diverged") {
		t.Fatalf("AC8: doctor --replica on a damaged replica: %v\n%s", err, out.String())
	}
	offline := sound
	offline.Agrees, offline.Unreachable = false, errors.New("dial tcp: refused")
	out.Reset()
	if err := printReplicaDoctor(&out, offline); err != nil || !strings.Contains(out.String(), "unreachable") {
		t.Fatalf("AC8: doctor --replica offline: %v\n%s", err, out.String())
	}
}
