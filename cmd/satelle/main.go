// Command satelle is a local and pooled client of the same factory protocol.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/tui"
	"github.com/orbelle/satelle/v2/worker"
)

type authority interface {
	worker.Authority
	Snapshot() (*factory.State, error)
}

func readJSON(path string, out any) error {
	f := os.Stdin
	if path != "-" {
		var err error
		f, err = os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
	}
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("%s: expected one JSON document", path)
	}
	return nil
}

func printJSON(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }

// hubAfter reports a --hub flag given after a command, up to a "--".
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
	server := flag.String("server", "", "legacy remote authority URL (instead of -dir)")
	hubURL := flag.String("hub", "", "read a hub directly, signed in or with -token-file (status or tui)")
	token := flag.String("token-file", "", "file containing this actor's token")
	name := flag.String("name", "local", "factory name for the delivery example")
	forge := flag.String("forge", "", "existing disposable forge directory for the delivery example")
	config := flag.String("config", "", "factory JSON for commission, diagnose or configure (project default: .satelle/factory.json)")
	auth := flag.String("authority", "", "independent principal map for commission")
	actor := flag.String("actor", "", "principal for do, configure or work")
	runner := flag.String("runner", "", "local integration and outcome adapter (absolute executable)")
	adapter := flag.String("adapter", "", "worker station adapter (absolute executable)")
	loop := flag.Bool("loop", false, "keep claiming work until interrupted")
	repo := flag.String("repo", "", "worker repository filter or exact agent workflow key")
	harness := flag.String("harness", "", "agent client for install/uninstall (default: every harness the applied policy requires)")
	station := flag.String("station", "", "worker station filter")
	goal := flag.String("goal", "", "offer the current actor for automatic shared delivery of this goal")
	stage := flag.String("stage", "", "destination directory for staged adoption")
	flag.Usage = func() { usage(os.Stderr) }
	flag.Parse()
	op := flag.Arg(0)
	if op == "" { // no command: the overview, for a person or an agent
		usage(os.Stdout)
		return nil
	}
	if *hubURL != "" || op != "status" && op != "tui" && hubAfter(flag.Args()[1:]) {
		if *server != "" || op != "status" && op != "tui" {
			return errors.New("use --hub for status or tui; join a replica for writes")
		}
		*server = *hubURL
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
	if op == "hook" || op == "hook-v2" { // hook-v2 is the shim's entry: only Satelle 2 has it
		return hookCommand(flag.Args()[1:])
	}
	if op == "orchestrate" {
		return orchestrateCommand(flag.Args()[1:])
	}
	if op == "install" || op == "uninstall" {
		args := flag.Args()[1:]
		if *harness != "" { // -harness given before the command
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
	case "do":
		argsOK = len(rest) <= 1
	case "init": // init [--first-ledger]; init checks its own arguments
		argsOK = true
	case "tui":
		argsOK = parseTUI(rest, &monitor, server, actor, token)
	case "status":
		sub := flag.NewFlagSet("status", flag.ContinueOnError)
		sub.BoolVar(&statusJSON, "json", false, "print the monitor frame as JSON")
		sub.BoolVar(&statusObserve, "observe", false, "list observed checks and would-refuse classifications")
		sub.BoolVar(&statusRaw, "raw", false, "print the raw ledger state as JSON")
		sub.BoolVar(&statusAttention, "attention", false, "list what waits on an orchestrator or the owner; exit 1 while anything waits")
		subHub := sub.String("hub", "", "read a hub directly (signed-in credential, or --token-file)")
		sub.StringVar(token, "token-file", *token, "hub token file")
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			statusID, rest = rest[0], rest[1:]
		}
		argsOK = sub.Parse(rest) == nil && sub.NArg() == 0
		if argsOK && *subHub != "" { // status --hub URL reads as satelle --hub URL status
			if *server != "" && *hubURL == "" {
				return errors.New("use --hub for status or tui; join a replica for writes")
			}
			*hubURL, *server = *subHub, *subHub
		}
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
	if *server != "" && (*dir != "" || *runner != "" || *auth != "" || *config != "" || *forge != "" || *stage != "") {
		return errors.New("local settings cannot be combined with -server")
	}
	if *server == "" && *token != "" {
		return errors.New("-token-file requires -server")
	}
	if *harness != "" {
		return errors.New("-harness is only for install and uninstall")
	}
	if (op == "do" || op == "configure" || op == "work") && *actor == "" {
		return errors.New("-actor required")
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
			return errors.New("init accepts only -dir; commission the blank installation separately")
		}
		_, err := factory.Init(*dir)
		return err
	}
	if *auth != "" && op != "commission" {
		return errors.New("-authority is only valid for commission")
	}
	project, member := "", ""
	if *server == "" {
		if *dir == "" && op != "example" && !(op == "diagnose" && *config != "") {
			switch op {
			case "preview", "stage", "rollback":
				return errors.New("offline adoption requires an explicit -dir")
			}
			state, declaration, g, err := governedPaths(op)
			if err != nil {
				if op == "status" && !statusJSON && !statusRaw && !statusObserve && !statusAttention {
					return errors.Join(hostChecksWithoutLedger(os.Stdout, globals{dir: *dir}), err)
				}
				return err
			}
			*dir, project, member = state, filepath.Dir(state), g.member
			if *config == "" && (op == "commission" || op == "configure" || op == "diagnose") {
				*config = declaration
			}
		}
		switch op {
		case "preview", "stage":
			if *stage == "" {
				return errors.New("-stage required")
			}
			if op == "preview" {
				plan, err := factory.PreviewAdoption(*dir, *stage)
				if err != nil {
					return err
				}
				return printJSON(plan)
			}
			_, plan, err := factory.StageAdoption(*dir, *stage)
			if err != nil {
				return err
			}
			return printJSON(plan)
		case "rollback":
			if *stage == "" {
				return errors.New("-stage required")
			}
			return factory.RollbackAdoption(*dir, *stage)
		case "commission", "commission-example", "example", "configure", "diagnose":
			var cfg factory.Config
			if op == "example" || op == "commission-example" {
				if *forge == "" || *config != "" {
					return errors.New("the disposable delivery example requires -forge and no -config")
				}
				abs, err := filepath.Abs(*forge)
				if err != nil {
					return err
				}
				cfg = factory.DefaultConfig(*name, abs)
			} else {
				if *config == "" || *forge != "" {
					return errors.New("provide -config without -forge")
				}
				if err := readJSON(*config, &cfg); err != nil {
					return err
				}
			}
			f := &factory.Factory{Dir: *dir, Origin: localOrigin()}
			switch op {
			case "example":
				return printJSON(cfg)
			case "commission-example":
				return f.Commission(cfg, factory.DefaultAuthority())
			case "diagnose":
				diags := kernel.Diagnostics{}
				if cfg.Substrate == factory.Workflows {
					if len(cfg.Workflows) == 0 {
						return errors.New("config.Workflows: no repository workflows declared")
					}
					for repo, flow := range cfg.Workflows {
						diags = append(diags, kernel.Diagnose(fmt.Sprintf("%s.Workflows[%q]", *config, repo), flow)...)
					}
				} else {
					diags = kernel.Diagnose(*config, cfg.Flow)
				}
				if err := printJSON(diags); err != nil {
					return err
				}
				if diags.HasErrors() {
					return diags.Errors()
				}
				return nil
			case "configure":
				return f.Configure(*actor, cfg)
			default:
				if *auth == "" {
					return errors.New("commission requires an independent -authority file")
				}
				var principals kernel.Authority
				if err := readJSON(*auth, &principals); err != nil {
					return err
				}
				return f.Commission(cfg, principals)
			}
		}
	}
	var a authority
	var joined *joinedReader
	// A tui hub read without a token file signs in like status --hub; the
	// v2.1 pool server is read only with both -actor and -token-file.
	if *server != "" && (*hubURL != "" || op == "tui" && (*actor == "" || *token == "")) {
		reader, principal, err := directHub(ctx, *server, *token, *actor)
		if err != nil {
			return err
		}
		a = reader
		*actor = principal
	} else if *server != "" {
		client, err := remote(*server, *actor, *token)
		if err != nil {
			return err
		}
		a = client
	} else if op == "status" || op == "tui" || op == "report" {
		reader, err := openReader(*dir)
		if err != nil {
			return err
		}
		joined = reader
		a = reader
		if *actor == "" {
			*actor = reader.Principal
		}
	} else {
		f, err := factory.Open(*dir)
		if err != nil {
			return err
		}
		f.Origin = localOrigin()
		if *runner != "" {
			f.Runner = factory.ExecRunner(*runner)
		}
		a = f
	}
	switch op {
	case "tui":
		monitor.Answer = hubReadAnswerer
		if *server == "" {
			monitor.Answer = requestAnswerer(*dir, interactiveStdin, runAct)
		}
		return tuiCommand(ctx, a, project, member, *actor, monitor)
	case "do":
		path := flag.Arg(1)
		if path == "" {
			path = "-"
		}
		var c factory.Command
		if err := readJSON(path, &c); err != nil {
			return err
		}
		result, err := a.Do(*actor, c)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "status", "report":
		s, err := a.Snapshot()
		if err != nil {
			return err
		}
		if op == "report" {
			return printJSON(report(s))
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
		if f.Constraint != nil {
			if _, err = fmt.Println(f.Constraint.Line()); err != nil {
				return err
			}
		}
		if notice := updateNotice(true); notice != "" {
			if _, err = fmt.Println(notice); err != nil {
				return err
			}
		}
		if project != "" {
			err = printHostChecks(os.Stdout, filepath.Dir(project), *dir)
		}
		return err
	case "work":
		if *goal != "" && (*adapter != "" || *repo != "" || *station != "") {
			return errors.New("choose story work or shared goal delivery")
		}
		if *goal == "" && !filepath.IsAbs(*adapter) {
			return errors.New("provide an absolute -adapter or a -goal")
		}
		w := worker.Worker{Authority: a, Actor: *actor, Repo: *repo, Station: *station, Run: worker.Executable(*adapter)}
		for {
			var result factory.Result
			var err error
			if *goal != "" {
				result, err = a.Do(*actor, factory.Command{Op: "dispatch", ID: *goal})
			} else {
				result, err = w.Once(ctx)
			}
			if err == nil {
				if err := printJSON(result); err != nil {
					return err
				}
			} else if !*loop {
				return err
			} else {
				if !errors.Is(err, factory.ErrIdle) {
					fmt.Fprintln(os.Stderr, err)
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(2 * time.Second):
				}
			}
			if !*loop || ctx.Err() != nil {
				return nil
			}
		}
	default:
		return fmt.Errorf("unknown command or mode: %s", op)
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
		if errors.As(err, &status) { // the command printed its own report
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
