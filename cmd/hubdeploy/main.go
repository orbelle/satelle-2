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
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

const usage = "usage: hubdeploy machines -image IMAGE BEFORE.json AFTER.json | hubdeploy hub -base URL -commit SHA [-wait DURATION] [-every DURATION]"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "machines":
		err = runMachines(args[1:], stdout, stderr)
	case "hub":
		err = runHub(args[1:], stdout, stderr)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if errors.Is(err, flag.ErrHelp) {
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "hubdeploy:", err)
		return 1
	}
	return 0
}

func runMachines(args []string, stdout, stderr io.Writer) error {
	fl := flag.NewFlagSet("machines", flag.ContinueOnError)
	fl.SetOutput(stderr)
	image := fl.String("image", "", "the image every machine must run after the deploy")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *image == "" || fl.NArg() != 2 {
		fmt.Fprintln(stderr, usage)
		return flag.ErrHelp
	}
	before, err := readMachines(fl.Arg(0))
	if err != nil {
		return err
	}
	after, err := readMachines(fl.Arg(1))
	if err != nil {
		return err
	}
	if diffs := CompareMachines(before, after, *image); len(diffs) > 0 {
		return fmt.Errorf("the deploy of %s left the machines unlike before it:\n  %s", *image, strings.Join(diffs, "\n  "))
	}
	for _, m := range after {
		fmt.Fprintf(stdout, "machine %s runs %s; its size, env and mounts are as before the deploy\n", m.ID, *image)
	}
	return nil
}

type Machine struct {
	ID       string        `json:"id"`
	Config   MachineConfig `json:"config"`
	ImageRef ImageRef      `json:"image_ref"`
}

type MachineConfig struct {
	Image  string          `json:"image"`
	Guest  json.RawMessage `json:"guest"`
	Env    json.RawMessage `json:"env"`
	Mounts json.RawMessage `json:"mounts"`
}

type ImageRef struct {
	Registry   string `json:"registry"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
}

func readMachines(path string) ([]Machine, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ms []Machine
	if err := json.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("%s is not a machine list (flyctl machine list --json): %w", path, err)
	}
	return ms, nil
}

func CompareMachines(before, after []Machine, image string) []string {
	var diffs []string
	if len(before) == 0 {
		diffs = append(diffs, "there was no machine before the deploy")
	}
	byID := map[string]Machine{}
	for _, m := range after {
		byID[m.ID] = m
	}
	for _, b := range before {
		a, ok := byID[b.ID]
		if !ok {
			diffs = append(diffs, fmt.Sprintf("machine %s is gone after the deploy", b.ID))
			continue
		}
		delete(byID, b.ID)
		if !runsImage(a, image) {
			diffs = append(diffs, fmt.Sprintf("machine %s runs %s, not %s", a.ID, a.Config.Image, image))
		}
		for _, f := range []struct {
			name          string
			before, after json.RawMessage
		}{
			{"size (guest)", b.Config.Guest, a.Config.Guest},
			{"env", b.Config.Env, a.Config.Env},
			{"mounts", b.Config.Mounts, a.Config.Mounts},
		} {
			if !sameJSON(f.before, f.after) {
				diffs = append(diffs, fmt.Sprintf("machine %s: %s was %s, is %s", b.ID, f.name, compact(f.before), compact(f.after)))
			}
		}
	}
	extra := make([]string, 0, len(byID))
	for id := range byID {
		extra = append(extra, id)
	}
	slices.Sort(extra)
	for _, id := range extra {
		diffs = append(diffs, fmt.Sprintf("machine %s is new after the deploy", id))
	}
	return diffs
}

func runsImage(m Machine, image string) bool {
	if m.Config.Image == image || strings.HasPrefix(m.Config.Image, image+"@") {
		return true
	}
	ref := m.ImageRef
	return ref.Tag != "" && ref.Registry+"/"+ref.Repository+":"+ref.Tag == image
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if len(a) > 0 {
		if err := json.Unmarshal(a, &x); err != nil {
			return false
		}
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &y); err != nil {
			return false
		}
	}
	return reflect.DeepEqual(x, y)
}

func compact(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "absent"
	}
	var b strings.Builder
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSpace(b.String())
}

func runHub(args []string, stdout, stderr io.Writer) error {
	fl := flag.NewFlagSet("hub", flag.ContinueOnError)
	fl.SetOutput(stderr)
	base := fl.String("base", "", "the hub's origin, for example https://v2.satelle.dev")
	commit := fl.String("commit", "", "the full commit SHA the hub must be built from")
	wait := fl.Duration("wait", 5*time.Minute, "how long to wait for the hub to serve the build")
	every := fl.Duration("every", 10*time.Second, "how often to ask the hub")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *base == "" || *commit == "" || fl.NArg() != 0 {
		fmt.Fprintln(stderr, usage)
		return flag.ErrHelp
	}
	ctx, cancel := context.WithTimeout(context.Background(), *wait)
	defer cancel()
	want := Served{Commit: *commit, Commands: hub.CommandSet}
	got, err := AwaitHub(ctx, http.DefaultClient, *base, want, *every)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s serves commit %s with command set %d, the command set of the build\n", strings.TrimRight(*base, "/"), got.Commit, got.Commands)
	return nil
}

type Served struct {
	Commit   string
	Commands int
}

func (s Served) Differences(want Served) []string {
	var diffs []string
	if s.Commands != want.Commands {
		diffs = append(diffs, fmt.Sprintf("it reports command set %d, the build at %s has command set %d", s.Commands, want.Commit, want.Commands))
	}
	if s.Commit != want.Commit {
		diffs = append(diffs, fmt.Sprintf("it serves commit %q, not %s", s.Commit, want.Commit))
	}
	return diffs
}

func AwaitHub(ctx context.Context, client *http.Client, base string, want Served, every time.Duration) (Served, error) {
	base = strings.TrimRight(base, "/")
	var last Served
	var lastErr error
	for {
		last, lastErr = askHub(ctx, client, base)
		if lastErr == nil && len(last.Differences(want)) == 0 {
			return last, nil
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return last, fmt.Errorf("the hub at %s did not answer as the build at %s: %w", base, want.Commit, lastErr)
			}
			return last, fmt.Errorf("the hub at %s does not serve the build at %s: %s", base, want.Commit, strings.Join(last.Differences(want), "; "))
		case <-time.After(every):
		}
	}
}

func askHub(ctx context.Context, client *http.Client, base string) (Served, error) {
	var info struct {
		Commit string `json:"commit"`
	}
	if err := getJSON(ctx, client, base+"/v1/info", &info); err != nil {
		return Served{}, err
	}
	var rep hub.Reply
	if err := getJSON(ctx, client, base+hub.InfoPath, &rep); err != nil {
		return Served{Commit: info.Commit}, err
	}
	return Served{Commit: info.Commit, Commands: rep.Commands}, nil
}

func getJSON(ctx context.Context, client *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	return nil
}
