package hosttest

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Letters = `name = "letters"
start = "draft"
[steps.draft]
gates = ["liked"]
pass = "bag"
fail = "aside"
[steps.bag]
queue = "post"
pass = "sent"
[steps.sent]
end = true
[steps.aside]
park = true
[steps.burnt]
end = true
[[route]]
from = ["*"]
to = "aside"
[[route]]
from = ["aside"]
to = "@prior"
[[route]]
from = ["*", "aside"]
to = "burnt"
by = ["editor"]
[gates.liked]
person = "reader"
[queues.post]
workflow = "small"
start = "person"
min = 1
`
	People = "[people]\nann = [\"reader\", \"editor\"]\nbo = []\n"
)

type desk struct {
	*Site
	Held    *store.Server
	Account int64
	A, B    *Member
}

func NewLetters(t *testing.T) *Trial {
	t.Helper()
	w := NewSmall(t)
	at := filepath.Join(w.Root, factory.Folder)
	Write(t, filepath.Join(at, "workflows", "letters.toml"), Letters)
	Write(t, filepath.Join(at, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\ncarried = \"pass\"\n")
	Write(t, filepath.Join(at, "workflows", "rules.toml"), "[workflows]\ndefault = \"letters\"\n")
	config, err := os.ReadFile(filepath.Join(at, factory.ConfigFile))
	Must(t, err)
	Write(t, filepath.Join(at, factory.ConfigFile), string(config)+People)
	Git(t, w.Root, "add", "--all")
	Git(t, w.Root, "commit", "--quiet", "-m", "Letters")
	w.ApplyNow()
	return w
}

func NewDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{Site: NewSite(t, cloudtest.Migrated(t))}
	d.Store = blobtest.New(t)
	d.Address = d.StartHub().URL
	w := NewLetters(t)
	d.A, d.B = d.Member(w, false), d.Member(w.Clone(), false)
	_, err := d.A.Join(t.Context(), d.A.Server, "")
	Must(t, err)
	d.Held, err = store.OpenServer(t.Context(), d.Setup(cloudtest.Ann), nil, log.New(io.Discard, "", 0))
	Must(t, err)
	t.Cleanup(d.Held.Close)
	session, err := d.Held.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
	Must(t, err)
	who, err := d.Held.Session(t.Context(), session)
	Must(t, err)
	d.Account = who.ID
	return d
}

func (d *desk) Send(by string, a cloud.Act) {
	d.T.Helper()
	if len(a.Attachments) != 0 {
		d.A.Until("the prime says that it takes files", func() bool {
			hosts, err := d.Held.Hosts(d.T.Context(), d.Account, "trial")
			prime, found := cloud.PrimeOf(hosts)
			return err == nil && found && prime.Attachments
		})
	}
	Must(d.T, d.Held.Send(d.T.Context(), store.Account{ID: d.Account, Principal: by}, "trial", a))
	d.A.Share.Hurry.Store(true)
}

func (d *desk) Settled(id string) ledger.Event {
	d.T.Helper()
	var found []ledger.Event
	d.A.Until(id+" is settled", func() bool {
		events, err := d.Held.Events(d.T.Context(), d.Account, "trial", 0)
		found = slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Session != id })
		return err == nil && len(found) != 0
	})
	if len(found) != 1 {
		d.T.Fatalf("%d events carry %s", len(found), id)
	}
	return found[0]
}

func (d *desk) Refused(id, why string) ledger.Event {
	d.T.Helper()
	e := d.Settled(id)
	var said factory.NotDone
	Must(d.T, json.Unmarshal([]byte(e.Evidence), &said))
	if e.Operation != cloud.OpRefused || !strings.Contains(said.Reason, why) {
		d.T.Errorf("%s: %s %s, and not a refusal with %q", id, e.Operation, e.Evidence, why)
	}
	return e
}

func (m *Member) Asks(id string) (it engine.Item, asked uint64) {
	m.T.Helper()
	m.Until(id+" asks a person", func() bool {
		it, _ = m.Item(id)
		m.Book.View(func(_ engine.Applied, state engine.State) {
			for _, open := range state.Items[id].Open {
				if open.Kind == engine.KindPerson {
					asked = open.Event()
				}
			}
		})
		return asked != 0
	})
	return it, asked
}

func (d *desk) Client() (send func(cloud.Act), takeBack func(id string)) {
	d.T.Helper()
	ctx, ann := d.T.Context(), store.Account{ID: d.Account, Principal: "ann"}
	code, err := d.Held.Allow(ctx, d.Account, "Claude", "client", "https://client.example/back", "challenge")
	Must(d.T, err)
	tokens, err := d.Held.RedeemCode(ctx, code, "client", "https://client.example/back", "challenge")
	Must(d.T, err)
	c, _, err := d.Held.Client(ctx, tokens.Access)
	Must(d.T, err)
	Must(d.T, d.Held.LetChange(ctx, d.Account, c.ID, "trial", true))
	return func(a cloud.Act) {
			d.T.Helper()
			Must(d.T, d.Held.SendFor(ctx, c.ID, ann, "Claude for ann", "trial", a, false))
			d.A.Share.Hurry.Store(true)
		}, func(id string) {
			d.T.Helper()
			Must(d.T, d.Held.TakeBackFor(ctx, c.ID, ann, "Claude for ann", "trial", id))
		}
}

func NewGoverned(t *testing.T, more ...string) *Trial {
	t.Helper()
	w := NewSmall(t)
	at := filepath.Join(w.Root, factory.Folder, "workflows")
	Write(t, filepath.Join(at, "custom.toml"), "name = \"custom\"\nstart = \"said\"\n[steps.said]\n[steps.ruled]\ncommand = \"small\"\npass = \"kept\"\n[steps.kept]\nend = true\n[[route]]\nfrom = [\"said\"]\nto = \"ruled\"\n")
	Write(t, filepath.Join(at, "wish.toml"), "name = \"wish\"\nstart = \"heard\"\n[steps.heard]\ncommand = \"small\"\npass = \"granted\"\n[steps.granted]\nend = true\n[steps.denied]\nend = true\n")
	Write(t, filepath.Join(at, "rules.toml"), "[workflows]\ndefault = \"small\"\n[[workflows.rule]]\ncategory = \"rules\"\nworkflow = \"custom\"\n[requests]\nworkflow = \"wish\"\ntaken = \"granted\"\ndeclined = \"denied\"\n")
	w.ConfigWith(`[roles]
owner = ["ask", "follow", "see", "change", "answer", "manage"]
developer = ["ask", "follow", "see", "change", "answer"]
[people]
ann = ["owner"]
bo = ["developer"]
[apply]
workflow = "custom"
by = ["owner"]
manage = true
` + strings.Join(more, ""))
	_, err := w.Apply(t.Context(), factory.Caller{Actor: Ann}, AsFirst)
	Must(t, err)
	return w
}

func (w *Trial) Carried(act string) ledger.Event {
	w.T.Helper()
	events, err := w.Log("")
	Must(w.T, err)
	events = slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Session != act })
	if len(events) != 1 {
		w.T.Fatalf("%s left the events %+v", act, events)
	}
	return events[0]
}
