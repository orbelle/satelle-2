package frame

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

// AC8 (story sto_d3626b04): a backup with spend = "paid" in use shows in
// satelle status --json (the frame) with the item it serves and the agent
// it stands in for; a story served by its primary, or by a person, shows
// no backup.
func TestThePaidBackupInUseShowsWithItsItem(t *testing.T) {
	until := int64(5000)
	s := &factory.State{Blank: true, Items: map[string]*factory.Item{
		"sto_a": {ID: "sto_a", Kind: "story", Station: "code", Lease: &factory.Lease{Owner: "claude-api", Until: until, Dispatched: true}},
		"sto_b": {ID: "sto_b", Kind: "story", Station: "code", Lease: &factory.Lease{Owner: "claude", Until: until, Dispatched: true}},
		"sto_c": {ID: "sto_c", Kind: "story", Station: "code", Lease: &factory.Lease{Owner: "bob", Until: until, Interactive: true}},
	}, Events: []factory.Event{
		{Sequence: 1, Subject: "sto_a", Operation: "story.new", Actor: "bob"},
		{Sequence: 2, Subject: "sto_b", Operation: "story.new", Actor: "bob"},
		{Sequence: 3, Subject: "sto_c", Operation: "story.new", Actor: "bob"},
		{Sequence: 4, Subject: "sto_a", Operation: factory.OpSelected, Station: "code",
			Evidence: `{"chosen":"claude-api","principal":"claude-api","fallback":true,"instead_of":"claude","position":1,"spend":"paid"}`},
		{Sequence: 5, Subject: "sto_a", Operation: "claim", Station: "code", Actor: "claude-api", ActorKind: ledger.KindAgent, Host: "nuc"},
		{Sequence: 6, Subject: "sto_b", Operation: factory.OpSelected, Station: "code", Evidence: `{"chosen":"claude","principal":"claude"}`},
		{Sequence: 7, Subject: "sto_b", Operation: "claim", Station: "code", Actor: "claude", ActorKind: ledger.KindAgent, Host: "nuc"},
		// A backup's earlier selection does not outlive a later claim
		// without one (an interactive session).
		{Sequence: 8, Subject: "sto_c", Operation: factory.OpSelected, Station: "code",
			Evidence: `{"chosen":"claude-api","principal":"claude-api","fallback":true,"instead_of":"claude","spend":"paid"}`},
		{Sequence: 9, Subject: "sto_c", Operation: "claim", Station: "code", Actor: "claude-api", ActorKind: ledger.KindAgent},
		{Sequence: 10, Subject: "sto_c", Operation: "release", Station: "code"},
		{Sequence: 11, Subject: "sto_c", Operation: "claim", Station: "code", Actor: "bob", ActorKind: ledger.KindPerson},
	}}
	f := Build(s, Settings{Now: time.UnixMilli(1000)})
	if len(f.Backups) != 1 || f.Backups[0] != (Backup{Agent: "claude-api", Item: "sto_a", Station: "code", InsteadOf: "claude", Spend: "paid"}) {
		t.Fatalf("backups: %+v", f.Backups)
	}
	for _, st := range f.Stories {
		switch st.ID {
		case "sto_a":
			if st.Who == nil || st.Who.Agent != "claude-api" || st.Who.InsteadOf != "claude" || st.Who.Spend != "paid" {
				t.Fatalf("sto_a who: %+v", st.Who)
			}
		default:
			if st.Who == nil || st.Who.InsteadOf != "" || st.Who.Spend != "" {
				t.Fatalf("%s who: %+v", st.ID, st.Who)
			}
		}
	}
	out, err := json.Marshal(f)
	if err != nil || !strings.Contains(string(out), `"backups":[{"agent":"claude-api","item":"sto_a","station":"code","instead_of":"claude","spend":"paid"}]`) {
		t.Fatalf("status --json: %s %v", out, err)
	}
	// Once the lease has ended the backup is no longer in use.
	if late := Build(s, Settings{Now: time.UnixMilli(until + 1)}); len(late.Backups) != 0 {
		t.Fatalf("after the lease: %+v", late.Backups)
	}
}
