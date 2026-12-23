package integration

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const remoteTables = `
[remotes.box]
check = "box-check"
start = "box-start"
stop = "box-stop"
key = "WORKER_KEY"
secrets = ["GIVEN_CODER", "GIVEN_READER", "SATELLE_GIT_TOKEN"]
most = 1
after = "2s"
idle = "8s"
life = "10m"
silent = "3m"
every = "2s"
limit = "1m"
tries = 1
[secrets.WORKER_KEY]
command = "vault"
[secrets.GIVEN_CODER]
command = "vault"
[secrets.GIVEN_READER]
command = "vault"
[secrets.SATELLE_GIT_TOKEN]
command = "vault"
`

const boxStart = `#!/bin/sh
set -eu
. "$HOME/box"
export CODER_KEY="$GIVEN_CODER" READER_KEY="$GIVEN_READER"
tr '\0' ' ' < "/proc/$$/cmdline" >> "$HOME/lines"
docker run --detach --name "$SATELLE_REMOTE" --label "$LABEL" --network "container:$RELAY" --volume "$CA:/ca.pem:ro" --env SSL_CERT_FILE=/ca.pem --env GIT_SSL_CAINFO=/ca.pem \
	--env SATELLE_REMOTE --env SATELLE_SERVER --env SATELLE_FACTORY_URL --env SATELLE_AGENT_SIGNIN_KEY --env SATELLE_GIT_TOKEN --env CODER_KEY --env READER_KEY "$IMAGE"
docker inspect --format '{{.Path}} {{.Args}}' "$SATELLE_REMOTE" >> "$HOME/lines"
`

const boxCheck = `#!/bin/sh
docker info > /dev/null 2>&1 || exit 75
[ "$(docker inspect --format '{{.State.Running}}' "$SATELLE_REMOTE" 2> /dev/null)" = true ]
`

const boxStop = `#!/bin/sh
set -eu
there=$(docker ps --all --quiet --filter "name=^$SATELLE_REMOTE\$")
[ -n "$there" ] || exit 0
docker logs "$SATELLE_REMOTE" > "$HOME/remote.log" 2>&1
docker stop -t 30 "$SATELLE_REMOTE"
docker rm --volumes "$SATELLE_REMOTE"
`

