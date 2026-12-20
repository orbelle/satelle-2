package driver

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func kernelPrinciplesAt(t *testing.T, out string) []int {
	t.Helper()
	var at []int
	for _, kp := range kernel.KernelPrinciples() {
		i := strings.Index(out, "## Kernel principle: "+kp.Name+"\n\n"+kp.Text)
		if i < 0 {
			t.Fatalf("kernel principle %s missing:\n%s", kp.Name, out)
		}
		at = append(at, i)
	}
	return at
}

func TestAC1SessionContextHoldsKernelPrinciplesBeforeTheFactorys(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, true)
	out := performerPrompt(t, repo, applied, "satelle-2")
	at := kernelPrinciplesAt(t, out)
	member, factoryPrinciple := strings.Index(out, testutil.MemberConstitution), strings.Index(out, "## Principle: small-steps")
	for i, pos := range at {
		if pos < member || pos > factoryPrinciple || i > 0 && pos < at[i-1] {
			t.Fatalf("kernel principles not after the constitution, in order, and before the factory's:\n%s", out)
		}
	}
}

func TestAC2SessionContextHoldsKernelPrinciplesWithoutAFactoryPrinciplesDirectory(t *testing.T) {
	repo, _ := testutil.ConstitutionRepo(t, true, true)
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	git("checkout", "-q", "-f", "main")
	git("rm", "-q", "-r", ".satelle/principles")
	git("commit", "-q", "-m", "no principles")
	applied := git("rev-parse", "HEAD")
	out := performerPrompt(t, repo, applied, "satelle-2")
	if strings.Contains(out, "## Principle:") {
		t.Fatalf("a factory principle without a principles directory:\n%s", out)
	}
	kernelPrinciplesAt(t, out)
}
