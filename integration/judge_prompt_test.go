package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// S26: a review prompt too large for one argument (it embeds the diff)
// reaches the reviewer through a private file and a short pointer prompt,
// and the ledger's prompt evidence is the full prompt.

// promptFile reads what the fixture reviewer recorded of the prompt file
// it was pointed at: size, mode and path.
func (x reviewFixture) promptFile(t *testing.T, session string) (int, string, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(x.capture, "file-"+session))
	if err != nil {
		t.Fatalf("session %s was not pointed at a prompt file: %v", session, err)
	}
	f := strings.Fields(string(b))
	if len(f) != 3 {
		t.Fatalf("capture %q", b)
	}
	size, err := strconv.Atoi(f[0])
	if err != nil {
		t.Fatal(err)
	}
	return size, f[1], f[2]
}

// patientJudge gives the cold judge a timeout these tests never reach: they
// check how the prompt is passed, not timeouts, and under the full -race
// suite the fixture's 10s budget can kill a reviewer before it records what
// it was given.
func patientJudge(t *testing.T) func(project string) {
	return func(project string) {
		gates := filepath.Join(project, "gates.toml")
		data, err := os.ReadFile(gates)
		if err != nil {
			t.Fatal(err)
		}
		patient := strings.Replace(string(data), `timeout="10s"`, `timeout="2m"`, 1)
		if patient == string(data) {
			t.Fatal("the judge timeout is not in gates.toml")
		}
		writeFile(t, gates, patient)
	}
}

func TestJudgeLargePromptLaunchesThroughAFile(t *testing.T) {
	x := reviewRepoProject(t, false, nil, patientJudge(t))
	big := strings.Repeat("a line of a large change under review\n", (300<<10)/38+1)
	x.present(t, "large", false, func(wt string) {
		writeFile(t, filepath.Join(wt, "large.txt"), big)
		git(t, wt, "add", "large.txt")
	})
	out := x.run(t, "APPROVED", "pass")
	launched := 0
	for _, g := range out.Gates {
		for _, a := range g.Reviews {
			launched++
			prompt, err := x.f.Blob(a.Prompt)
			if err != nil || len(prompt) < 300<<10 || factory.BlobDigest(prompt) != a.Prompt || !strings.Contains(string(prompt), "+a line of a large change") {
				t.Fatalf("%s: the prompt evidence is not the full prompt (%d bytes, %v)", a.Session, len(prompt), err)
			}
			arg, err := os.ReadFile(filepath.Join(x.capture, a.Session))
			if err != nil || len(arg) > 4096 || !strings.Contains(string(arg), "Prompt file: ") ||
				!strings.Contains(string(arg), "APPROVED alone") && !strings.Contains(string(arg), "APPROVED followed by one line per frozen criterion") {
				t.Fatalf("%s: the argument is not a short pointer prompt (%d bytes): %.300s", a.Session, len(arg), arg)
			}
			size, mode, path := x.promptFile(t, a.Session)
			if size != len(prompt) || mode != "600" || !filepath.IsAbs(path) {
				t.Fatalf("%s: prompt file %s is %d bytes mode %s, want the full %d bytes mode 600", a.Session, path, size, mode, len(prompt))
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("%s: prompt file %s left behind (%v)", a.Session, path, err)
			}
		}
	}
	if launched < 2 {
		t.Fatalf("expected the reviewer and the approver: %+v", out)
	}
	if it := snapshotOf(t, x.project).Items[x.id]; !it.Done {
		t.Fatalf("not approved: %+v", it)
	}
}

func TestJudgePromptFilePlaceholder(t *testing.T) {
	x := reviewRepoProject(t, false, func(agents string) string {
		lines := strings.Split(agents, "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "approver=") {
				lines[i] = strings.Replace(line, `"{prompt}"`, `"{prompt_file}"`, 1)
			}
		}
		return strings.Join(lines, "\n")
	}, patientJudge(t))
	x.present(t, "small", false)
	out := x.run(t, "APPROVED", "pass")
	a := out.Gates[1].Reviews[0]
	prompt, err := x.f.Blob(a.Prompt)
	if a.Agent != "approver" || err != nil || factory.BlobDigest(prompt) != a.Prompt {
		t.Fatalf("approval evidence: %+v %v", a, err)
	}
	size, mode, path := x.promptFile(t, a.Session)
	arg, _ := os.ReadFile(filepath.Join(x.capture, a.Session))
	if size != len(prompt) || mode != "600" || string(arg) != path {
		t.Fatalf("{prompt_file}: argument %q, file %s of %d bytes mode %s; want the path of the full %d-byte prompt", arg, path, size, mode, len(prompt))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("prompt file %s left behind (%v)", path, err)
	}
	// The other reviewer still takes a small prompt inline, byte for byte.
	r := out.Gates[0].Reviews[len(out.Gates[0].Reviews)-1]
	inline, _ := os.ReadFile(filepath.Join(x.capture, r.Session))
	if full, err := x.f.Blob(r.Prompt); err != nil || string(full) != string(inline) {
		t.Fatalf("small prompt not inline: %v", err)
	}
}