func TestAC7ARemoteStartsForWaitingWorkDoesAStoryAndIsStoppedWithNobodyPresent(t *testing.T) {
	t.Parallel()
	y := newYard(t, "", func(files map[string]string) {
		files["satelle.toml"] += remoteTables
		files["workflows/kept.toml"] = "name = \"kept\"\nstart = \"first\"\n[steps.first]\ncommand = \"keep\"\npass = \"last\"\n[steps.last]\nend = true\n"
		files["workflows/rules.toml"] = "[[workflows.rule]]\nworkflow = \"kept\"\ncategory = \"kept\"\n" + files["workflows/rules.toml"]
		files["scripts/keep"] = "#!/bin/sh\nwhile test ! -e \"$HOME/open\"; do sleep 0.1; done\n"
		files["scripts/vault"] = "#!/bin/sh\ncat \"$HOME/vault/$SATELLE_SECRET\"\n"
		files["scripts/box-start"], files["scripts/box-check"], files["scripts/box-stop"] = boxStart, boxCheck, boxStop
	})
	secrets := map[string]string{"WORKER_KEY": y.key, "GIVEN_CODER": coderKey, "GIVEN_READER": readerKey, "SATELLE_GIT_TOKEN": gitToken}
	for name, value := range secrets {
		writeFile(t, filepath.Join(y.home, "vault", name), value+"\n")
	}
	label := "satelle.test=" + y.relay
	writeFile(t, filepath.Join(y.home, "box"), "LABEL="+label+"\nRELAY="+y.relay+"\nCA="+y.ca+"\nIMAGE="+y.image+"\n")
	there := func() string { return dockerOK(t, "ps", "--all", "--quiet", "--filter", "label="+label) }
	t.Cleanup(func() {
		for _, id := range strings.Fields(there()) {
			if t.Failed() {
				out, _ := docker(t, "logs", id)
				t.Logf("the remote says:\n%s", out)
			}
			docker(t, "rm", "--force", "--volumes", id)
		}
	})
	git(t, y.trial, "config", "http.receivepack", "true")
	git(t, y.factory, "remote", "add", "origin", y.from)
	git(t, y.factory, "config", "http.sslCAInfo", y.ca)
	git(t, y.factory, "config", "credential.helper", "!f() { echo username=git; echo password="+gitToken+"; }; f")
	git(t, filepath.Join(filepath.Dir(y.factory), "child"), "remote", "set-url", "origin", y.bare)

	for _, e := range dockerCommand().Env {
		if strings.HasPrefix(e, "DOCKER_") || strings.HasPrefix(e, "XDG_RUNTIME_DIR=") {
			y.env = append(y.env, e)
		}
	}
	serving := y.serve()
	y.until("the host is prime", func() bool { h, found := y.prime(); return found && h.This })
	remote := func() (r engine.RemoteRun) {
		_, state, err := engine.Fold(y.readBack(y.browser, y.server))
		if err != nil {
			t.Fatal(err)
		}
		if len(state.Remotes) > 1 {
			t.Fatalf("AC7: %d remotes were started for one story", len(state.Remotes))
		}
		for _, one := range state.Remotes {
			r = *one
		}
		return r
	}

	kept := y.raise("kept")
	y.comes("the prime has no room", func() bool { return y.worker(kept, "first") != "" })
	if r := remote(); r.ID != "" {
		t.Fatalf("AC7: a remote was started when nothing waited: %+v", r)
	}
	id := y.raise("small")
	y.comes("a remote is started", func() bool { return remote().ID != "" })
	if r := remote(); r.Name != "box" || r.By != "satelle" || !strings.HasPrefix(r.Reason, id+" waits since ") {
		t.Errorf("AC7: the ledger says of the start %+v", r)
	}
	y.comes("the remote joins", func() bool { return !remote().Joined.IsZero() })
	joined := remote()
	if page := y.page(); !strings.Contains(page, "remote box "+joined.ID) {
		t.Errorf("AC7: the page does not list the remote: %s", page)
	}
	y.comes("the story ends", func() bool { return y.ended(id) })
	if one, two := y.worker(id, "first"), y.worker(id, "second"); one != joined.Host || two != joined.Host || joined.Host == y.worker(kept, "first") {
		t.Errorf("AC7: the steps were done by %q and %q, and not by the remote, %q", one, two, joined.Host)
	}
	y.comes("the remote is stopped", func() bool { return !remote().Ended.IsZero() })
	r := remote()
	if r.Failed || !strings.HasPrefix(r.Why, "it had no work for") || r.Ending.Sub(r.Worked) < 8*time.Second {
		t.Errorf("AC7: it was stopped with %+v", r)
	}
	if left := there(); left != "" {
		t.Errorf("AC7: the containers %s are left", left)
	}
	if y.ended(kept) {
		t.Error("AC7: the prime had room")
	}
	writeFile(t, filepath.Join(y.home, "open"), "")
	y.comes("the work of the prime ends", func() bool { return y.ended(kept) })
	if r := remote(); r.ID != joined.ID {
		t.Errorf("AC7: another remote was started: %+v", r)
	}

	var ledger strings.Builder
	for _, e := range y.readBack(y.browser, y.server) {
		ledger.WriteString(e.Evidence + "\n")
	}
	lines := mustRead(t, filepath.Join(y.home, "lines"))
	if strings.Count(lines, "\n") != 1 || !strings.Contains(lines, "box-start") {
		t.Errorf("AC4: the command lines are %q", lines)
	}
	for where, text := range map[string]string{"the ledger": ledger.String(), "the log": serving.log.String(), "a command line": lines, "the log of the remote": mustRead(t, filepath.Join(y.home, "remote.log"))} {
		for name, value := range secrets {
			if strings.Contains(text, value) {
				t.Errorf("AC4: %s holds %s", where, name)
			}
		}
	}
}
