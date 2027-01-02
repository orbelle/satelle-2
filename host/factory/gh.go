package factory

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	SharedMemory = "/dev/shm"
	HostsFile    = "hosts.yml"
)

const ghSettings = "config.yml"

const GhToken = "token"

const ghProgram = "gh"

const GhConfig = "GH_CONFIG_DIR"

const GhSignIn = "SATELLE_GH_SIGNIN"

const plainSettings = "version: \"1\"\n"

type signedIn struct {
	Token string `json:"oauth_token"`
	User  string `json:"user"`
}

var GhTokens = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

func (f *Factory) ghFolders() string {
	return fmt.Sprintf("satelle-gh-%.8x-", sha256.Sum256([]byte(f.Root)))
}

func (f *Factory) SignsGhIn() (dir string, err error) {
	host, token := tokenOfWorker()
	if !f.Role.Started || token == "" {
		return "", nil
	}
	hosts, err := json.Marshal(map[string]signedIn{host: {Token: token, User: AsToken}})
	if err != nil {
		return "", err
	}
	if dir, err = f.ghFolder(); err != nil {
		return "", err
	}
	if err = errors.Join(os.WriteFile(filepath.Join(dir, HostsFile), hosts, 0o600), os.WriteFile(filepath.Join(dir, ghSettings), []byte(plainSettings), 0o600)); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func (f *Factory) ghFolder() (dir string, err error) {
	in := SharedMemory
	if os.Getenv(IsApart) != "" {
		in = ""
	}
	if dir, err = os.MkdirTemp(in, f.ghFolders()); err != nil {
		dir, err = os.MkdirTemp("", f.ghFolders())
	}
	return dir, err
}

func (f *Factory) GhThroughServer() (dir string, err error) {
	if !f.Role.Started || !fromServer() {
		return "", nil
	}
	if _, err := f.Finds(ghProgram); err != nil {
		return "", nil
	}
	program, err := os.Executable()
	if err != nil {
		return "", err
	}
	if dir, err = f.ghFolder(); err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "bin")
	if err = os.Mkdir(bin, 0o700); err == nil {
		err = os.Symlink(program, filepath.Join(bin, ghProgram))
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func HidesIn(signIn string) func(string) string {
	return func(text string) string {
		if signIn != "" {
			files, _ := filepath.Glob(filepath.Join(signIn, "*", GhToken))
			for _, file := range files {
				if token, err := os.ReadFile(file); err == nil && len(token) != 0 && strings.Contains(text, string(token)) {
					Conceal(string(token))
				}
			}
		}
		return Veil(text)
	}
}

func IsGh(program string) bool { return filepath.Base(program) == ghProgram }

func Gh(args []string) int {
	program, env, err := realGh(os.Environ())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return NoProgram
	}
	if dir := os.Getenv(GhSignIn); dir != "" && !managesSignIns(args) && refusesAgent() == nil && fromServer() && startedHere() {
		signed, err := signsCallIn(context.Background(), program, env, dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "satelle: gh is not signed in:", Veiled(err))
		} else if signed != "" {
			env = append(Without(env, []string{GhConfig}), GhConfig+"="+signed)
		}
	}
	fmt.Fprintln(os.Stderr, "satelle: gh cannot be started:", syscall.Exec(program, append([]string{program}, args...), env))
	return NoProgram
}

func realGh(env []string) (program string, rest []string, err error) {
	own, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	self, err := os.Stat(own)
	if err != nil {
		return "", nil, err
	}
	var path []string
	for _, dir := range filepath.SplitList(ValueIn(env, "PATH")) {
		at, err := exec.LookPath(filepath.Join(cmp.Or(dir, "."), ghProgram))
		if err == nil {
			if about, err := os.Stat(at); err == nil && os.SameFile(self, about) {
				continue
			}
			program = cmp.Or(program, at)
		}
		path = append(path, dir)
	}
	if program == "" {
		return "", nil, errors.New("satelle: gh" + offPath)
	}
	return program, append(Without(env, []string{"PATH"}), "PATH="+strings.Join(path, string(os.PathListSeparator))), nil
}

func managesSignIns(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "config", "alias":
		return true
	case "auth":
		return len(args) == 1 || !slices.Contains([]string{"token", "status", GivesGit}, args[1])
	}
	return false
}

func signsCallIn(ctx context.Context, program string, env []string, in string) (dir string, err error) {
	has := func(address string) bool {
		cmd := exec.CommandContext(ctx, program, "auth", "token", "--hostname", address)
		cmd.Env = env
		return cmd.Run() == nil
	}
	address := ""
	if web, err := url.Parse(WebOf(os.Getenv("SATELLE_FACTORY_URL"), "")); err == nil {
		address = strings.ToLower(web.Host)
	}
	if address != "" && has(address) {
		return "", nil
	}
	given, err := tokenOfServer(ctx)
	if err != nil {
		return "", err
	}
	if given.Host != address && has(given.Host) {
		return "", nil
	}
	hosts, settings, err := settingsWith(given, env)
	if err != nil {
		return "", err
	}
	if dir, err = os.MkdirTemp(in, "call-"); err != nil {
		return "", err
	}
	for name, text := range map[string]string{GhToken: given.Token, HostsFile: hosts, ghSettings: settings} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

func settingsWith(given cloud.GitToken, env []string) (hosts, settings string, err error) {
	own, err := json.Marshal(signedIn{Token: given.Token, User: AsToken})
	if err != nil {
		return "", "", err
	}
	from := ValueIn(env, GhConfig)
	if from == "" {
		from = filepath.Join(cmp.Or(ValueIn(env, "XDG_CONFIG_HOME"), filepath.Join(ValueIn(env, "HOME"), ".config")), ghProgram)
	}
	settings = plainSettings
	if text, err := os.ReadFile(filepath.Join(from, ghSettings)); err == nil {
		settings = string(text)
	}
	if text, err := os.ReadFile(filepath.Join(from, HostsFile)); err == nil {
		hosts = strings.TrimSpace(string(text)) + "\n"
	}
	if strings.HasPrefix(hosts, "{") || namesHost(hosts, given.Host) {
		hosts = ""
	}
	return hosts + fmt.Sprintf("%q: %s\n", given.Host, own), settings, nil
}

func namesHost(hosts, address string) bool {
	for line := range strings.Lines(hosts) {
		if strings.Trim(strings.TrimSuffix(strings.TrimSpace(line), ":"), `"'`) == address {
			return true
		}
	}
	return false
}

func (f *Factory) DropSignIns(spared []string) {
	for _, at := range []string{SharedMemory, os.TempDir()} {
		folders, _ := filepath.Glob(filepath.Join(at, f.ghFolders()+"*"))
		for _, dir := range folders {
			if !slices.Contains(spared, dir) {
				os.RemoveAll(dir)
			}
		}
	}
}
