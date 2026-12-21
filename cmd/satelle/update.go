package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const updateUsage = "usage: satelle update [--check | --to VERSION | --rollback]"

func runSelfTest(w io.Writer) error {
	topics := help.Topics()
	if len(topics) == 0 {
		return errors.New("self-test: no help topics are embedded")
	}
	for _, t := range topics {
		if strings.TrimSpace(t.Body) == "" {
			return fmt.Errorf("self-test: help topic %s is empty", t.Name)
		}
	}
	packs, err := fs.ReadDir(policy.Packs, "packs")
	if err != nil || len(packs) == 0 {
		return fmt.Errorf("self-test: no policy packs are embedded (%v)", err)
	}
	for _, p := range packs {
		dir, err := fs.Sub(policy.Packs, "packs/"+p.Name())
		if err != nil {
			return fmt.Errorf("self-test: pack %s: %w", p.Name(), err)
		}
		if _, err := fs.Stat(dir, "satelle.toml"); err != nil {
			continue
		}
		if _, err := policy.LoadFS(dir); err != nil {
			return fmt.Errorf("self-test: pack %s does not load: %w", p.Name(), err)
		}
	}
	bin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("self-test: %w", err)
	}
	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("self-test: %w", err)
	}
	_, err = fmt.Fprintf(w, "self-test: passed (%d help topics, %d packs, %s/%s)\n", len(topics), len(packs), runtime.GOOS, runtime.GOARCH)
	return err
}

func isRelease() bool { return Build == release.BuildRelease }

func hostPlatform() release.Platform { return release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH} }

func installedPath() (string, error) {
	bin, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(bin)
}

func updateCommand(args []string, g globals) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	check := fs.Bool("check", false, "print the installed and latest versions; exit 1 when behind; change nothing")
	to := fs.String("to", "", "install this published version (X.Y.Z)")
	rollback := fs.Bool("rollback", false, "restore the build kept as .prev beside the installed file")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errors.New(updateUsage)
	}
	modes := 0
	for _, on := range []bool{*check, *to != "", *rollback} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		return errors.New(updateUsage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	src := release.NewSource()
	if *check {
		return updateCheck(ctx, src, os.Stdout)
	}
	if marker := agentSession(); marker != "" {
		return refused(updateInAgentSession(marker, appliedUpdateGuard(g)))
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(fmt.Errorf("satelle update replaces the installed satelle for a person or the driver; SATELLE_ITEM=%s says this runs under an item's lease", os.Getenv("SATELLE_ITEM")))
	}
	if !isRelease() {
		return fmt.Errorf("this satelle (%s) is built from source, not installed from a release, so satelle update never replaces it: update the checkout and run make build, or install a release (help start)", Version)
	}
	target, err := installedPath()
	if err != nil {
		return err
	}
	if *rollback {
		if err := release.Rollback(target); err != nil {
			return fmt.Errorf("rollback failed: %w; nothing changed", err)
		}
		fmt.Printf("satelle update: restored %s from %s.prev (%s); the build it replaced (%s) is kept as %s.prev\n", target, target, runVersion(target), Version, target)
		fmt.Print(rollbackGuard(target))
		return nil
	}
	var want string
	if *to != "" {
		v, ok := release.Parse(strings.TrimPrefix(*to, "v"))
		if !ok || v.Dev {
			return fmt.Errorf("--to %q is not a published version X.Y.Z", *to)
		}
		want = v.String()
	} else {
		latest, err := src.Latest(ctx)
		if err != nil {
			return fmt.Errorf("%w; nothing changed", err)
		}
		src.Record(latest, time.Now())
		installed, _ := release.Parse(Version)
		l, _ := release.Parse(latest)
		if !installed.Less(l) {
			fmt.Printf("satelle update: %s is installed and the latest release is %s; nothing to do\n", Version, latest)
			reportServes(os.Stdout, liveServes(updateHere(g)), target, Version)
			return nil
		}
		want = latest
	}
	if want == Version {
		fmt.Printf("satelle update: %s is already installed; nothing to do\n", Version)
		reportServes(os.Stdout, liveServes(updateHere(g)), target, Version)
		return nil
	}
	if err := installRelease(ctx, src, target, want, os.Stdout); err != nil {
		return err
	}
	reportServes(os.Stdout, liveServes(updateHere(g)), target, want)
	updateHookPins(os.Stdout, updateHere(g), target, want)
	return nil
}

func updateHere(g globals) string {
	_, project, err := ledgerPaths(g.dir)
	if err != nil || project == "" {
		return ""
	}
	return filepath.Dir(project)
}

