package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const oldTag = "v2.3.3"

var (
	oldImage   = flyRegistry + "/" + flyApp + "@" + digest([]byte("the image before"))
	flyChanges = []string{"skopeo copy", "flyctl deploy", "flyctl machine "}
)

func newSwap(t *testing.T) *stage {
	t.Helper()
	s := newStage(t)
	s.published()
	s.world.Fly = &standInFly{
		App:     flyApp,
		Address: flyAddress,
		Org:     "somebody",
		Settings: map[string]any{
			"env":    map[string]any{"OWNER": privateValue},
			"deploy": map[string]any{"strategy": "rolling"},
			"vm":     []any{map[string]any{"cpu_kind": "shared", "cpus": 4, "memory": "1gb"}},
		},
		Machines: []map[string]any{flyMachine("m1", "started", oldImage), flyMachine("m2", "stopped", oldImage)},
		Health:   map[string]standInHealth{digest([]byte("the image before")): {strings.TrimPrefix(oldTag, "v"), strings.Repeat("cd34", 10), true}},
	}
	for _, kind := range []string{"server", "hub"} {
		s.world.Fly.Health[digest([]byte("the manifest of "+kind))] = standInHealth{strings.TrimPrefix(s.tag, "v"), s.world.Commit, true}
	}
	return s
}

func (s *stage) swap(env []string, args ...string) (string, error) {
	s.t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join("..", "..", "scripts", "release", "swap.sh")}, args...)...)
	return s.runSwap(cmd, append([]string{
		"GH_REPO=orbelle/satelle-2", "GH_TOKEN=" + registryToken, "RELEASE_WAIT=0", "RELEASE_ATTEMPTS=2", "GITHUB_REF=refs/heads/main",
		"FLY_API_TOKEN=" + flyToken, "FLY_APP=" + flyApp, "FLY_ORG=somebody", "PUBLIC_ADDRESS=" + flyAddress}, env...))
}

