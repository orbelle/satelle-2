package satelle

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestAC1TheWorkerImageHoldsOnlyTheReleaseGitAndWhatTheStartNeeds(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "satelle-worker.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	for _, want := range []string{
		"FROM debian:bookworm-slim\n",
		"\nCOPY --chown=10001:10001 --chmod=0755 satelle-linux-amd64 /home/satelle/.local/bin/satelle\n",
		"\nUSER 10001:10001\n",
		"\nENV HOME=/home/satelle PATH=/home/satelle/.local/bin:/usr/local/bin:/usr/bin:/bin SATELLE_FACTORY=/home/satelle/work/factory\n",
		"\nENTRYPOINT [\"/usr/bin/tini\", \"--\", \"/home/satelle/.local/bin/satelle\", \"worker\", \"--start\"]\n",
	} {
		if !strings.Contains(file, want) {
			t.Errorf("AC1: the image misses %q", want)
		}
	}
	installs := regexp.MustCompile(`apt-get install (.*) \\\n`).FindAllStringSubmatch(file, -1)
	if len(installs) != 1 {
		t.Fatalf("AC1: the image installs %d times", len(installs))
	}
	packages := slices.DeleteFunc(strings.Fields(installs[0][1]), func(word string) bool { return strings.HasPrefix(word, "--") })
	if want := []string{"ca-certificates", "git", "procps", "tini", "xz-utils"}; !slices.Equal(packages, want) {
		t.Errorf("AC1: the image installs %v and not %v", packages, want)
	}
	for word, most := range map[string]int{"FROM ": 1, "COPY ": 1, "RUN ": 1, "ENV ": 1, "ADD ": 0, "VOLUME": 0, "curl": 0, "wget": 0, "http://": 0, "https://": 1} {
		if n := strings.Count(file, word); n != most {
			t.Errorf("AC1: the image has %q %d times and not %d", word, n, most)
		}
	}
	build, err := os.ReadFile(filepath.Join(root, "scripts", "release", "build.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "cp \"$PART/satelle-linux-amd64\" \"$SCRATCH/worker/\"\n"; !strings.Contains(string(build), want) {
		t.Errorf("AC1: the build does not give the image the program that it releases: %q", want)
	}
}