func installRelease(ctx context.Context, src release.Source, target, version string, w io.Writer) error {
	p := hostPlatform()
	dir, name := filepath.Split(target)
	staged, sum, err := src.Fetch(ctx, version, p, dir, "."+name+".new.")
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	keep := false
	defer func() {
		if !keep {
			os.Remove(staged)
		}
	}()
	fmt.Fprintf(w, "satelle update: downloaded %s of %s, verified against %s (%s)\n", release.Asset(p), release.Tag(version), release.Sums, sum)
	line, err := release.SelfTest(ctx, staged, version)
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	fmt.Fprintf(w, "satelle update: self-test passed: %s\n", line)
	guard := filepath.Join(dir, driver.GuardName)
	stagedGuard, guardSum, err := src.FetchAsset(ctx, version, release.GuardAsset(p), dir, "."+driver.GuardName+".new.")
	switch {
	case errors.Is(err, release.ErrNotListed):
		stagedGuard = ""
	case err != nil:
		return fmt.Errorf("%w; nothing changed", err)
	default:
		defer os.Remove(stagedGuard)
		fmt.Fprintf(w, "satelle update: downloaded %s of %s, verified against %s (%s)\n", release.GuardAsset(p), release.Tag(version), release.Sums, guardSum)
	}
	prev, err := release.Replace(target, staged)
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	keep = true
	fmt.Fprintf(w, "satelle update: updated %s from %s to %s\n", target, Version, version)
	if prev != "" {
		fmt.Fprintf(w, "satelle update: the previous build is kept as %s (satelle update --rollback restores it)\n", prev)
	}
	if stagedGuard == "" {
		fmt.Fprintf(w, "satelle update: %s lists no %s, so the upgrade guard beside %s is unchanged\n", release.Tag(version), release.GuardAsset(p), target)
		return nil
	}
	return installGuard(w, guard, stagedGuard)
}

func installGuard(w io.Writer, guard, staged string) error {
	if _, err := os.Lstat(guard); err != nil {
		_ = os.Remove(guard + driver.PrevSuffix)
	}
	prev, err := release.Replace(guard, staged)
	if err != nil {
		return fmt.Errorf("the new satelle is installed, but its upgrade guard is not: %w; satelle service install warns that rollback is best effort until it is", err)
	}
	fmt.Fprintf(w, "satelle update: installed the upgrade guard %s\n", guard)
	if prev != "" {
		fmt.Fprintf(w, "satelle update: the previous guard is kept as %s, with the previous build\n", prev)
	}
	return nil
}

func rollbackGuard(target string) string {
	guard := filepath.Join(filepath.Dir(target), driver.GuardName)
	if _, err := os.Stat(guard + driver.PrevSuffix); err != nil {
		return ""
	}
	if err := release.Rollback(guard); err != nil {
		return fmt.Sprintf("satelle update: the upgrade guard was not restored: %v\n", err)
	}
	return fmt.Sprintf("satelle update: restored %s from %s%s with the build\n", guard, guard, driver.PrevSuffix)
}

func runVersion(path string) string {
	line, err := release.SelfTestLine(path)
	if err != nil {
		return "it printed no version"
	}
	return line
}

func updateCheck(ctx context.Context, src release.Source, w io.Writer) error {
	latest, err := src.Latest(ctx)
	if err != nil {
		return err
	}
	src.Record(latest, time.Now())
	installed, ok := release.Parse(Version)
	l, _ := release.Parse(latest)
	kind := ""
	if !isRelease() {
		kind = " (built from source; satelle update replaces only a release build)"
	}
	fmt.Fprintf(w, "installed %s%s\nlatest    %s\n", Version, kind, latest)
	if !ok {
		fmt.Fprintf(w, "the installed version %q cannot be compared\n", Version)
		return exitStatus(1)
	}
	behind := release.Behind(installed, l)
	if behind == 0 {
		fmt.Fprintln(w, "current: no newer release")
		return nil
	}
	fmt.Fprintf(w, "behind by %d %s: satelle update\n", behind, plural(behind, "version", "versions"))
	return exitStatus(1)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func updateNotice(network bool) string {
	if !isRelease() {
		return ""
	}
	installed, ok := release.Parse(Version)
	if !ok {
		return ""
	}
	c := release.NewSource().Cached(context.Background(), network, time.Now())
	l, ok := release.Parse(c.Latest)
	if !ok {
		return ""
	}
	behind := release.Behind(installed, l)
	if behind == 0 {
		return ""
	}
	return fmt.Sprintf("Update: satelle %s is installed, %s is the latest release (%d %s behind); update with: satelle update", Version, c.Latest, behind, plural(behind, "version", "versions"))
}

func driverUpdate(ctx context.Context, bin string) (string, string, error) {
	src := release.NewSource()
	lookup, cancel := context.WithTimeout(ctx, 30*time.Second)
	latest, err := src.Latest(lookup)
	cancel()
	if err != nil {
		return Version, "", err
	}
	src.Record(latest, time.Now())
	installed, _ := release.Parse(Version)
	l, _ := release.Parse(latest)
	if !installed.Less(l) {
		return Version, "", nil
	}
	target, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return Version, "", err
	}
	fetch, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var log strings.Builder
	if err := installRelease(fetch, src, target, latest, &log); err != nil {
		fmt.Print(log.String())
		return Version, latest, fmt.Errorf("updating to %s: %w", latest, err)
	}
	fmt.Print(log.String())
	return Version, latest, nil
}

func appliedUpdateGuard(g globals) *kernel.PublishGuard {
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return nil
	}
	reader, err := openReader(dir)
	if err != nil {
		return nil
	}
	s, err := reader.Snapshot()
	if err != nil {
		return nil
	}
	pol := appliedProcess(s, project)
	if pol == nil {
		return nil
	}
	if guard, ok := pol.UpdateGuard(); ok {
		return &guard
	}
	return nil
}

func updateInAgentSession(marker string, guard *kernel.PublishGuard) error {
	if guard == nil {
		return fmt.Errorf("satelle update in an agent session (%s is set) replaces the installed satelle, which is the work of a person or the driver, never an agent's (satelle update --check only reads)", marker)
	}
	return fmt.Errorf("satelle update in an agent session (%s is set): %s; instead %s (satelle update --check only reads)", marker, guard.Reason(), guard.Instead())
}
