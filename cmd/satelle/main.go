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

	"github.com/orbelle/satelle.2/factory"
	"github.com/orbelle/satelle.2/kernel"
	"github.com/orbelle/satelle.2/worker"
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
	dir := flag.String("dir", "", "local authority directory")
	server := flag.String("server", "", "remote authority URL (instead of -dir)")
	token := flag.String("token-file", "", "file containing this actor's token")
	name := flag.String("name", "local", "factory name for init or example")
	forge := flag.String("forge", "", "existing disposable forge directory for init or example")
	config := flag.String("config", "", "factory JSON configuration for init, diagnose or configure")
	auth := flag.String("authority", "", "initial principal map for init (default: disposable roles)")
	actor := flag.String("actor", "", "principal for do, configure or work")
	runner := flag.String("runner", "", "local integration and outcome adapter (absolute executable)")
	adapter := flag.String("adapter", "", "worker station adapter (absolute executable)")
	loop := flag.Bool("loop", false, "keep claiming work until interrupted")
	repo := flag.String("repo", "", "worker repository filter")
	station := flag.String("station", "", "worker station filter")
	goal := flag.String("goal", "", "offer the current actor for automatic shared delivery of this goal")
	stage := flag.String("stage", "", "destination directory for staged adoption")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, `Usage: satelle [flags] command
  example | init | diagnose | configure  Print or manage declared workflow
  do [file]                            Submit a JSON command (default stdin)
  status | report                      Read full state or concise story/goal view
  work                                 Run a single leased station (-loop for a pool)
  preview | stage | rollback           Manage an offline adoption`)
		flag.PrintDefaults()
	}
	flag.Parse()
	op := flag.Arg(0)
	if op == "" || flag.NArg() > 2 || flag.NArg() == 2 && op != "do" {
		flag.Usage()
		return errors.New("invalid arguments")
	}
	if *server != "" && (*dir != "" || *runner != "" || *auth != "" || *config != "" || *forge != "" || *stage != "") {
		return errors.New("local settings cannot be combined with -server")
	}
	if *server == "" && *token != "" {
		return errors.New("-token-file requires -server")
	}
	if *server == "" && *dir == "" && op != "example" && op != "diagnose" {
		return errors.New("specify -dir or -server")
	}
	if (op == "do" || op == "configure" || op == "work") && *actor == "" {
		return errors.New("-actor required")
	}
	if *server == "" {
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
		case "init", "example", "configure", "diagnose":
			var cfg factory.Config
			if *config != "" {
				if err := readJSON(*config, &cfg); err != nil {
					return err
				}
			} else {
				if op == "configure" || op == "diagnose" || *forge == "" {
					return errors.New("provide -config (or -forge for init/example)")
				}
				abs, err := filepath.Abs(*forge)
				if err != nil {
					return err
				}
				cfg = factory.DefaultConfig(*name, abs)
			}
			switch op {
			case "example":
				return printJSON(cfg)
			case "diagnose":
				if err := printJSON(kernel.Diagnose(*config, cfg.Flow)); err != nil {
					return err
				}
				return kernel.Validate(*config, cfg.Flow)
			case "configure":
				return (&factory.Factory{Dir: *dir}).Configure(*actor, cfg)
			default:
				principals := factory.DefaultAuthority()
				if *auth != "" {
					principals = nil // decoding into a populated map would retain default grants
					if err := readJSON(*auth, &principals); err != nil {
						return err
					}
				}
				_, err := factory.Create(*dir, cfg, principals)
				return err
			}
		}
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
		if *runner != "" {
			f.Runner = factory.ExecRunner(*runner)
		}
		a = f
	}
	switch op {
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
		os.Exit(1)
	}
}