func (s *stage) runSwap(cmd *exec.Cmd, env []string) (string, error) {
	s.t.Helper()
	s.world.save(s.dir)
	cmd.Env = append(append(os.Environ(), standInState+"="+s.dir, "PATH="+filepath.Join(s.dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH")), env...)
	out, err := s.finish(cmd)
	for _, hidden := range []string{flyToken, privateValue} {
		if strings.Contains(out, hidden) || len(s.calls(hidden)) != 0 {
			s.t.Errorf("%q is shown:\n%s", hidden, out)
		}
	}
	return out, err
}

func (s *stage) onMachines() string {
	var all []string
	for _, m := range s.world.Fly.Machines {
		image := m["config"].(map[string]any)["image"].(string)
		all = append(all, fmt.Sprint(m["id"], " ", m["state"], " ", s.world.Fly.Health[image[strings.Index(image, "@")+1:]].Version))
	}
	return strings.Join(all, ", ")
}

func (s *stage) steps() []string {
	var found []string
	for _, call := range s.calls(append(flyChanges, "curl")...) {
		words := strings.Fields(call)
		switch {
		case words[0] == "skopeo":
			found = nil
		case words[0] == "curl":
			found = append(found, "ask "+after(words, "Fly-Force-Instance-Id:"))
		case words[1] == "deploy":
			found = append(found, "deploy "+after(words, "--only-machines"))
		default:
			found = append(found, words[2]+" "+words[3])
		}
	}
	return found
}

func TestASwapThatIsRefusedChangesNothingAtFly(t *testing.T) {
	other := strings.Repeat("0", 40)
	older := func(version string) func(*stage) {
		return func(s *stage) {
			h := s.world.Fly.Health[digest([]byte("the image before"))]
			h.Version = version
			s.world.Fly.Health[digest([]byte("the image before"))] = h
		}
	}
	none := func(*stage) {}
	for name, c := range map[string]struct {
		change func(*stage)
		env    string
		args   []string
		want   string
	}{
		"no release":               {none, "", []string{"v9.9.9"}, "v9.9.9 is no release"},
		"no tag of a release":      {none, "", []string{"latest"}, "is not vX.Y.Z"},
		"a draft":                  {func(s *stage) { s.world.Releases[s.tag].Draft = true }, "", nil, "v2.3.4 is not published"},
		"the tag is elsewhere":     {func(s *stage) { s.world.Tags[s.tag] = other }, "", nil, "the tag v2.3.4 is at " + other},
		"the archive was changed":  {changedArchive, "", nil, "its sha256 is " + strings.TrimPrefix(digest([]byte("changed")), "sha256:")},
		"older than the live one":  {older("2.3.10"), "", nil, "runs v2.3.10, which is newer"},
		"the live one is unknown":  {older("dev"), "", nil, "v2.3.4 may be older"},
		"the way back is another":  {older("2.3.10"), "", []string{"v2.3.4", oldTag}, "the way back names 'v2.3.3', not v2.3.4"},
		"a pull request":           {none, "GITHUB_REF=refs/pull/1/merge", nil, "not from 'refs/pull/1/merge'"},
		"another branch":           {none, "GITHUB_REF=refs/heads/other", nil, "not from 'refs/heads/other'"},
		"a tag":                    {none, "GITHUB_REF=refs/tags/v2.3.4", nil, "not from 'refs/tags/v2.3.4'"},
		"no token":                 {none, "FLY_API_TOKEN=", nil, "it gives no FLY_API_TOKEN"},
		"another organisation":     {func(s *stage) { s.world.Fly.Org = "another" }, "", nil, "not in the organisation"},
		"no machine":               {func(s *stage) { s.world.Fly.Machines = []map[string]any{} }, "", nil, "it has no machine"},
		"another size":             {func(s *stage) { s.world.Fly.Settings["vm"].([]any)[0].(map[string]any)["cpus"] = 2 }, "", nil, "the size in its last release"},
		"a size with a name":       {func(s *stage) { s.world.Fly.Settings["vm"] = []any{map[string]any{"size": "shared-cpu-4x"}} }, "", nil, "the size in its last release"},
		"it would make a machine":  {func(s *stage) { s.world.Fly.machine("m2")["host_status"] = "unreachable" }, "", nil, "does not answer: m2"},
		"all machines at one time": {func(s *stage) { s.world.Fly.Settings["deploy"] = map[string]any{"strategy": "immediate"} }, "", nil, "is not rolling"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSwap(t)
			c.change(s)
			args := c.args
			if args == nil {
				args = []string{s.tag}
			}
			var env []string
			if c.env != "" {
				env = []string{c.env}
			}
			out, err := s.swap(env, append([]string{"server"}, args...)...)
			mustFail(t, name, out, err, "refused", c.want)
			if done := s.calls(flyChanges...); len(done) != 0 {
				t.Errorf("a refused swap did %q", done)
			}
		})
	}
}

func changedArchive(s *stage) {
	if err := os.WriteFile(filepath.Join(s.dir, "files", "satelle-2-server-"+s.world.Commit+".oci.tar"), []byte("changed"), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func TestASwapGivesOneMachineAfterTheOtherTheImageAndEachIsAReleaseOfFly(t *testing.T) {
	for _, kind := range []string{"server", "hub"} {
		t.Run(kind, func(t *testing.T) {
			s := newSwap(t)
			before := s.world.Fly.Health[digest([]byte("the image before"))]
			args := []string{kind, s.tag}
			if kind == "hub" {
				before.Version = "2.3.10"
				s.world.Fly.Health[digest([]byte("the image before"))] = before
				args = append(args, s.tag)
			}
			out, err := s.swap(nil, args...)
			must(t, kind, out, err, "goes from v"+before.Version+" to v2.3.4", flyApp+" runs v2.3.4 at "+s.world.Commit)
			if got, want := s.steps(), []string{"deploy m2", "start m2", "ask m2", "deploy m1", "ask m1", "stop m2"}; !slices.Equal(got, want) {
				t.Errorf("the swap did %q, not %q", got, want)
			}
			if got := s.onMachines(); got != "m1 started 2.3.4, m2 stopped 2.3.4" {
				t.Errorf("the machines are %s", got)
			}
			image := flyRegistry + "/" + flyApp + "@" + digest([]byte("the manifest of "+kind))
			if got := s.world.Fly.Releases; !slices.Equal(got, []string{image, image}) {
				t.Errorf("the releases at Fly are %q", got)
			}
		})
	}
}

func TestTheNextMachineIsLeftAloneWhenTheOneBeforeIsNotWell(t *testing.T) {
	for name, sick := range map[string]standInHealth{
		"another commit": {"2.3.4", strings.Repeat("0", 40), true},
		"no database":    {"2.3.4", strings.Repeat("ab12", 10), false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSwap(t)
			image := digest([]byte("the manifest of server"))
			well := s.world.Fly.Health[image]
			s.world.Fly.Health[image] = sick
			out, err := s.swap(nil, "server", s.tag)
			mustFail(t, name, out, err, "asking machine m2 of "+flyApp+" failed", "names machine m2, commit "+sick.Commit)
			if got := s.onMachines(); got != "m1 started 2.3.3, m2 started 2.3.4" {
				t.Errorf("the machines are %s", got)
			}
			s.world.Fly.Health[image] = well
			s.forget()
			out, err = s.swap(nil, "server", s.tag)
			must(t, "run again", out, err)
			if got := s.steps(); !slices.Contains(got, "deploy m1") || slices.Contains(got, "deploy m2") {
				t.Errorf("the second run did %q", got)
			}
			if got := s.onMachines(); got != "m1 started 2.3.4, m2 started 2.3.4" {
				t.Errorf("the machines are %s after the second run", got)
			}
		})
	}
}

func TestASwapThatChangesMoreThanTheImageFailsAndNamesItWithoutItsValue(t *testing.T) {
	for change, want := range map[string]string{
		"a machine is new":       "machine m3 is new",
		"a machine is gone":      "machine m1 is gone",
		"the size":               "machine m2: config.guest.cpus",
		"the region":             "machine m2: region",
		"a setting of a machine": "machine m2: config.env.OWNER",
		"a setting of the app":   "settings: env.OWNER",
	} {
		t.Run(change, func(t *testing.T) {
			s := newSwap(t)
			s.world.Fly.Changes = change
			out, err := s.swap(nil, "server", s.tag)
			mustFail(t, change, out, err, "more than the image differs: "+want)
			if strings.Contains(out, "bob@satelle.example") || strings.Contains(out, "private-region") {
				t.Errorf("the value is shown:\n%s", out)
			}
			if done := s.calls("flyctl deploy"); len(done) != 1 {
				t.Errorf("the next machine was not left alone: %q", done)
			}
		})
	}
}

func TestAFailureOfFlyctlShowsNeitherTheTokenNorASetting(t *testing.T) {
	for _, call := range []string{"status", "machines list", "config show", "deploy", "machine start", "machine stop"} {
		t.Run(call, func(t *testing.T) {
			s := newSwap(t)
			s.world.Fly.Leaks = call
			out, err := s.swap(nil, "server", s.tag)
			mustFail(t, call, out, err, "flyctl "+call, "it ended with 1")
		})
	}
}

func TestASwapOfTheReleaseThatIsLiveChangesNothingAndSaysSo(t *testing.T) {
	s := newSwap(t)
	out, err := s.swap(nil, "server", s.tag)
	must(t, "the first", out, err)
	s.forget()
	out, err = s.swap(nil, "server", s.tag)
	must(t, "the second", out, err, flyApp+" already runs v2.3.4 at "+s.world.Commit+": nothing was changed")
	if done := s.calls(flyChanges...); len(done) != 0 {
		t.Errorf("the second swap did %q", done)
	}
}
