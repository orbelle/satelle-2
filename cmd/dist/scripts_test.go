package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var changes = []string{"release create", "release upload", "release edit", "workflow run", "docker push", "flyctl deploy", "machine start"}

func must(t *testing.T, ac, out string, err error, wants ...string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v\n%s", ac, err, out)
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("%s: the output lacks %q:\n%s", ac, want, out)
		}
	}
}

func mustFail(t *testing.T, ac, out string, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: the script passed:\n%s", ac, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, want := range wants {
		if !strings.Contains(lines[len(lines)-1], want) {
			t.Errorf("%s: the last line lacks %q:\n%s", ac, want, out)
		}
	}
}

func TestAC3PublishShowsTheReleaseAndItsTagOnlyWithEveryFile(t *testing.T) {
	s := newStage(t)
	s.world.Tags["v2.3.40"] = "another"
	out, err := s.run("publish")
	must(t, "AC3", out, err, "published v2.3.4 at "+s.world.Commit)
	r := s.world.Releases[s.tag]
	if r == nil || r.Draft || !r.Latest || s.world.Tags[s.tag] != s.world.Commit {
		t.Fatalf("AC3: the release is %+v, the tags %v", r, s.world.Tags)
	}
	built, err := os.ReadDir(s.build)
	if err != nil || len(built) != 10 || len(r.Assets) != len(built) {
		t.Fatalf("AC3: %d files were built, %d published (%v)", len(built), len(r.Assets), err)
	}
	for _, f := range built {
		data, err := os.ReadFile(filepath.Join(s.build, f.Name()))
		if err != nil || r.Assets[f.Name()] != digest(data) {
			t.Errorf("AC3: %s is published as %q (%v)", f.Name(), r.Assets[f.Name()], err)
		}
	}
	done := s.calls(changes...)
	if !strings.Contains(done[0], "--draft") || !strings.Contains(done[len(done)-1], "release edit v2.3.4 --draft=false --latest") ||
		!strings.Contains(done[len(done)-2], "workflow run worker.yml") || len(done) != 13 {
		t.Errorf("AC3: the release was made by\n%s", strings.Join(done, "\n"))
	}

	s.forget()
	out, err = s.run("publish")
	must(t, "AC3 again", out, err)
	if again := s.calls(changes...); len(again) != 0 {
		t.Errorf("AC3: a second run changed the release: %q", again)
	}
	delete(s.world.Releases[s.tag].Assets, "install.sh")
	out, err = s.run("publish")
	must(t, "AC3 a file is missing", out, err)
	if again := s.calls(changes...); len(again) != 1 || !strings.Contains(again[0], "install.sh") {
		t.Errorf("AC3: finishing the release ran %q", again)
	}
}

func TestAC3PublishRefusesAnotherCommitAndAFileThatDoesNotMatch(t *testing.T) {
	other := strings.Repeat("0", 40)
	for name, c := range map[string]struct {
		change func(*stage)
		want   string
	}{
		"the tag is elsewhere":       {func(s *stage) { s.world.Tags[s.tag] = other }, "the tag is at " + other},
		"a draft is elsewhere":       {func(s *stage) { s.world.Releases[s.tag] = &standInRelease{Draft: true, Target: other} }, "a draft of it is at " + other},
		"a program was changed":      {func(s *stage) { s.write("install.sh", "changed") }, "install.sh: FAILED"},
		"an image was changed":       {func(s *stage) { s.write("satelle-2-hub-"+s.world.Commit+".oci.tar", "changed") }, ".oci.tar: FAILED"},
		"another build is there":     {func(s *stage) { s.write("release.json", `{"commit":"`+other+`"}`) }, "is not the build of"},
		"a published file is not it": {func(s *stage) { s.published(); s.world.Releases[s.tag].Assets["install.sh"] = "sha256:0" }, "install.sh is published as sha256:0"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStage(t)
			c.change(s)
			s.forget()
			out, err := s.run("publish")
			mustFail(t, "AC3", out, err, "refused", c.want)
			if done := s.calls(changes...); len(done) != 0 {
				t.Errorf("AC3: a refused run changed %q", done)
			}
		})
	}
}

