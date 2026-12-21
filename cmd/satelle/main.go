package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/tui"
)

type ledgerReader interface {
	Snapshot() (*factory.State, error)
}

func printJSON(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }

func hubAfter(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "="); strings.HasPrefix(a, "-") && name == "hub" {
			return true
		}
	}
	return false
}

func run(ctx context.Context) error {
	dir := flag.String("dir", "", "explicit authority directory (default: project .satelle/runtime)")
	flag.StringVar(&rootFlag, "root", "", "the directory to find the factory from: its control checkout, a member checkout or a story worktree (default: the working directory)")
	hubURL := flag.String("hub", "", "read a hub directly, signed in or with -token-file (status or tui)")
	token := flag.String("token-file", "", "file containing this actor's token")
	actor := flag.String("actor", "", "principal the command runs as")
	harness := flag.String("harness", "", "agent client for install/uninstall (default: every harness the applied policy requires)")
	flag.Usage = func() { usage(os.Stderr) }
	flag.Parse()
	op := flag.Arg(0)
	if op == "" {
		usage(os.Stdout)
		return nil
	}
	if *hubURL != "" || op != "status" && op != "tui" && hubAfter(flag.Args()[1:]) {
		if op != "status" && op != "tui" {
			return errors.New("use --hub for status or tui; join a replica for writes")
		}
	}
	if op == "update" || op == "version" || op == "help" {
		_, err := kernelCommand(ctx, op, flag.Args()[1:], globals{dir: *dir, actor: *actor})
		return err
	}
	if op == "hub" || op == "sync" || op == "pull" {
		return hubCommand(ctx, op, flag.Args()[1:], globals{dir: *dir, actor: *actor})
	}
	if op == "login" || op == "logout" {
		return loginCommand(ctx, op, flag.Args()[1:], globals{dir: *dir, actor: *actor})
	}
	if op == "whoami" {
		return whoamiCommand(ctx, flag.Args()[1:], globals{dir: *dir, actor: *actor})
	}
	if op == "validate" {
		return validateCommand(flag.Args()[1:])
	}
	if op == "hook" || op == "hook-v2" {
		return hookCommand(flag.Args()[1:])
	}
	if op == "install" || op == "uninstall" {
		args := flag.Args()[1:]
		if *harness != "" {
			args = append([]string{"--harness", *harness}, args...)
		}
		return harnessCommand(op, args)
	}
	if handled, err := kernelCommand(ctx, op, flag.Args()[1:], globals{dir: *dir, actor: *actor}); handled {
		return err
	}
	rest := flag.Args()
	if len(rest) > 0 {
		rest = rest[1:]
	}
	var statusJSON, statusObserve, statusRaw, statusAttention bool
	var statusID string
	var monitor tui.Options
	argsOK := len(rest) == 0
	switch op {
	case "init":
		argsOK = true
	case "tui":
		argsOK = parseTUI(rest, &monitor, hubURL, actor, token)
	case "status":
		sub := flag.NewFlagSet("status", flag.ContinueOnError)
		sub.BoolVar(&statusJSON, "json", false, "print the monitor frame as JSON")
		sub.BoolVar(&statusObserve, "observe", false, "list observed checks and would-refuse classifications")
		sub.BoolVar(&statusRaw, "raw", false, "print the raw ledger state as JSON")
		sub.BoolVar(&statusAttention, "attention", false, "list what waits on an orchestrator or the owner; exit 1 while anything waits")
		sub.StringVar(hubURL, "hub", *hubURL, "read a hub directly (signed-in credential, or --token-file)")
		sub.StringVar(token, "token-file", *token, "hub token file")
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			statusID, rest = rest[0], rest[1:]
		}
		argsOK = sub.Parse(rest) == nil && sub.NArg() == 0
		if argsOK && statusID != "" && !statusObserve {
			return errors.New("status ID requires --observe; use status --json for the full frame")
		}
		if argsOK && statusRaw && (statusJSON || statusObserve) {
			return errors.New("status --raw cannot be combined with --json or --observe")
		}
		if argsOK && statusAttention && (statusRaw || statusObserve) {
			return errors.New("status --attention cannot be combined with --raw or --observe")
		}
	}
	if op == "" || !argsOK {
		flag.Usage()
		return errors.New("invalid arguments")
	}
	if *hubURL != "" && *dir != "" {
		return errors.New("local settings cannot be combined with --hub")
	}
	if *hubURL == "" && *token != "" {
		return errors.New("-token-file requires --hub")
	}
	if *harness != "" {
		return errors.New("-harness is only for install and uninstall")
	}
	if op == "init" {
		args := flag.Args()[1:]
		first := len(args) == 1 && (args[0] == "--first-ledger" || args[0] == "-first-ledger")
		if len(args) != 0 && (!first || flag.NFlag() != 0) {
			return errors.New("usage: satelle init [--first-ledger]")
		}
		if flag.NFlag() == 0 {
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			if first {
				return initFirstLedger(root)
			}
			return initProject(root)
		}
		if flag.NFlag() != 1 || *dir == "" {
			return errors.New("init accepts only -dir")
		}
		_, err := factory.Init(*dir)
		return err
	}
	if op != "status" && op != "tui" && op != "report" {
		return fmt.Errorf("unknown command or mode: %s", op)
	}
	project, member := "", ""
	if *hubURL == "" && *dir == "" {
		state, g, err := governedPaths()
		if err != nil {
			if op == "status" && !statusJSON && !statusRaw && !statusObserve && !statusAttention {
				return errors.Join(hostChecksWithoutLedger(os.Stdout, globals{dir: *dir}), err)
			}
			return err
		}
		*dir, project, member = state, filepath.Dir(state), g.member
	}
	var a ledgerReader
	var joined *joinedReader
	if *hubURL != "" {
		reader, principal, err := directHub(ctx, *hubURL, *token, *actor)
		if err != nil {
			return err
		}
		a = reader
		*actor = principal
	} else {
		reader, err := openReader(*dir)
		if err != nil {
			return err
		}
		joined = reader
		a = reader
		if *actor == "" {
			*actor = reader.Principal
		}
	}
	switch op {
	case "tui":
		monitor.Answer = hubReadAnswerer
		if *hubURL == "" {
			monitor.Answer = requestAnswerer(*dir, interactiveStdin, runAct)
		}
		return tuiCommand(ctx, a, project, member, *actor, monitor)
	default:
		s, err := a.Snapshot()
		if err != nil {
			return err
		}
		if op == "report" {
			return printJSON(map[string]any{"Blank": true, "Sequence": s.Sequence})
		}
		if statusObserve {
			rep, err := observeReport(ctx, joined, s, statusID)
			if err != nil {
				return err
			}
			return printObserve(rep, statusJSON)
		}
		if statusRaw {
			if note := rawNote(s); note != "" {
				fmt.Fprintln(os.Stderr, note)
			}
			return printJSON(s)
		}
		if !statusAttention {
			refreshLatest(ctx, project)
		}
		f, err := monitorFrame(s, project, "")
		if err != nil {
			return err
		}
		f.Member = member
		if joined != nil {
			joined.observe(&f)
		}
		if statusAttention {
			return printAttention(os.Stdout, frame.AttentionOf(f, time.Now()), statusJSON)
		}
		if statusJSON {
			return printJSON(f)
		}
		if _, err = fmt.Println(strings.Join(tui.RenderTo(os.Stdout, f, 80), "\n")); err != nil {
			return err
		}
		if notice := updateNotice(true); notice != "" {
			if _, err = fmt.Println(notice); err != nil {
				return err
			}
		}
		if err = printHostsBehind(os.Stdout, s); err != nil {
			return err
		}
		if project != "" {
			err = printHostChecks(os.Stdout, filepath.Dir(project), *dir)
		}
		return err
	}
}

func newerLedger() string {
	return fmt.Sprintf("this factory's ledger was written by a newer satelle than this one (%s); update it with: satelle update", Version)
}

func main() {
	factory.SQLiteRuntimes = true
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		var status exitStatus
		if errors.As(err, &status) {
			os.Exit(int(status))
		}
		if factory.IsNewerLedger(err) {
			fmt.Fprintln(os.Stderr, "satelle: refused:", newerLedger())
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "satelle:", err)
		if errors.Is(err, errAgentStopped) || errors.Is(err, errRefused) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
