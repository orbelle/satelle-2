package integration

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

func TestAnOperatorDecidesAndTheStoryEnds(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	given := filepath.Join(i.home, "given")
	at := filepath.Join(i.factory, ".satelle")
	writeFile(t, filepath.Join(at, "satelle.toml"), fmt.Sprintf("name = \"trial\"\n[machine]\nitems = 1\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\n[people]\n%q = []\n", u.Username))
	writeFile(t, filepath.Join(at, "scripts", "work"), `#!/bin/sh
set -eu
echo "$SATELLE_REPLY $SATELLE_REPLY_NOTE" >> '`+given+`'
case $SATELLE_REPLY in
"") cat > "$SATELLE_ACTION" <<'END'
kind = "decide"
title = "Which colour"
reason = "it is a matter of taste"
[[options]]
title = "Red"
follows = "it is seen"
recommended = true
[[options]]
title = "Blue"
follows = "it is calm"
END
;;
2) cat > "$SATELLE_ACTION" <<'END'
kind = "do"
title = "Open an account"
reason = "only a person can sign"
steps = ["Sign the form"]
value = "the number of the account"
END
;;
done) grep -q "Open an account" "$SATELLE_ASKED" ;;
*) exit 1 ;;
esac
`)
	git(t, i.factory, "add", "--all")
	git(t, i.factory, "commit", "-q", "-m", "Ask")
	i.ok("apply")
	i.login(server, b)
	i.ok("join")
	i.serve()
	file := filepath.Join(i.home, "asking.toml")
	writeFile(t, file, "title = \"A part\"\nrepository = \"trial\"\n")
	id := i.raise(file)

	reads := func(title string) (open host.Action) {
		t.Helper()
		i.until("status lists "+title, func() bool {
			for _, a := range i.status().Actions {
				if a.Item == id && a.Title == title {
					open = a
				}
			}
			return open.ID != 0
		})
		if said := i.ok("status"); !strings.Contains(said, fmt.Sprintf("  %d  %s  %s  %s", open.ID, title, id, open.Kind)) {
			t.Errorf("status says\n%s", said)
		}
		return open
	}
	i.ok("reply", fmt.Sprint(reads("Which colour").ID), "2", "the calm one")
	account := fmt.Sprint(reads("Open an account").ID)
	if out, err := i.satelle("reply", account, "done"); err == nil || !strings.Contains(out, "the number of the account") {
		t.Errorf("done without the value: %v %s", err, out)
	}
	i.ok("reply", account, "done", "7731")
	i.until("the story ends", func() bool { return strings.Contains(i.ok("story", "ls"), id+"  small  last") })
	if got, err := os.ReadFile(given); err != nil || string(got) != " \n2 the calm one\ndone 7731\n" {
		t.Errorf("the script was given %q %v", got, err)
	}
	var did []string
	i.until("the server holds the ledger", func() bool {
		did = nil
		for _, e := range i.readBack(b, server) {
			if e.Subject == id && (e.Operation == "engine.asked" || e.Operation == "engine.replied") {
				did = append(did, e.Operation+" "+e.Actor)
			}
		}
		return len(did) == 4
	})
	if want := []string{"engine.asked satelle", "engine.replied " + u.Username, "engine.asked satelle", "engine.replied " + u.Username}; !slices.Equal(did, want) {
		t.Errorf("the server holds %q", did)
	}
}