func (s *stage) published() {
	s.t.Helper()
	out, err := s.run("publish")
	must(s.t, "publish", out, err)
	s.forget()
}

func TestAC4AnUploadIsTriedAgainAndPublishingAloneCanBeRunAgain(t *testing.T) {
	s := newStage(t)
	s.world.Fail["release upload v2.3.4 "+s.build+"/satelle-linux-arm64"] = 2
	out, err := s.run("publish")
	must(t, "AC4 two failures", out, err, "is tried again: HTTP 502")

	s = newStage(t)
	s.world.Fail["satelle-2-hub-"] = 3
	out, err = s.run("publish")
	mustFail(t, "AC4 three failures", out, err, "uploading satelle-2-hub-"+s.world.Commit+".oci.tar", "HTTP 502: the network failed")
	if r := s.world.Releases[s.tag]; !r.Draft || len(s.world.Tags) != 0 {
		t.Errorf("AC4: a release that lacks a file is seen: %+v %v", r, s.world.Tags)
	}
	if built, err := os.ReadDir(s.build); err != nil || len(built) != 10 {
		t.Errorf("AC4: %d built files are kept (%v)", len(built), err)
	}
	s.forget()
	out, err = s.run("publish")
	must(t, "AC4 run again", out, err)
	if done := s.calls("release upload", "release create"); len(done) != 4 || s.world.Tags[s.tag] != s.world.Commit {
		t.Errorf("AC4: the second run did %q", done)
	}
}

func (s *stage) worker() (sum, manifest string) {
	s.t.Helper()
	var record struct {
		Images []struct{ Kind, SHA256, Digest string }
	}
	if err := json.Unmarshal(readBytes(s.t, filepath.Join(s.build, "release.json")), &record); err != nil {
		s.t.Fatal(err)
	}
	image := record.Images[2]
	if image.Kind != "worker" {
		s.t.Fatalf("the last image is of %s", image.Kind)
	}
	return image.SHA256, image.Digest
}

