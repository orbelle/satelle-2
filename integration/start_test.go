package integration

import (
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	gitSignIn = "the-sign-in-of-ann-at-github-1618"

	createsAtGitHub = `#!/bin/sh
set -eu
test "$1 $2 $4" = "repo create --private"
git init --quiet --bare --initial-branch main "REMOTES/$3.git"
git -C "REMOTES/$3.git" config http.receivepack true
`
	remoteShell = `#!/bin/sh
test "$1" = worker.example || exit 255
shift
cd "REMOTE"
exec env -i HOME="REMOTE" PATH="REMOTE/bin:/usr/bin:/bin" sh -c "$*"
`
	remoteDocker = `#!/bin/sh
set -eu
case $1 in
pull) ;;
run)
	for word do
		test "${before-}" != --env-file || cp "$word" started.env
		before=$word
	done
	echo "$before" > started.image ;;
*) exit 2 ;;
esac
`
)

type block struct {
	text        string
	check, list bool
}

func blocksOf(page string) (all []block) {
	_, after, _ := strings.Cut(page, "\n## 1. ")
	list, rest, _ := strings.Cut(after, "\n## 2. ")
	for i, part := range []string{list, rest} {
		pieces := strings.Split(part, "\n```")
		for j := 1; j < len(pieces); j += 2 {
			before := strings.TrimSpace(pieces[j-1])
			all = append(all, block{text: strings.TrimPrefix(pieces[j], "sh\n"), list: i == 0,
				check: regexp.MustCompile(`\bCheck\b`).MatchString(before[strings.LastIndex(before, "\n\n")+1:])})
		}
	}
	return all
}

