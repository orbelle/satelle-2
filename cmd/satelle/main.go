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
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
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

func run(ctx context.Context) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if filepath.Base(exe) == hookName() {
		return runHook(exe)
	}
	dir := flag.String("dir", "", "explicit authority directory (default: project .satelle/runtime)")
	server := flag.String("server", "", "remote authority URL (instead of -dir)")
	token := flag.String("token-file", "", "file containing this actor's token")
	name := flag.String("name", "local", "factory name for the delivery example")
	forge := flag.String("forge", "", "existing disposable forge directory for the delivery example")
	config := flag.String("config", "", "factory JSON for commission, diagnose or configure (project default: .satelle/factory.json)")
	auth := flag.String("authority", "", "independent principal map for commission")
	actor := flag.String("actor", "", "principal for do, hook, configure or work")
	runner := flag.String("runner", "", "local integration and outcome adapter (absolute executable)")
	adapter := flag.String("adapter", "", "worker station adapter (absolute executable)")
	loop := flag.Bool("loop", false, "keep claiming work until interrupted")
	repo := flag.String("repo", "", "worker repository filter or exact agent workflow key")
	harness := flag.String("harness", "", "agent client: claude or grok")
	checkout := flag.String("checkout", "", "agent checkout root (factory itself or sibling)")
	session := flag.String("session", "", "native agent session ID for bind-agent")
	station := flag.String("station", "", "worker station filter")
	goal := flag.String("goal", "", "offer the current actor for automatic shared delivery of this goal")
	stage := flag.String("stage", "", "destination directory for staged adoption")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, `Usage: satelle [flags] command
  init                                 Blank install: .satelle/satelle.toml and a ledger
                                       recording you as owner (or a bare -dir ledger)
  story new FILE                       Raise a story from a story file (- for stdin)
  status [--json]                      Full ledger state, or the monitor frame (--json)
  install-hook | hook                  Install local pre-action launcher or check one action
  agent-hooks | check-agent            Print or verify project hooks (-repo -checkout -harness)
  bind-agent                           Host binds a session to a lease (JSON on stdin)
  commission | diagnose | configure     Load or inspect declared substrate
  example | commission-example         Print or opt into disposable delivery example
  do [file]                            Submit a JSON command (default stdin)
  status | report                      Read full state or concise story/goal view
  work                                 Run a single leased station (-loop for a pool)
  preview | stage | rollback           Manage an offline adoption`)
		flag.PrintDefaults()
	}
	flag.Parse()
	op := flag.Arg(0)
	if op == "validate" {
		return validateCommand(flag.Args()[1:])
	}
	rest := flag.Args()
	if len(rest) > 0 {
		rest = rest[1:]
	}
	statusJSON := false
	argsOK := len(rest) == 0
	switch op {
	case "do":
		argsOK = len(rest) <= 1
	case "story":
		argsOK = len(rest) == 2 && rest[0] == "new"
	case "status":
		sub := flag.NewFlagSet("status", flag.ContinueOnError)
		sub.BoolVar(&statusJSON, "json", false, "print the monitor frame")
		argsOK = sub.Parse(rest) == nil && sub.NArg() == 0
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
	switch op {
	case "agent-hooks", "check-agent", "bind-agent":
		if *server != "" || *dir != "" || *auth != "" || *config != "" {
			return errors.New("project agent commands use the local commissioned project only")
		}
		return agentCommand(op, *harness, *checkout, *repo, *actor, *session)
	default:
		if *harness != "" || *checkout != "" || *session != "" {
			return errors.New("-harness, -checkout and -session require a project agent command")
		}
	}
	if (op == "do" || op == "configure" || op == "work" || op == "hook") && *actor == "" {
		return errors.New("-actor required")
	}
	if op == "init" {
		if flag.NFlag() == 0 {
			root, err := os.Getwd()
			if err != nil {
				return err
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
	if op == "story" && *server != "" {
		return errors.New("story new is local until the hub protocol carries it (stage 6)")
	}
	project := ""
	if *server == "" {
		if *dir == "" && op != "example" && !(op == "diagnose" && *config != "") {
			switch op {
			case "preview", "stage", "rollback":
				return errors.New("offline adoption requires an explicit -dir")
			}
			state, declaration, err := projectPaths(op)
			if err != nil {
				return err
			}
			*dir, project = state, filepath.Dir(state)
			if *config == "" && (op == "commission" || op == "configure" || op == "diagnose") {
				*config = declaration
			}
		}
		switch op {
		case "install-hook":
			if _, err := factory.Open(*dir); err != nil {
				return err
			}
			return installHook(*dir)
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
	if op == "story" {
		return storyNew(*dir, project, *actor, rest[1])
	}
	var a authority
	if *server != "" {
		client, err := remote(*server, *actor, *token)
		if err != nil {
			return err
		}
		a = client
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
	case "hook":
		return checkHook(a, *actor)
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
		if statusJSON {
			set := frame.Settings{}
			if project != "" {
				cfg, err := readSettings(project)
				if err != nil {
					return err
				}
				if cfg != nil {
					set.Factory, set.Mode = cfg.Name, cfg.Mode
				}
			}
			return printJSON(frame.Build(s, set))
		}
		return printJSON(s)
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

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "satelle:", err)
		if errors.Is(err, errAgentStopped) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