func TestAReleaseWhoseImageDidNotReachTheRegistryStaysADraftAndIsFinishedByRunningPublishAgain(t *testing.T) {
	t.Setenv("RELEASE_IMAGE_SECONDS", "0")
	unseen := func(t *testing.T, s *stage) {
		t.Helper()
		if r := s.world.Releases[s.tag]; r == nil || !r.Draft || len(s.world.Tags) != 0 || len(s.calls("release edit")) != 0 {
			t.Errorf("a release whose image is not in the registry is seen: %+v %v", r, s.world.Tags)
		}
	}
	finished := func(t *testing.T, s *stage, runs int) {
		t.Helper()
		s.forget()
		out, err := s.run("publish")
		must(t, "run again", out, err, "published v2.3.4")
		if s.world.Releases[s.tag].Draft || s.world.Tags[s.tag] != s.world.Commit {
			t.Errorf("the release is not seen: %+v %v", s.world.Releases[s.tag], s.world.Tags)
		}
		if again := s.calls("release upload", "release create"); len(again) != 0 {
			t.Errorf("a second run did again %q", again)
		}
		if began := s.calls("workflow run"); len(began) != runs {
			t.Errorf("a second run started %q, not %d runs", began, runs)
		}
	}
	for name, c := range map[string]struct {
		end   string
		wants []string
		runs  int
	}{
		"no run begins":            {"never begins", []string{"waiting for the run of worker.yml failed", "none began for v2.3.4"}, 1},
		"the run is still at work": {"success", []string{"waiting for the run of worker.yml failed", "it is in_progress", "https://github.example/pushes/1"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStage(t)
			s.world.Ends = []string{c.end}
			out, err := s.run("publish")
			mustFail(t, name, out, err, c.wants...)
			unseen(t, s)
			if c.runs == 1 {
				t.Setenv("RELEASE_IMAGE_SECONDS", "1")
			}
			finished(t, s, c.runs)
		})
	}
	t.Setenv("RELEASE_IMAGE_SECONDS", "1")
	t.Run("the run fails", func(t *testing.T) {
		s := newStage(t)
		s.world.Ends = []string{"failure"}
		out, err := s.run("publish")
		mustFail(t, "a failed run", out, err, "pushing ghcr.io/orbelle/satelle-2-worker:v2.3.4 failed", "the run ended as failure: https://github.example/pushes/1")
		unseen(t, s)
		finished(t, s, 1)
	})
	t.Run("another build replaces the archive", func(t *testing.T) {
		s := newStage(t)
		s.world.Fail["release edit"] = 3
		out, err := s.run("publish")
		mustFail(t, "the edit fails", out, err, "publishing v2.3.4 failed")
		sum, _ := s.worker()
		packed, manifest := packedImage(t, "worker built again")
		other := strings.TrimPrefix(digest([]byte(packed)), "sha256:")
		s.write("satelle-2-worker-"+s.world.Commit+".oci.tar", packed)
		var record map[string]any
		if err := json.Unmarshal(readBytes(t, filepath.Join(s.build, "release.json")), &record); err != nil {
			t.Fatal(err)
		}
		image := record["images"].([]any)[2].(map[string]any)
		image["sha256"], image["digest"] = other, manifest
		raw, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		s.write("release.json", string(raw))
		s.forget()
		out, err = s.run("publish")
		must(t, "another build", out, err, "published v2.3.4")
		if began := s.calls("workflow run"); len(began) != 1 || !strings.Contains(began[0], "sha256="+other) || other == sum {
			t.Errorf("the archive that was replaced was pushed by %q", began)
		}
	})
	t.Run("the image is there already", func(t *testing.T) {
		s := newStage(t)
		s.world.Fail["release edit"] = 3
		out, err := s.run("publish")
		mustFail(t, "the edit fails", out, err, "publishing v2.3.4 failed")
		finished(t, s, 0)
	})
}

func TestPublishSaysWhenNotEverybodyCanPullTheImage(t *testing.T) {
	const page = "https://github.com/orgs/orbelle/packages/container/satelle-2-worker/settings"
	s := newStage(t)
	s.world.Private = true
	out, err := s.run("publish")
	must(t, "a private image", out, err, "cannot be pulled without a sign-in", "403", page, "published v2.3.4")
	s = newStage(t)
	out, err = s.run("publish")
	must(t, "a public image", out, err, "published v2.3.4")
	if strings.Contains(out, page) {
		t.Errorf("a public image is called private:\n%s", out)
	}
}

func TestTheWorkersImageIsPushedUnderCommitAndVersionWithTheDigestOfTheRecord(t *testing.T) {
	s := newStage(t)
	s.published()
	sum, manifest := s.worker()
	s.world.Fail["release download"], s.world.Fail["skopeo login"], s.world.Fail["skopeo copy"], s.world.Fail["skopeo inspect"] = 1, 1, 1, 1
	for _, run := range []string{"first", "again"} {
		out, err := s.run("push", s.tag, sum)
		must(t, run, out, err, "is tried again: HTTP 502")
		for _, name := range []string{s.world.Commit, s.tag} {
			if held := s.world.Images["ghcr.io/orbelle/satelle-2-worker:"+name]; digest([]byte(held)) != manifest {
				t.Errorf("%s: the registry holds %q under %s, not %s", run, held, name, manifest)
			}
		}
		if len(s.world.Images) != 2 {
			t.Errorf("%s: the registry holds %v", run, s.world.Images)
		}
		if strings.Contains(out, registryToken) || len(s.calls(registryToken)) != 0 {
			t.Errorf("%s: the token is shown:\n%s\n%q", run, out, s.calls(registryToken))
		}
		s.world.Fail["skopeo copy"] = 1
	}
}