func onlyTo(t *testing.T, name, address string) (proxy string) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != name {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		c, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		testutil.Pass(c, address)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestAnAgentSetsUpAFactoryWithTheCommandsOfThePageUntilARemoteMachineHasDoneAStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.github = githubtest.New(t)
	w.github.Installs(7, "acme", []string{"ann-at-github"}, githubtest.Repository{ID: 71, Name: "acme/first"})
	w.github.SignsIn("ann-at-github")
	w.serveThePages()
	image := w.workerImage()
	page, err := fixtureCommand(t, w.newer.program, "help", "start").Output()
	if err != nil {
		t.Fatal(err)
	}

	host := gitHost(t, w.remotes, func(_, token string) bool {
		_, permissions, ends := w.github.Given(token)
		return token == gitSignIn || permissions["contents"] == "write" && ends.After(time.Now())
	}, nil)
	atGitHub := fmt.Sprintf("[user]\n\tname = Ann\n\temail = ann@example.com\n[http \"https://github.com\"]\n\tproxy = %s\n\tsslVerify = false\n", onlyTo(t, "github.com:443", host.Listener.Addr().String()))
	coder := strings.Replace(agentProgram("claude", "ANTHROPIC_API_KEY", coderKey, "CODER_KEY"), `echo made > "made-$SATELLE_ITEM"`, "echo hello from the remote machine > hello.txt", 1)
	downloads := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		io.WriteString(rw, map[string]string{"/latest": "7.1", "/7.1/linux-x64/claude": coder,
			"/7.1/manifest.json": fmt.Sprintf("{\n  \"platforms\": {\n    \"darwin-x64\": {\n      \"checksum\": \"00\"\n    },\n    \"linux-x64\": {\n      \"binary\": \"claude\",\n      \"checksum\": \"%x\"\n    }\n  }\n}\n", sha256.Sum256([]byte(coder)))}[r.URL.Path])
	}))
	t.Cleanup(downloads.Close)

	m := w.machine("laptop", release{})
	tools := m.bin
	m.bin = filepath.Join(m.home, ".local", "bin")
	m.path = m.bin + ":" + tools + ":" + filepath.Join(repoRoot(t), "cmd", "satelle", "testdata", "bin") + ":/usr/bin:/bin"
	shell, ca := filepath.Join(m.home, "shell"), filepath.Join(m.home, "ca.pem")
	m.env = append(m.env, "PATH="+m.path, "SHELL="+shell, "USER=ann", "CURL_CA_BUNDLE="+ca)
	remote := filepath.Join(commandRoot(t), "remote")
	at := strings.NewReplacer("REMOTES", w.remotes, "REMOTE", remote)
	for name, text := range map[string]string{
		shell:                                  "#!/bin/sh\nPATH='" + m.path + "'\nexport PATH\nwhile test \"$1\" != -c; do shift; done\neval \"$2\"\n",
		ca:                                     string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: downloads.Certificate().Raw})),
		filepath.Join(m.home, ".gitconfig"):    atGitHub + "[credential \"https://github.com\"]\n\thelper = \"!echo username=ann; echo password=" + gitSignIn + "; :\"\n",
		filepath.Join(tools, "gh"):             at.Replace(createsAtGitHub),
		filepath.Join(tools, "ssh"):            at.Replace(remoteShell),
		filepath.Join(remote, "bin", "docker"): remoteDocker,
		filepath.Join(remote, "gitconfig"):     atGitHub,
		filepath.Join(w.stage, "system", "linger"):          "",
		filepath.Join(w.stage, "does-write"):                "echo hello > hello.txt\n",
		filepath.Join(m.home, "satelle-start", "agent-key"): coderKey + "\n",
	} {
		writeFile(t, name, text)
	}

	text := string(page)
	for from, to := range map[string]string{
		"https://github.com/orbelle/satelle-2/releases":    w.releases,
		"https://downloads.claude.ai/claude-code-releases": downloads.URL,
		"SERVER=https://satelle.example":                   "SERVER=" + w.server,
		"ORG=your-organisation":                            "ORG=acme",
	} {
		if !strings.Contains(text, from) {
			t.Fatalf("the page does not hold %s", from)
		}
		text = strings.ReplaceAll(text, from, to)
	}
	runs := func(b block) *exec.Cmd {
		cmd := fixtureCommand(t, "sh", "-ec", b.text)
		cmd.Dir, cmd.Env = m.home, m.env
		return cmd
	}
	blocks := blocksOf(text)
	for i, b := range blocks {
		if !b.list && !b.check && (i+1 == len(blocks) || !blocks[i+1].check) {
			t.Errorf("no check follows this block of the page:\n%s", b.text)
		}
		if b.check {
			var said []byte
			var failed error
			testutil.Await(t, "this check of the page ends with 0:\n"+b.text, func() bool {
				said, failed = runs(b).CombinedOutput()
				return failed == nil
			}, func() string { return fmt.Sprintf("%v\n%s\n%s", failed, said, w.said()) }, w.runs...)
			continue
		}
		if b.list && (strings.Contains(b.text, "satelle login") || strings.Contains(b.text, "satelle key new")) {
			w.confirmed(runs(b))
			continue
		}
		said, err := runs(b).CombinedOutput()
		if err != nil {
			t.Fatalf("this block of the page ends with %v:\n%s\n%s", err, b.text, said)
		}
		switch {
		case b.list && strings.Contains(b.text, "satelle join"):
			lines := strings.Fields(string(said))
			address := strings.TrimPrefix(lines[len(lines)-1], w.server)
			offered := w.browser.Follow(w.browser.Click(w.browser.Open(w.server+address), "Choose an installation at GitHub"))
			if done := w.browser.Follow(w.browser.Submit(offered, address, url.Values{"do": {"connect"}})); done.Status != http.StatusOK {
				t.Fatalf("the organisation is not connected: %d\n%s", done.Status, done.Body)
			}
			pages := w.services[0]
			pages.kill()
			pages.env = append(pages.env, "SATELLE_SERVER_GITHUB_URL=https://github.com")
			pages.start()
		case strings.Contains(b.text, "satelle service install"):
			m.factory = filepath.Join(m.home, "first")
			m.boot()
		case strings.Contains(b.text, "git remote set-url"):
			if said := m.ok("status"); !strings.Contains(said, "no server: this machine works alone") {
				t.Errorf("the first story was done with a server:\n%s", said)
			}
		case strings.Contains(b.text, "docker run"):
			given := strings.Fields(readIf(t, filepath.Join(remote, "started.env")))
			if named := strings.Fields(w.newer.line)[1]; strings.TrimSpace(readIf(t, filepath.Join(remote, "started.image"))) != "ghcr.io/orbelle/satelle-2-worker:v"+named {
				t.Errorf("the image that is started is %s, and the release is %s", readIf(t, filepath.Join(remote, "started.image")), named)
			}
			if slices.ContainsFunc(given, func(line string) bool {
				return strings.HasPrefix(line, "SATELLE_GIT_TOKEN") || strings.Contains(line, gitSignIn)
			}) {
				t.Error("the remote machine is given a git token of a person")
			}
			w.runs = append(w.runs, w.starts(image, append(given, "SSL_CERT_FILE="+ca, "GIT_CONFIG_SYSTEM="+filepath.Join(remote, "gitconfig"))...).Program)
		}
	}

	story := func(name string) string {
		return strings.TrimSpace(readIf(t, filepath.Join(m.home, "satelle-start", name+".id")))
	}
	here := m.worker()
	for _, did := range m.doers(story("two")) {
		if strings.HasSuffix(did, " on "+here) {
			t.Errorf("the story for the remote machine was worked on at the first one: %s", did)
		}
	}
	if said := git(t, filepath.Join(w.remotes, "acme", "first.git"), "show", "main:hello.txt"); said != "hello from the remote machine" {
		t.Errorf("at GitHub hello.txt says %q", said)
	}
	if left, err := os.ReadDir(remote); err != nil || slices.ContainsFunc(left, func(e os.DirEntry) bool { return e.Name() == "satelle-worker.env" }) {
		t.Errorf("the file with the keys is left on the remote machine: %v", err)
	}
}
