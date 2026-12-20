package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/server"
)

const (
	usage          = "usage: validate-release -url ORIGIN -commit SHA -machines ID[,ID...] [-timeout DURATION] [-interval DURATION]"
	InstanceHeader = "Fly-Force-Instance-Id"
)

type target struct {
	URL      string
	Commit   string
	Machines []string
	Timeout  time.Duration
	Interval time.Duration
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, &http.Client{Timeout: 10 * time.Second}))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, client *http.Client) int {
	t, err := parse(args)
	if err != nil {
		fmt.Fprintln(stderr, "validate-release:", err)
		return 2
	}
	if err := validate(ctx, t, client, stdout); err != nil {
		fmt.Fprintln(stderr, "validate-release:", err)
		return 1
	}
	return 0
}

func parse(args []string) (target, error) {
	fs := flag.NewFlagSet("validate-release", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	url := fs.String("url", "", "the server's origin, through the Fly proxy")
	commit := fs.String("commit", "", "the commit the release deployed")
	machines := fs.String("machines", "", "the IDs of every machine of the app, comma separated")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for every machine")
	interval := fs.Duration("interval", 5*time.Second, "how long to wait between rounds")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return target{}, errors.New(usage)
	}
	t := target{URL: strings.TrimRight(strings.TrimSpace(*url), "/"), Commit: strings.TrimSpace(*commit), Timeout: *timeout, Interval: *interval}
	for _, m := range strings.Split(*machines, ",") {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(t.Machines, m) {
			t.Machines = append(t.Machines, m)
		}
	}
	switch {
	case t.URL == "" || t.Commit == "" || len(t.Machines) == 0:
		return target{}, errors.New(usage)
	case len(t.Commit) < 7:
		return target{}, fmt.Errorf("-commit %q: give at least 7 characters of the commit", t.Commit)
	case t.Timeout <= 0 || t.Interval <= 0:
		return target{}, errors.New(usage)
	}
	return t, nil
}

func validate(ctx context.Context, t target, client *http.Client, out io.Writer) error {
	deadline := time.Now().Add(t.Timeout)
	pending := slices.Clone(t.Machines)
	last := map[string]string{}
	for {
		var still []string
		for _, m := range pending {
			reason := observe(ctx, client, t, m)
			if reason == "" {
				fmt.Fprintf(out, "machine %s: /healthz 200, commit %s\n", m, t.Commit)
				continue
			}
			if last[m] != reason {
				fmt.Fprintf(out, "machine %s: waiting: %s\n", m, reason)
			}
			last[m] = reason
			still = append(still, m)
		}
		pending = still
		if len(pending) == 0 {
			fmt.Fprintf(out, "commit %s is healthy on every machine (%s)\n", t.Commit, strings.Join(t.Machines, ", "))
			return nil
		}
		if !time.Now().Add(t.Interval).Before(deadline) {
			var named []string
			for _, m := range pending {
				named = append(named, "machine "+m+": "+last[m])
			}
			return fmt.Errorf("commit %s is not healthy on every machine after %s: %s", t.Commit, t.Timeout, strings.Join(named, "; "))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(t.Interval):
		}
	}
}

func observe(ctx context.Context, client *http.Client, t target, machine string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL+server.HealthzPath, nil)
	if err != nil {
		return err.Error()
	}
	req.Header.Set(InstanceHeader, machine)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Sprintf("no answer (%v)", err)
	}
	defer resp.Body.Close()
	var h server.Healthz
	decoded := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&h) == nil
	switch {
	case !decoded && resp.StatusCode == http.StatusOK:
		return "/healthz answered 200 without naming a commit"
	case !decoded:
		return fmt.Sprintf("/healthz answered %d", resp.StatusCode)
	case h.Machine != "" && h.Machine != machine:
		return fmt.Sprintf("the answer came from machine %s", h.Machine)
	case resp.StatusCode != http.StatusOK:
		return fmt.Sprintf("/healthz answered %d, failing %s", resp.StatusCode, failing(h))
	case !sameCommit(h.Commit, t.Commit):
		return fmt.Sprintf("/healthz names commit %q, not %s", h.Commit, t.Commit)
	}
	return ""
}

func failing(h server.Healthz) string {
	if len(h.Failing) == 0 {
		return "no dependency named"
	}
	var named []string
	for _, name := range h.Failing {
		named = append(named, fmt.Sprintf("%s (%s)", name, h.Checks[name].Status))
	}
	return strings.Join(named, ", ")
}

func sameCommit(served, deployed string) bool {
	if len(served) < 7 {
		return false
	}
	return strings.HasPrefix(served, deployed) || strings.HasPrefix(deployed, served)
}