func TestAnImageThatIsNotThatOfTheReleaseIsNotPushed(t *testing.T) {
	for name, c := range map[string]struct {
		change func(s *stage, sum *string)
		want   string
		copies int
	}{
		"the archive was changed": {func(s *stage, _ *string) {
			if err := os.WriteFile(filepath.Join(s.dir, "files", "satelle-2-worker-"+s.world.Commit+".oci.tar"), []byte("changed"), 0o600); err != nil {
				s.t.Fatal(err)
			}
		}, "its sha256 is " + strings.TrimPrefix(digest([]byte("changed")), "sha256:"), 0},
		"another commit":          {func(s *stage, _ *string) { s.world.Commit = strings.Repeat("0", 40) }, "it is not the record of v2.3.4", 0},
		"another sha256":          {func(_ *stage, sum *string) { *sum = strings.Repeat("0", 64) }, "not " + strings.Repeat("0", 64), 0},
		"the registry changes it": {func(s *stage, _ *string) { s.world.Alters = true }, "its digest is sha256:", 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStage(t)
			s.published()
			sum, _ := s.worker()
			c.change(s, &sum)
			out, err := s.run("push", s.tag, sum)
			mustFail(t, name, out, err, c.want)
			if copies := s.calls("skopeo copy"); len(copies) != c.copies {
				t.Errorf("the image was pushed by %q", copies)
			}
		})
	}
}

func TestAC5DeployPushesTheImageSwapsItByDigestAndAsksEveryMachine(t *testing.T) {
	s := newStage(t)
	s.published()
	s.world.Fail["flyctl deploy"], s.world.Fail["docker push"], s.world.Fail["release download"], s.world.Fail["machines list"] = 1, 1, 1, 1
	ref := "registry.fly.io/satelle-2-server:" + s.world.Commit
	image := "registry.fly.io/satelle-2-server@" + digest([]byte(ref))
	out, err := s.run("deploy", s.tag, "server")
	must(t, "AC5", out, err, "machine m1server of satelle-2-server names", "machine m2server of satelle-2-server names")
	if s.world.Registry[ref] == "" {
		t.Errorf("AC5: the registry holds %v", s.world.Registry)
	}
	swaps := s.calls("flyctl deploy")
	if len(swaps) != 2 || swaps[1] != "flyctl deploy --app satelle-2-server --image "+image {
		t.Errorf("AC5: the swap was %q", swaps)
	}
	if hub := s.world.Apps["satelle-2-hub"].Machines[0].Commit; hub != "old" {
		t.Errorf("AC5: the hub was changed to %s", hub)
	}

	s.forget()
	out, err = s.run("deploy", s.tag, "server")
	must(t, "AC5 again", out, err, "already runs "+image)
	if done := s.calls(changes...); len(done) != 0 {
		t.Errorf("AC5: a second run changed %q", done)
	}
}

func TestAC5DeploySkipsAnAppThatIsNotThereYet(t *testing.T) {
	for want, change := range map[string]func(*stage){
		"Fly holds no such app":  func(s *stage) { delete(s.world.Apps, "satelle-2-hub") },
		"it has no machine yet":  func(s *stage) { s.world.Apps["satelle-2-hub"].Machines = nil },
		"holds no FLY_API_TOKEN": nil,
	} {
		s := newStage(t)
		var out string
		var err error
		if change == nil {
			out, err = s.run("deploy-without-token", s.tag, "hub")
		} else {
			change(s)
			out, err = s.run("deploy", s.tag, "hub")
		}
		must(t, "AC5 "+want, out, err, "satelle-2-hub is skipped", want, "satelle-2-infra's")
		if done := s.calls(append(changes, "release download")...); len(done) != 0 {
			t.Errorf("AC5: a skipped app ran %q", done)
		}
	}
}

