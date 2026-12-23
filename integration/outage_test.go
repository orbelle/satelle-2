package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const outagePath = "two installed machines share work, the server goes away and comes back, and every story ends"

func (i *installed) startsNew() bool {
	i.t.Helper()
	j := i.status().Joined
	prime, found := cloud.PrimeOf(j.Hosts)
	return found && prime.This && j.Until != nil && time.Now().Before(*j.Until)
}

func (i *installed) namings() (rows [][2]int64) {
	i.t.Helper()
	conn, err := pgx.Connect(i.t.Context(), i.db.Owner)
	if err != nil {
		i.t.Fatal(err)
	}
	defer conn.Close(i.t.Context())
	found, err := conn.Query(i.t.Context(), "SELECT term, coalesce(host, 0) FROM cloud.events ORDER BY sequence")
	if err != nil {
		i.t.Fatal(err)
	}
	rows, err = pgx.CollectRows(found, func(row pgx.CollectableRow) (r [2]int64, err error) {
		err = row.Scan(&r[0], &r[1])
		return r, err
	})
	if err != nil {
		i.t.Fatal(err)
	}
	return rows
}

func (i *installed) shared(stage string) (second *installed) {
	i.t.Helper()
	at := filepath.Join(i.factory, ".satelle")
	did := "echo \"$SATELLE_ITEM $SATELLE_STEP$SATELLE_GATE\" >> " + stage + "/did\n"
	for name, text := range map[string]string{
		"scripts/make": "#!/bin/sh\nset -eu\n" + did + "echo $HOME > " + stage + "/begun-$SATELLE_ITEM\nwhile [ ! -e " + stage + "/open ]; do sleep 0.1; done\n" +
			"echo made > made-$SATELLE_ITEM\ngit add --all\ngit commit -q -m made\n",
		"scripts/look":         "#!/bin/sh\nset -eu\n" + did + "test -s made-$SATELLE_ITEM\n",
		"scripts/add":          "#!/bin/sh\nset -eu\n" + did + "echo more >> made-$SATELLE_ITEM\ngit commit -q -am more\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"make\"\ngates = [\"neat\"]\npass = \"second\"\n[steps.second]\ncommand = \"add\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.neat]\ncommand = \"look\"\n[gates.liked]\nperson = \"reader\"\n[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	} {
		writeFile(i.t, filepath.Join(at, name), text)
		if strings.HasPrefix(name, "scripts/") {
			if err := os.Chmod(filepath.Join(at, name), 0o755); err != nil {
				i.t.Fatal(err)
			}
		}
	}
	git(i.t, i.factory, "add", "--all")
	git(i.t, i.factory, "commit", "-q", "-m", "Share")
	bare := filepath.Join(i.t.TempDir(), "remote.git")
	git(i.t, i.home, "clone", "-q", "--bare", i.factory, bare)
	git(i.t, i.factory, "remote", "add", "origin", bare)
	i.ok("apply")
	second = i.another()
	git(i.t, second.factory, "remote", "set-url", "origin", bare)
	return second
}

func oneStartsNew(first, second *installed, what string, within time.Duration, done func() bool) {
	first.t.Helper()
	for end := time.Now().Add(within); !done(); time.Sleep(200 * time.Millisecond) {
		if first.startsNew() && second.startsNew() {
			first.t.Fatal("AC6: two machines say that new work starts on them")
		}
		if time.Now().After(end) {
			first.t.Fatalf("it never came to this: %s\n%s\n%s", what, first.ok("status"), second.ok("status"))
		}
	}
}

func bothInAStep(stage string, ids []string) bool {
	homes := map[string]bool{}
	for _, id := range ids {
		home, _ := os.ReadFile(filepath.Join(stage, "begun-"+id))
		homes[string(home)] = len(home) != 0
	}
	return len(homes) == 2 && !homes[""]
}

