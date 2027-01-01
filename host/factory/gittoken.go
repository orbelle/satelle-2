package factory

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/cloud/client"
)

const (
	GivesGit = "git-credential"

	GitSignIn = "SATELLE_GIT_SIGNIN"
	GitCount  = "GIT_CONFIG_COUNT"
	GitKey    = "GIT_CONFIG_KEY_"
	GitValue  = "GIT_CONFIG_VALUE_"
	gitHelper = "credential.helper"
	AsToken   = "x-access-token"
	NoToken   = "no git token of the server: "
)

func fromServer() bool {
	return os.Getenv("SATELLE_SERVER") != "" && os.Getenv("SATELLE_FACTORY_URL") != "" && os.Getenv(GitToken) == "" && os.Getenv(GitSignIn) == ""
}

func startedHere() bool {
	if _, is := StillStarting(); is {
		return true
	}
	root := os.Getenv("SATELLE_FACTORY")
	return root != "" && Exists((&Factory{Root: root}).Runtime(StartedFile))
}

func tokenOfWorker() (host, token string) {
	from, err := url.Parse(os.Getenv("SATELLE_FACTORY_URL"))
	if token = os.Getenv(GitToken); token == "" || err != nil || from.Scheme != "https" || from.Hostname() == "" {
		return "", ""
	}
	return strings.ToLower(from.Host), token
}

func givenToken() (host, token string) {
	if dir := os.Getenv(GitSignIn); dir != "" {
		var hosts map[string]signedIn
		data, err := os.ReadFile(filepath.Join(dir, hostsFile))
		if err != nil || json.Unmarshal(data, &hosts) != nil {
			return "", ""
		}
		for host, s := range hosts {
			return host, s.Token
		}
	}
	if !startedHere() {
		return "", ""
	}
	return tokenOfWorker()
}

func valueIn(env []string, name string) (value string) {
	for _, e := range env {
		if n, v, _ := strings.Cut(e, "="); n == name {
			value = v
		}
	}
	return value
}

func gitSettings(env []string) (n int, ok bool) {
	count := valueIn(env, GitCount)
	if count == "" {
		return 0, true
	}
	n, err := strconv.Atoi(count)
	return n, err == nil && n >= 0
}

func AsksServer(env []string) []string {
	if !fromServer() {
		return env
	}
	return OwnHelper(env)
}

func OwnHelper(env []string) []string {
	program, err := os.Executable()
	n, ok := gitSettings(env)
	if err != nil || !ok {
		return env
	}
	own := "!'" + strings.ReplaceAll(program, "'", `'\''`) + "' " + GivesGit
	return append(slices.Clone(env), fmt.Sprintf("%s=%d", GitCount, n+2),
		fmt.Sprintf("%s%d=%s", GitKey, n, gitHelper), fmt.Sprintf("%s%d=", GitValue, n),
		fmt.Sprintf("%s%d=%s", GitKey, n+1, gitHelper), fmt.Sprintf("%s%d=%s", GitValue, n+1, own))
}

func withoutServer(env []string) []string {
	env = append(slices.Clone(env), "GIT_TERMINAL_PROMPT=0")
	n, _ := gitSettings(env)
	for i := 1; i < n; i++ {
		before, at := strconv.Itoa(i-1), strconv.Itoa(i)
		if valueIn(env, GitKey+at) == gitHelper && strings.HasSuffix(valueIn(env, GitValue+at), "' "+GivesGit) {
			env = append(env, GitKey+before+"=satelle.none", GitKey+at+"=satelle.none")
		}
	}
	return env
}

func otherHelpers(ctx context.Context, does, asked string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "credential", does)
	cmd.Env = withoutServer(os.Environ())
	cmd.Stdin = strings.NewReader(asked)
	out, err := cmd.Output()
	return string(out), err
}

func handsToken(out io.Writer, token string) error {
	_, err := fmt.Fprintf(out, "username=%s\npassword=%s\n", AsToken, token)
	return err
}

func refusesAgent() error {
	inside := ""
	if root := os.Getenv("SATELLE_FACTORY"); os.Getenv("SATELLE_SESSION") != "" {
		inside = OfAgent
	} else if root != "" {
		var err error
		if inside, _, _, err = (&Factory{Root: root}).Inside(); err != nil {
			return Untold(err)
		}
	}
	if inside == OfAgent {
		return errors.New("an agent gets no git token of the server")
	}
	return nil
}

func tokenOfServer(ctx context.Context, host string) (string, error) {
	at, err := client.Which(os.Getenv("SATELLE_SERVER"))
	if err != nil {
		return "", err
	}
	if at.Factory == "" {
		return "", errors.New("the server gives a git token only for one factory, and this sign-in is for every one: make the key with satelle key new NAME --factory FACTORY")
	}
	given, err := at.GitToken(ctx, at.Factory)
	if err != nil {
		return "", err
	}
	switch given.Host {
	case "":
		return "", errors.New("the server does not say which address its git token is for, so it is not used: it needs a newer satelle-server")
	case host:
		return given.Token, nil
	}
	return "", fmt.Errorf("the server gives a git token for %s, and none for %s", given.Host, host)
}

func GitCredential(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("it takes: get, store or erase")
	}
	if err := refusesAgent(); err != nil {
		return err
	}
	asked, said := "", map[string]string{}
	lines := bufio.NewScanner(in)
	for lines.Scan() && lines.Text() != "" {
		asked += lines.Text() + "\n"
		name, value, _ := strings.Cut(lines.Text(), "=")
		said[name] = value
	}
	if err := lines.Err(); err != nil {
		return err
	}
	asked += "\n"
	switch args[0] {
	case "get":
	case "store":
		if said["username"] != AsToken {
			otherHelpers(ctx, "approve", asked)
		}
		return nil
	case "erase":
		otherHelpers(ctx, "reject", asked)
		return nil
	default:
		return nil
	}
	if host, token := givenToken(); token != "" && said["protocol"] == "https" && strings.EqualFold(said["host"], host) {
		return handsToken(out, token)
	}
	if signed, err := otherHelpers(ctx, "fill", asked); err == nil {
		_, err := io.WriteString(out, signed)
		return err
	}
	if said["protocol"] != "https" || !fromServer() || !startedHere() {
		return nil
	}
	token, err := tokenOfServer(ctx, said["host"])
	if err != nil {
		return fmt.Errorf(NoToken+"%w", err)
	}
	return handsToken(out, token)
}