func TestAC5DeployFailsOnAWrongArchiveAWrongCommitAndANetworkThatStaysDown(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*stage)
		want   []string
		swaps  int
	}{
		"the archive was changed": {func(s *stage) {
			if err := os.WriteFile(filepath.Join(s.dir, "files", "satelle-2-server-"+s.world.Commit+".oci.tar"), []byte("changed"), 0o600); err != nil {
				s.t.Fatal(err)
			}
		}, []string{"its sha256 is"}, 0},
		"a machine names another commit":   {func(s *stage) { s.world.Apps["satelle-2-server"].Stuck = true }, []string{"/healthz of machine m1server", "names commit old", "after 5 attempts"}, 1},
		"a stopped machine does not start": {func(s *stage) { s.world.Fail["flyctl machine start"] = 9 }, []string{"starting machine m2server", "after 3 attempts"}, 1},
		"Fly does not answer":              {func(s *stage) { s.world.Fail["machines list"] = 3 }, []string{"listing the machines", "HTTP 502"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStage(t)
			s.published()
			c.change(s)
			out, err := s.run("deploy", s.tag, "server")
			mustFail(t, "AC5", out, err, c.want...)
			if swaps := s.calls("flyctl deploy"); len(swaps) != c.swaps {
				t.Errorf("AC5: the image was swapped by %q", swaps)
			}
		})
	}
}

func TestAC6ASwapThatChangesASettingFailsTheRun(t *testing.T) {
	for _, setting := range []string{"env", "build"} {
		t.Run(setting, func(t *testing.T) {
			s := newStage(t)
			s.published()
			s.world.Apps["satelle-2-hub"].Drifts = setting
			out, err := s.run("deploy", s.tag, "hub")
			mustFail(t, "AC6", out, err, "swapping the image of satelle-2-hub failed", "its configuration without the image changed")
			if !strings.Contains(out, " changed\"") {
				t.Errorf("AC6: the difference is not shown:\n%s", out)
			}
		})
	}
}

func (s *stage) rolledOut() {
	s.world.Runs = []standInRun{{"completed", "success", "deploy", s.world.Commit}}
	for _, app := range s.world.Apps {
		for _, m := range app.Machines {
			m.Commit = s.world.Commit
		}
	}
}

func TestAC7LiveWaitsForTheRunAndPrintsEachVersion(t *testing.T) {
	s := newStage(t)
	s.rolledOut()
	s.world.Runs = []standInRun{{"in_progress", "success", "deploy", s.world.Commit}, {"completed", "failure", "other", s.world.Commit}}
	out, err := s.run("live")
	must(t, "AC7", out, err, "satelle-2-hub answers with version 2.3.4", "satelle-2-server answers with version 2.3.4",
		s.world.Commit+" is live: https://github.example/runs/1")
	if used := s.calls("flyctl", "docker"); len(used) != 0 || len(s.calls("run list")) != 2 {
		t.Errorf("AC7: live.sh ran %q and read the run %d times", used, len(s.calls("run list")))
	}
}

func TestAC1LiveFailsWhenAServiceWasSkippedForWantOfAToken(t *testing.T) {
	s := newStage(t)
	s.published()
	for _, c := range [][2]string{{"deploy", "server"}, {"deploy-without-token", "hub"}} {
		out, err := s.run(c[0], s.tag, c[1])
		must(t, "AC1 "+c[1], out, err)
	}
	s.world.Runs = []standInRun{{"completed", "success", "deploy", s.world.Commit}}
	out, err := s.run("live")
	mustFail(t, "AC1", out, err, "satelle-2-hub runs old", "https://github.example/runs/1")
	if strings.Contains(out, "is live") || strings.Contains(out, "satelle-2-server runs") {
		t.Errorf("AC1: a release that left a service behind is called live, or names one that was not:\n%s", out)
	}

	out, err = s.run("deploy", s.tag, "hub")
	must(t, "AC1 hub", out, err)
	out, err = s.run("live")
	must(t, "AC1 both", out, err, s.world.Commit+" is live: https://github.example/runs/1")
}