func (i *installed) eachOnce(stage string, read []ledger.Event, ids []string) {
	i.t.Helper()
	finished := map[string]int{}
	for _, e := range read {
		var said struct{ Gate string }
		if e.Operation == engine.OpFinished && json.Unmarshal([]byte(e.Evidence), &said) == nil {
			finished[e.Subject+" "+e.Station+said.Gate]++
		}
	}
	ran := map[string]int{}
	for line := range strings.Lines(mustRead(i.t, filepath.Join(stage, "did"))) {
		ran[strings.TrimSpace(line)]++
	}
	for what, counts := range map[string]map[string]int{"finished": finished, "run": ran} {
		for name, n := range counts {
			if n != 1 {
				i.t.Errorf("AC6: %s was %s %d times", name, what, n)
			}
		}
		if len(counts) != 3*len(ids) {
			i.t.Errorf("AC6: %d steps and gates were %s and not %d: %v", len(counts), what, 3*len(ids), counts)
		}
	}
	of, last := map[int64]int64{}, int64(0)
	for _, n := range i.namings() {
		if host, known := of[n[0]]; known && host != n[1] || n[0] < last {
			i.t.Errorf("AC6: number %d is of hosts %d and %d, after number %d", n[0], host, n[1], last)
		}
		of[n[0]], last = n[1], n[0]
	}
}

func TestTwoMachinesComeThroughAnOutageOfTheServerAC6(t *testing.T) {
	t.Parallel()
	t.Log(outagePath)
	first := install(t)
	server, b, hub := first.serviceOf()
	hub.start()
	hub.healthy()
	first.makeFactory()
	stage := t.TempDir()
	second := first.shared(stage)
	hosts := []*installed{first, second}
	for i, h := range hosts {
		h.login(server, b)
		h.ok("join")
		p := h.serve()
		h.until("it has its role", func() bool {
			return strings.Contains(p.log.String(), []string{"this machine is prime", "this machine stands by"}[i])
		})
	}
	watch := func(what string, done func() bool) {
		t.Helper()
		oneStartsNew(first, second, what, time.Minute, done)
	}
	file := filepath.Join(first.home, "story.toml")
	raise := func(title string) string {
		t.Helper()
		writeFile(t, file, fmt.Sprintf("title = %q\ntext = \"a text\"\nrepository = \"trial\"\n", title))
		return strings.Fields(first.ok("story", "new", file))[0]
	}
	var ids []string
	for _, c := range []struct{ opens, back time.Duration }{{4 * time.Second, 8 * time.Second}, {store.Lease + 3*time.Second, store.Lease + 8*time.Second}} {
		os.Remove(filepath.Join(stage, "open"))
		now := []string{raise("one"), raise("two")}
		watch("each machine is in the middle of a step", func() bool {
			return bothInAStep(stage, now) && first.status().Joined.Unsent == 0
		})
		gone := time.Now()
		hub.kill()
		watch("the server is known to be away", func() bool { return first.status().Joined.Away != nil && second.status().Joined.Away != nil })
		now = append(now, raise("kept"))
		if out := first.ok("status"); !strings.Contains(out, "the server does not answer since ") {
			t.Errorf("AC5: status says\n%s", out)
		}
		watch("the steps may end", func() bool { return time.Now().After(gone.Add(c.opens)) })
		writeFile(t, filepath.Join(stage, "open"), "")
		watch("the server may come back", func() bool { return time.Now().After(gone.Add(c.back)) })
		held := slices.Concat(first.kept(), second.kept())
		hub.start()
		hub.healthy()
		ids = append(ids, now...)
		watch("every story ends", func() bool {
			ended := first.ok("story", "ls")
			return !slices.ContainsFunc(ids, func(id string) bool { return !strings.Contains(ended, id+"  small  last") })
		})
		watch("all is sent", func() bool { return first.status().Joined.Unsent == 0 })
		read := first.readBack(b, server)
		if err := ledger.Verify(read); err != nil {
			t.Errorf("AC6: the ledger of the hub: %v", err)
		}
		for _, e := range held {
			if e.Sequence > uint64(len(read)) || read[e.Sequence-1].Hash != e.Hash {
				t.Errorf("AC6: event %d (%s %s) of the outage is not in the ledger of the hub", e.Sequence, e.Operation, e.Subject)
			}
		}
		first.eachOnce(stage, read, ids)
		for _, h := range hosts {
			if files, _ := filepath.Glob(filepath.Join(h.factory, ".satelle", "runtime", "ledger-aside-*")); len(files) != 0 {
				t.Errorf("AC6: events were set aside in %v", files)
			}
		}
	}
}
