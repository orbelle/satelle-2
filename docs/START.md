# From nothing to the first finished story

This page is for an agent that sets up a factory. It leads from a machine without satelle to a story that is done on a
remote machine. `satelle help start` prints it. The machine has
[what every machine needs](MACHINES.md#what-every-machine-needs) but satelle. A person is asked once, in part 1. After that
there are only commands. Read [What a factory is made of](FACTORY.md) first.

Run the blocks in their order, each in one shell. A block under "Check" ends with 0 once its step has worked. Until then
give it again every few seconds.

## 1. Ask a person once

Ask the person for everything in the list below in one message. For a factory on one machine, entry 1 is enough: take
the first two blocks, and go on with [part 2](#2-a-first-story-on-one-machine). Only the remote machine needs the others.

Ask for these values too. `FACTORY` names the factory, its folder and its new repository at GitHub. `SERVER` is the
address of the Satelle server, `ORG` the organisation at GitHub, and `REMOTE` the ssh name of the remote machine. Each
later block reads them, and goes into the folder of the factory once it is there:

```sh
umask 077
mkdir -p ~/satelle-start
cat > ~/satelle-start/env <<'EOF'
FACTORY=first
SERVER=https://satelle.example
ORG=your-organisation
REMOTE=worker.example
PATH="$HOME/.local/bin:$PATH"
umask 077
cd ~/"$FACTORY" 2> /dev/null || :
EOF
```

Install satelle:

```sh
. ~/satelle-start/env
curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh
```

Check:

```sh
. ~/satelle-start/env
satelle version
```

If not: the script says what is missing. [Install a release](RUN.md#install-a-release) has more, also where version 1 is
installed.

### The list

| | What only a person can do | Who | Where | Needed by |
|---|---|---|---|---|
| 1 | Install the agent program `claude` and sign it in | Whoever has the account | This machine: `claude`, and there `/login` | Every factory |
| 2 | Make an API key for `claude`, and put it into the file `~/satelle-start/agent-key` | Whoever has the account | The console of the provider, and this machine | The remote machine |
| 3 | Provide a machine with Linux on amd64 and docker, which ssh reaches without a password | Whoever runs the machine | That machine | The remote machine |
| 4 | Sign git in at GitHub: `gh auth login`, then `gh auth setup-git` | Somebody who may make a repository in the organisation | This machine | The remote machine |
| 5 | Confirm the sign-in of this machine | The owner of the server, or somebody invited to it | A browser, at the address that the command prints | The remote machine |
| 6 | Confirm the key with which the remote machine signs in | The same person | A browser, at the address that the command prints | The remote machine |
| 7 | Install the App in the organisation and connect it | An owner of the organisation, who signs in to the server as the same person | A browser, on the page that the block prints | The remote machine |
| 8 | Let the service run while nobody is signed in: `sudo loginctl enable-linger "$USER"` | An administrator | This machine, when it has Linux | The remote machine |

Where the work needs a secret, the person also opens the place that keeps it. [satelle.toml](SUBSTRATE.md#satelletoml)
says how a factory names one.

**Entry 1.** Check:

```sh
claude -p "Answer with ok."
```

**Entry 2.** Check:

```sh
ANTHROPIC_API_KEY="$(cat ~/satelle-start/agent-key)" claude -p "Answer with ok."
```

**Entry 3.** Check, which also fetches the image of the worker:

```sh
. ~/satelle-start/env
ssh "$REMOTE" docker pull --quiet "ghcr.io/orbelle/satelle-2-worker:v$(satelle version | cut -d ' ' -f 2)"
```

If not: where the pull is refused, the person signs docker in to `ghcr.io`.

**Entry 4.** Then make the repository, so that entry 7 can choose it:

```sh
. ~/satelle-start/env
gh repo create "$ORG/$FACTORY" --private
```

Check:

```sh
. ~/satelle-start/env
git ls-remote "https://github.com/$ORG/$FACTORY.git"
```

**Entry 5.** This prints an address and a code for the person, and waits:

```sh
. ~/satelle-start/env
satelle login "$SERVER"
```

Check:

```sh
. ~/satelle-start/env
satelle key ls
```

**Entry 6.** In the same way:

```sh
. ~/satelle-start/env
satelle key new "$FACTORY-remote" --work --factory "$FACTORY" --to 'cat > ~/satelle-start/work-key'
```

Check:

```sh
. ~/satelle-start/env
satelle key ls | grep "$FACTORY-remote" && test -s ~/satelle-start/work-key
```

For later keys a person can [allow them without a confirmation](RUN.md#keys-for-work-without-a-confirmation) once the
factory has joined.

**Entry 7.** Leave it out when the person already manages a factory that is connected to this organisation. The page for
the App needs a factory on the server. This one is there for that alone:

```sh
. ~/satelle-start/env
mkdir -p ~/satelle-start/"$ORG-at-github"
cd ~/satelle-start/"$ORG-at-github"
git init --quiet --initial-branch main
satelle init
mkdir -p .satelle/workflows .satelle/scripts
cat > .satelle/workflows/none.toml <<'EOF'
name = "none"
start = "none"

[steps.none]
command = "none"
pass = "done"

[steps.done]
end = true
EOF
cat > .satelle/scripts/none <<'EOF'
#!/bin/sh
EOF
chmod +x .satelle/scripts/none
git add --all
git commit --quiet --message "Connect the organisation"
satelle apply
satelle join "$SERVER" --as lead --no-service
echo "$SERVER/f/$ORG-at-github/github"
```

On that page the person presses "Install the App at GitHub" where it is not installed yet. If that did not connect it,
they press "Connect at GitHub", and Connect beside the organisation if several are listed. They tick no repository.

- The App is installed once for an organisation. Another factory, repository or machine of it is then connected with
  commands and no browser, as far as the installation reaches the repository.
- GitHub asks which repositories the App may reach. With **all repositories**, a later one needs no person, and the App
  may write to each of them. With **chosen repositories**, it may write only to those, and an owner of the organisation
  adds each later one at GitHub. Then choose the repository of entry 4 now.

Check:

```sh
. ~/satelle-start/env
cd ~/satelle-start/"$ORG-at-github"
satelle github | grep "is connected to"
```

**Entry 8.** Check:

```sh
loginctl show-user "$USER" --property=Linger --value | grep yes
```

A check that fails names what is missing. When each has passed, the person can go.

## 2. A first story on one machine

This needs no server and no GitHub. To begin with requests, reviews and releases instead of step 2.1, see
[Start from a factory that works](RUN.md#start-from-a-factory-that-works). Where such a factory lets only a story apply
its files, its first apply needs a person at a terminal. The one below does not.

### 2.1 Write the factory

[The smallest factory that works](FACTORY.md#the-smallest-factory-that-works) has no agent. In this one an agent writes,
a script checks, and another one lands the result on `main`. A bare repository takes the place of GitHub for now.

```sh
. ~/satelle-start/env
mkdir -p ~/"$FACTORY"
cd ~/"$FACTORY"
git init --quiet --initial-branch main
satelle init
mkdir -p .satelle/workflows .satelle/scripts .satelle/skills
cat > .satelle/workflows/delivery.toml <<'EOF'
name = "delivery"
start = "write"

[steps.write]
agent = "coder"
skill = "write"
writes = ["**"]
gates = ["check"]
pass = "land"
fail = "write"
hold = { rounds = 3, to = "blocked" }

[steps.land]
command = "land"
pass = "done"
fail = "blocked"

[steps.done]
end = true

[steps.blocked]
park = true
for = "orchestrator"

[[route]]
from = ["blocked"]
to = "write"

[gates.check]
command = "check"

[workflows]
default = "delivery"
EOF
cat > .satelle/agents.toml <<'EOF'
[agents.coder]
program = "claude"
model = "opus"
family = "claude"
limit = "30m"
sign_in = ["ANTHROPIC_API_KEY"]
EOF
cat > .satelle/skills/write.md <<'EOF'
Write what the story asks for, and nothing else. Satelle commits it.
The verdict is passed when the files say what the story asks for.
EOF
cat > .satelle/scripts/check <<'EOF'
#!/bin/sh
test -s hello.txt || { echo "hello.txt is missing or empty"; exit 1; }
EOF
cat > .satelle/scripts/land <<'EOF'
#!/bin/sh
set -eu
git push --quiet origin "$SATELLE_REVISION:refs/heads/$SATELLE_BASE"
EOF
chmod +x .satelle/scripts/check .satelle/scripts/land
git add --all
git commit --quiet --message "Start the factory"
git init --quiet --bare --initial-branch main ~/satelle-start/"$FACTORY.git"
git remote add origin ~/satelle-start/"$FACTORY.git"
git push --quiet --set-upstream origin main
```

Check:

```sh
. ~/satelle-start/env
satelle check
```

If not: it names the file and the key. [The files of a factory](SUBSTRATE.md) has every key. Where git asks who you are,
set `user.name` and `user.email` with `git config --global`, and repeat the block from `git commit` on.

### 2.2 Put it in force and let it work

```sh
. ~/satelle-start/env
satelle apply
satelle service install
```

Check:

```sh
. ~/satelle-start/env
satelle status | grep "serve runs"
```

If not: `satelle doctor` names each fault and the command that mends it. Where the machine has no service of the user, run
`nohup satelle serve > ~/satelle-start/serve.log 2>&1 &` instead.

### 2.3 Raise the story

The story has to name the repository. Without that it gets an empty folder to work in.

```sh
. ~/satelle-start/env
cat > ~/satelle-start/one.toml <<EOF
title = "Say hello"
text = "The file hello.txt has one line, which says hello."
repository = "$FACTORY"
EOF
satelle story new ~/satelle-start/one.toml | head -n 1 | cut -d ' ' -f 1 > ~/satelle-start/one.id
```

Check that the story is done and has landed:

```sh
. ~/satelle-start/env
satelle story show "$(cat ~/satelle-start/one.id)" | grep "step  *done" && git pull --quiet --ff-only && cat hello.txt
```

If not: `satelle log ID` says what each step and gate said, and `satelle status` what the story waits for. A story at
`blocked` goes on with `satelle move ID write` once the cause is mended.

## 3. The next story on a remote machine

This machine goes on to hand out the work, and the remote one does it.

### 3.1 Move the repository to GitHub

```sh
. ~/satelle-start/env
git remote set-url origin "https://github.com/$ORG/$FACTORY.git"
git push --quiet --set-upstream origin main
```

Check:

```sh
. ~/satelle-start/env
git ls-remote --exit-code origin main
```

If not: `gh auth status` says who is signed in.

### 3.2 Join the server

```sh
. ~/satelle-start/env
satelle join "$SERVER" --as lead
```

Check:

```sh
. ~/satelle-start/env
satelle status | grep " 0 events still to be sent"
```

If not: a name that another factory has is refused. Each other fault is in `satelle doctor`.

### 3.3 Connect the factory to GitHub

```sh
. ~/satelle-start/env
satelle github connect
```

Check:

```sh
. ~/satelle-start/env
satelle github | grep "$ORG/$FACTORY  *connected"
```

If not: `satelle github` says for each repository what it lacks and what comes next. One that the App does not reach was
not chosen in entry 7. See [Connect it with a command](RUN.md#connect-it-with-a-command).

### 3.4 Name the agent program for the remote machine

The remote machine installs what `tools.toml` lists. This lists the newest `claude`:

```sh
. ~/satelle-start/env
from=https://downloads.claude.ai/claude-code-releases
version=$(curl -fsSL "$from/latest")
sum=$(curl -fsSL "$from/$version/manifest.json" | tr -d ' \n' | sed 's/.*"linux-x64":{[^}]*"checksum":"\([0-9a-f]*\)".*/\1/')
cat > .satelle/tools.toml <<EOF
[tools.claude]
version = "$version"
url = "$from/$version/linux-x64/claude"
sha256 = "$sum"
workflows = ["delivery"]
EOF
git add .satelle/tools.toml
git commit --quiet --message "Name the agent program"
git push --quiet origin main
satelle apply
```

Check:

```sh
. ~/satelle-start/env
satelle status | grep "applied $(git rev-parse --short=12 HEAD)"
```

If not: `satelle check` names what is wrong. [tools.toml](SUBSTRATE.md#toolstoml) has the keys. What the list names and this
machine lacks, such as a scanner for secrets, `satelle machine tools` installs here.

### 3.5 Start the remote machine

It gets no git token of a person: the server gives it its own, as the factory is connected to GitHub. As a `server` it gets
each story first, and this machine only what it has no place for.

```sh
. ~/satelle-start/env
ssh "$REMOTE" 'umask 077; cat > satelle-worker.env' <<EOF
SATELLE_SERVER=$SERVER
SATELLE_FACTORY_URL=https://github.com/$ORG/$FACTORY.git
SATELLE_MACHINE_TYPE=server
SATELLE_AGENT_SIGNIN_KEY=$(cat ~/satelle-start/work-key)
ANTHROPIC_API_KEY=$(cat ~/satelle-start/agent-key)
EOF
ssh "$REMOTE" docker run --detach --stop-timeout 30 --name "satelle-$FACTORY" --env-file satelle-worker.env \
  "ghcr.io/orbelle/satelle-2-worker:v$(satelle version | cut -d ' ' -f 2)"
ssh "$REMOTE" rm satelle-worker.env
```

Check. The start can take some minutes:

```sh
. ~/satelle-start/env
satelle machine check "machine 2"
```

If not: `ssh "$REMOTE" docker logs "satelle-$FACTORY"` says what fails. `satelle status` lists the machines. One that was
started again has the next number. Before you repeat the block, remove the container with `docker rm --force`.
[A worker in a container](RUN.md#a-worker-in-a-container) has each variable.

### 3.6 Raise a story for it

```sh
. ~/satelle-start/env
cat > ~/satelle-start/two.toml <<EOF
title = "Say hello from afar"
text = "The file hello.txt has one line, which says hello from the remote machine."
repository = "$FACTORY"
EOF
satelle story new ~/satelle-start/two.toml | head -n 1 | cut -d ' ' -f 1 > ~/satelle-start/two.id
```

Check that the story is done, by machine 2:

```sh
. ~/satelle-start/env
satelle story show "$(cat ~/satelle-start/two.id)" | grep "step  *done" &&
  satelle log "$(cat ~/satelle-start/two.id)" --json | grep 'Worker": ".* 2"'
```

If not: look as in step 2.3. `satelle status` also says why no machine takes the work. To keep this machine from stories
altogether, give `satelle setting max_stories=0 --machine "$(hostname)" REASON`.

## 4. Go on from here

- Write in `.satelle/scripts/check` how your repository is tested, and in `.satelle/skills/write.md` how it is worked on.
- Commit and push a change of `.satelle`, and then `satelle apply` puts it in force.
- Another factory of the organisation: parts 2 and 3. Another repository: name it in `satelle.toml`, and give
  `satelle github connect`. Another machine: steps 3.5 and 3.6 with its name.
- [Running a factory](RUN.md) is for the work of each day, [Factories on machines of your own](MACHINES.md) for more
  machines, and [The files of a factory](SUBSTRATE.md) for every key.
