package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

// Project registration is a host integration, not part of init or the kernel.
// Only simple labels are interpolated in the command. Absolute host paths and
// the identity/lease are never written to shared project settings.
var label = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

type agentProject struct {
	Harness, Repo, Checkout string
}

func (p agentProject) registration(dir string) (string, map[string]any, error) {
	var file string
	switch p.Harness {
	case "grok":
		file = ".grok/hooks/satelle.json"
	case "claude":
		file = ".claude/settings.json"
	default:
		return "", nil, errors.New("use -harness grok or claude")
	}
	if !label.MatchString(p.Repo) {
		return "", nil, errors.New("use a simple -repo workflow key")
	}
	factoryRoot := filepath.Dir(filepath.Dir(dir))
	prefix := ""
	if factoryRoot != p.Checkout {
		if filepath.Dir(factoryRoot) != filepath.Dir(p.Checkout) || !label.MatchString(filepath.Base(factoryRoot)) {
			return "", nil, errors.New("use the factory checkout or a sibling of a simply named factory")
		}
		prefix = "../" + filepath.Base(factoryRoot) + "/"
	}
	hooks := map[string]any{}
	for _, phase := range []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "Stop"} {
		command := fmt.Sprintf(`"$CLAUDE_PROJECT_DIR"/%s.satelle/runtime/pre-action agent %s %s %s || exit 2`,
			prefix, p.Harness, p.Repo, phase)
		handler := map[string]any{"type": "command", "command": command}
		if phase == "PreToolUse" || phase == "UserPromptSubmit" {
			if p.Harness == "grok" {
				handler["failClosed"] = true
			} else {
				handler["onFailure"] = "block"
			}
		}
		hooks[phase] = []any{map[string]any{"hooks": []any{handler}}}
	}
	return filepath.Join(p.Checkout, file), hooks, nil
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return string(h.Sum(nil)), nil
}

// An old launcher can still answer the legacy JSON hook protocol. Require
// the exact installed build before treating its native adapter as available.
func verifyAgent(dir, settings string, hooks map[string]any) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	checkpoint := filepath.Join(dir, hookName())
	if info, err := os.Lstat(checkpoint); err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("missing or non-executable checkpoint %s; use install-hook", checkpoint)
	}
	current, err := fileHash(exe)
	if err != nil {
		return err
	}
	if installed, err := fileHash(checkpoint); err != nil || installed != current {
		return fmt.Errorf("%s must match this CLI build; review the installed checkpoint", checkpoint)
	}
	if physical, err := filepath.EvalSymlinks(settings); err != nil || physical != settings {
		return fmt.Errorf("missing or linked project registration: %s", settings)
	}
	var cfg map[string]any
	if err := readJSON(settings, &cfg); err != nil {
		return err
	}
	if !reflect.DeepEqual(cfg["hooks"], hooks) || cfg["disableAllHooks"] == true {
		return fmt.Errorf("%s: disabled or mismatched project hooks; compare agent-hooks output", settings)
	}
	return nil
}

func agentCommand(op, harness, checkout, repo, actor, session string) error {
	if checkout == "" || op != "bind-agent" && (actor != "" || session != "") {
		return errors.New("provide -checkout; -actor and -session are only for bind-agent")
	}
	dir, _, err := projectPaths(op)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(checkout)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	physical, linkErr := filepath.EvalSymlinks(root)
	if err != nil || !info.IsDir() || linkErr != nil || root != physical {
		return errors.New("-checkout must be a real directory without links")
	}
	project := agentProject{harness, repo, root}
	file, hooks, err := project.registration(dir)
	if err != nil {
		return err
	}
	f := &factory.Factory{Dir: dir}
	state, err := f.Snapshot()
	if err != nil {
		return err
	}
	flow, ok := state.Config.Workflows[repo]
	if !ok {
		return fmt.Errorf("no commissioned project workflow for %q", repo)
	}
	ready := func(tools []string) bool {
		return slices.Contains(tools, "session") && slices.ContainsFunc(tools, func(tool string) bool {
			op, target, _ := strings.Cut(tool, ":")
			return (op == "read" || op == "write") && filepath.IsLocal(target) && target != "." && filepath.ToSlash(filepath.Clean(target)) == target
		})
	}
	available := false
	for _, station := range flow.Stations {
		if station.Next != "" && ready(station.Tools) {
			available = true
			break
		}
	}
	if !available {
		return fmt.Errorf("workflow %q needs session and read:path or write:path at an agent station", repo)
	}
	if op == "agent-hooks" {
		return printJSON(map[string]any{"hooks": hooks})
	}
	if err := verifyAgent(dir, file, hooks); err != nil {
		return err
	}
	if op == "check-agent" {
		return printJSON(map[string]string{"Registration": file, "ClientLoaded": "unverified"})
	}
	var input struct {
		ID, Station string
		Epoch       uint64
	}
	if err := readJSON("-", &input); err != nil {
		return err
	}
	b := binding{project, actor, session, input.ID, input.Station, input.Epoch}
	if actor == "" || !label.MatchString(session) || input.ID == "" || input.Station == "" || input.Epoch == 0 {
		return errors.New("bind-agent needs -actor, -session and lease ID, Station, Epoch")
	}
	if !ready(flow.Stations[input.Station].Tools) {
		return fmt.Errorf("station %q does not declare individual agent file tools", input.Station)
	}
	if err := b.check(dir, "session"); err != nil {
		return err
	}
	out, err := os.OpenFile(b.path(dir), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("bind a fresh native session: %w", err)
	}
	return errors.Join(json.NewEncoder(out).Encode(b), out.Close())
}

type binding struct {
	agentProject
	Actor, Session, ID, Station string
	Epoch                       uint64
}

func (b binding) path(dir string) string {
	return filepath.Join(dir, fmt.Sprintf("agent-%x.json", sha256.Sum256([]byte(b.Harness+"\x00"+b.Session))))
}

func (b binding) check(dir, tool string) error {
	f := &factory.Factory{Dir: dir}
	result, err := f.Do(b.Actor, factory.Command{
		Op: "hook", ID: b.ID, Repo: b.Repo, Station: b.Station, Epoch: b.Epoch, Tool: tool,
	})
	if err != nil {
		return err
	}
	if result.ID != b.ID || result.Message != "allowed" {
		return errors.New("no explicit agent permission")
	}
	return nil
}