func TestAC1LiveNamesEveryServiceThatRunsAnotherCommitOrDoesNotAnswer(t *testing.T) {
	other := strings.Repeat("0", 40)
	for name, c := range map[string]struct {
		change func(*stage)
		wants  []string
	}{
		"another commit":   {func(s *stage) { s.world.Apps["satelle-2-hub"].Machines[0].Commit = other }, []string{"satelle-2-hub runs " + other}},
		"no commit":        {func(s *stage) { s.world.Apps["satelle-2-hub"].Machines[0].Commit = "" }, []string{"satelle-2-hub runs an unnamed commit"}},
		"no such app":      {func(s *stage) { delete(s.world.Apps, "satelle-2-server") }, []string{"satelle-2-server does not answer", "Could not resolve host"}},
		"a machine is ill": {func(s *stage) { s.world.Apps["satelle-2-hub"].Machines[0].State = "stopped" }, []string{"satelle-2-hub does not answer", "503"}},
		"two of them": {func(s *stage) {
			s.world.Apps["satelle-2-hub"].Machines[0].Commit = other
			delete(s.world.Apps, "satelle-2-server")
		}, []string{"satelle-2-hub runs " + other, "satelle-2-server does not answer"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStage(t)
			s.rolledOut()
			c.change(s)
			out, err := s.run("live")
			mustFail(t, "AC1", out, err, append(c.wants, s.world.Commit, "https://github.example/runs/1")...)
			if strings.Contains(out, "is live") {
				t.Errorf("AC1: the commit is called live:\n%s", out)
			}
		})
	}
}

func TestAC2LiveReportsAServiceGivenByNameAsNotDeployedYet(t *testing.T) {
	s := newStage(t)
	s.rolledOut()
	delete(s.world.Apps, "satelle-2-hub")
	out, err := s.run("live", "satelle-2-hub")
	must(t, "AC2", out, err, "satelle-2-hub is not deployed yet", "https://github.example/runs/1")
	if strings.Contains(out, "is live") {
		t.Errorf("AC2: the commit is called live without the hub:\n%s", out)
	}
	out, err = s.run("live", "satelle-2-server")
	mustFail(t, "AC2 another is named", out, err, "satelle-2-hub does not answer")
	s.world.Apps["satelle-2-server"].Machines[0].Commit = "old"
	out, err = s.run("live", "satelle-2-server", "satelle-2-hub")
	mustFail(t, "AC2 the named one exists", out, err, "satelle-2-server runs old")
	for _, name := range []string{"hub", "satelle-2-hubs", "", "satelle-2-" + "site"} {
		out, err = s.run("live", name)
		mustFail(t, "AC2 no service", out, err, "refused", "'"+name+"' is not a service")
	}
}

func TestAC7LiveFailsWithTheStepAndTheAddressOfTheRun(t *testing.T) {
	s := newStage(t)
	s.world.Runs = []standInRun{{"completed", "failure", "deploy", s.world.Commit}}
	out, err := s.run("live")
	mustFail(t, "AC7", out, err, "hub, Swap the image of satelle-2-hub failed", "https://github.example/runs/1")
	s.world.Runs = nil
	t.Setenv("RELEASE_LIVE_SECONDS", "0")
	out, err = s.run("live")
	mustFail(t, "AC7 no run", out, err, "none began for "+s.world.Commit)
}

func TestAC7LiveNeedsOnlyGhAndCurl(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "release", "live.sh"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, tool := range []string{"jq ", "docker", "flyctl", "FLY_", "git "} {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(strings.ReplaceAll(line, "--jq ", ""), tool) {
				found[tool] = true
			}
		}
	}
	if len(found) != 0 || !strings.Contains(string(raw), "need gh curl\n") {
		t.Errorf("AC7: live.sh uses %v", found)
	}
}
