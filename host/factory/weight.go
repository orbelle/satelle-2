package factory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	rootSlice = "-.slice"
	lowWeight = "10"
	gives     = "Slice=" + rootSlice + "\nCPUWeight=" + lowWeight + "\nIOWeight=" + lowWeight + "\n"
	even      = "CPUWeight=100\nIOWeight=100\n"
	scopes    = "satelle-serve-"
	ofScope   = ".scope"
	delegates = "/etc/systemd/system/user@.service.d"

	GiveWayOn  = "on"
	GiveWayOff = "off"
)

var CgroupDir = "/sys/fs/cgroup"

func (Systemd) weigh(text, was, way string) (string, error) {
	if way == GiveWayOff || way == "" && strings.Contains(was, even) {
		return strings.Replace(text, gives, even, 1), nil
	}
	return text, nil
}

func (Launchd) weigh(text, _, way string) (string, error) {
	if way != "" {
		return "", errors.New("--give-way is for Linux only: nothing is changed")
	}
	return text, nil
}

func givesNoWay(ctx context.Context) (bool, error) {
	path, _, err := Systemd{}.Define(ctx, "")
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return strings.Contains(string(data), even), err
}

func weighed() (bool, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	return slices.ContainsFunc(strings.Split(strings.TrimSpace(string(data)), "/"), func(name string) bool {
		return name == unit || strings.HasPrefix(name, scopes) && strings.HasSuffix(name, ofScope)
	}), err
}

func GiveWay(ctx context.Context) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, Answering)
	defer cancel()
	if is, err := weighed(); is || err != nil {
		return err
	}
	if off, err := givesNoWay(ctx); off || err != nil {
		return err
	}
	if _, err := asksForScope(ctx, scopes, rootSlice, "CPUWeight", "t", lowWeight, "IOWeight", "t", lowWeight); err != nil {
		return err
	}
	for ; ctx.Err() == nil; Wait(ctx, Every) {
		if is, err := weighed(); is || err != nil {
			return err
		}
	}
	return fmt.Errorf("systemd did not move this process: %w", ctx.Err())
}

func asksForScope(ctx context.Context, begins, slice string, more ...string) (name string, err error) {
	pid := strconv.Itoa(os.Getpid())
	name = begins + pid + ofScope
	args := []string{"--user", "call", "--", "org.freedesktop.systemd1", "/org/freedesktop/systemd1",
		"org.freedesktop.systemd1.Manager", "StartTransientUnit", "ssa(sv)a(sa(sv))", name, "fail", strconv.Itoa(3 + len(more)/3), "Slice", "s", slice}
	_, err = ofSystem(ctx, "busctl", append(append(args, more...), "CollectMode", "s", "inactive-or-failed", "PIDs", "au", "1", pid, "0")...)
	return name, err
}

func (d *Examination) weight(ctx context.Context) {
	n := Finding{What: "weight", Works: true}
	off, err := givesNoWay(ctx)
	switch {
	case err != nil:
		n.Note = "whether what a serve starts gives way is not known: " + err.Error()
	case off:
		n.Note = "what a serve starts does not give way to your other programs; satelle service install --give-way on changes that"
	default:
		n.Note = lacksWeight(ctx)
	}
	n.Note = Veil(n.Note)
	d.Findings = append(d.Findings, n)
}

func lacksWeight(ctx context.Context) string {
	group, err := Systemd{}.run(ctx, "show", "--property=ControlGroup", "--value")
	var data []byte
	if err == nil {
		data, err = os.ReadFile(filepath.Join(CgroupDir, group, "cgroup.controllers"))
	}
	if err != nil {
		return "whether your services may set a weight for the processor and the disk is not known: " + err.Error()
	}
	may := strings.Fields(string(data))
	var lacks []string
	for _, c := range []struct{ name, of string }{{"cpu", "the processor"}, {"io", "the disk"}} {
		if !slices.Contains(may, c.name) {
			lacks, may = append(lacks, c.of), append(may, c.name)
		}
	}
	if len(lacks) == 0 {
		return ""
	}
	return fmt.Sprintf("your services may not set a weight for %s, so what a serve starts does not give way there; an administrator allows it, and then starts the machine again: "+
		`sudo mkdir -p %s && printf '[Service]\nDelegate=%s\n' | sudo tee %s/satelle.conf && sudo systemctl daemon-reload`,
		strings.Join(lacks, " and "), delegates, strings.Join(may, " "), delegates)
}
