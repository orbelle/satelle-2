package integration

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

const movePath = "two installed machines share work while their host moves from two services to one, and every story ends"

func (i *installed) signedInAt(server string) (s client.SignIn) {
	i.t.Helper()
	if err := json.Unmarshal(readBytes(i.t, filepath.Join(i.home, ".config", "satelle", "sign-ins", url.PathEscape(server)+".json")), &s); err != nil {
		i.t.Fatal(err)
	}
	return s
}

func (h *hosted) renews() bool {
	h.i.t.Helper()
	return regexp.MustCompile(`satelle_requests_total\{service="` + h.name + `",route="POST ` + cloud.PrimePath + `",kind="machine",status="200"\} [1-9]`).MatchString(h.report())
}

func TestAFactoryGoesOnWhileItsHostMovesFromTwoServicesToOne(t *testing.T) {
	t.Parallel()
	t.Log(movePath)
	first := install(t)
	first.db = cloudtest.Empty(t)
	issuer := oidctest.New(t, "satelle", "provider-secret-1")
	hub, moves := first.services(issuer)
	stays := first.hold(cloud.ServerName)
	stays.command = first.command(cloud.ServerName, append(first.serverSettings(issuer, stays.url), "SATELLE_SERVER_HUB_URL="+hub.url)...)
	for _, h := range []*hosted{moves, stays, hub} {
		h.start()
		h.healthy()
	}
	first.makeFactory()
	stage := t.TempDir()
	second := first.shared(stage)
	hosts := []*installed{first, second}
	var serving []*program
	var browsers []*browsertest.Browser
	for n, h := range hosts {
		server := []*hosted{moves, stays}[n].url
		b := browsertest.New(t, nil)
		cloudtest.SignIn(b, issuer, server, cloudtest.Ann, "/")
		browsers = append(browsers, b)
		h.login(server, b)
		h.ok("join")
		p := h.serve()
		serving = append(serving, p)
		h.until("it has its role", func() bool {
			return strings.Contains(p.log.String(), []string{"this machine is prime", "this machine stands by"}[n])
		})
	}
	watch := func(what string, done func() bool) {
		t.Helper()
		oneStartsNew(first, second, what, 3*time.Minute, done)
	}
	raise := func(on *installed, title string) string {
		t.Helper()
		file := filepath.Join(on.home, "story.toml")
		writeFile(t, file, fmt.Sprintf("title = %q\ntext = \"a text\"\nrepository = \"trial\"\n", title))
		return on.raise(file)
	}
	ended := func(on *installed, ids []string) func() bool {
		return func() bool {
			list := on.ok("story", "ls")
			return !slices.ContainsFunc(ids, func(id string) bool { return !strings.Contains(list, id+"  small  last") })
		}
	}
	before, stayed := first.signedInAt(moves.url), second.signedInAt(stays.url)
	if before.Hub != hub.url || stayed.Hub != hub.url {
		t.Fatalf("before the move the machines use %s and %s, and not %s", before.Hub, stayed.Hub, hub.url)
	}

	var ids []string
	for round, title := range []string{"while the address changes", "while the server is replaced"} {
		os.Remove(filepath.Join(stage, "open"))
		now := []string{raise(first, title), raise(first, title)}
		ids = append(ids, now...)
		watch("each machine is in the middle of a step", func() bool { return bothInAStep(stage, now) })
		if round == 0 {
			moves.command = first.command(cloud.ServerName, first.serverSettings(issuer, moves.url)...)
		}
		moves.replace()
		if round == 0 {
			watch("the first machine knows the new address", func() bool { return first.signedInAt(moves.url).Hub == moves.url })
		}
		watch("the first machine renews at the server", moves.renews)
		writeFile(t, filepath.Join(stage, "open"), "")
		watch("every story ends", ended(first, ids))
	}
	after := before
	after.Hub = moves.url
	if first.signedInAt(moves.url) != after || second.signedInAt(stays.url) != stayed {
		t.Error("a machine has another sign-in than before the move, or the second one left the old address")
	}
	if !hub.renews() {
		t.Error("no machine renewed at the old address")
	}

	first.stop(serving[0])
	watch("the machine at the old address is prime", second.startsNew)
	ids = append(ids, raise(second, "after the move"))
	watch("the story ends there", ended(second, ids))
	held := slices.Concat(first.kept(), second.kept())
	watch("all is sent", func() bool { return second.status().Joined.Unsent == 0 })
	read := first.readBack(browsers[0], moves.url)
	if err := ledger.Verify(read); err != nil {
		t.Errorf("the ledger of the server: %v", err)
	}
	for _, e := range held {
		if e.Sequence > uint64(len(read)) || read[e.Sequence-1].Hash != e.Hash {
			t.Errorf("event %d (%s %s) of a machine is not in the ledger of the server", e.Sequence, e.Operation, e.Subject)
		}
	}
	first.eachOnce(stage, read, ids)
}
