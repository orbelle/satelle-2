package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const overUsrBin = `mount -t overlay overlay -o "lowerdir=$1:/usr/bin" /usr/bin || exit
user=$2 group=$3
shift 3
exec unshare -U --map-user="$user" --map-group="$group" "$@"`

func TestNoInstalledAgentIsCalledWhereAnAgentIsMissing(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	installed, called := filepath.Join(dir, "installed"), filepath.Join(dir, "called")
	if err := os.Mkdir(installed, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agy", "claude", "grok"} {
		if err := os.WriteFile(filepath.Join(installed, name), []byte(testutil.Noting(called)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	there := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "unshare", append([]string{"-rm", "sh", "-c", overUsrBin, "sh", installed, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())}, args...)...)
		cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, testutil.SystemEnv+"=") })
		cmd.Env = append(cmd.Env, "PATH="+os.Getenv("PATH")+":/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := there("true"); err != nil {
		t.Skipf("this machine does not let a test put programs over /usr/bin: %v\n%s", err, out)
	}
	there("/usr/bin/grok", "looked for")
	if note, err := os.ReadFile(called); err != nil || !strings.HasPrefix(string(note), "/usr/bin/grok looked for ") {
		t.Fatalf("the program put in /usr/bin does not note its call: %q, %v", note, err)
	}
	if err := os.Remove(called); err != nil {
		t.Fatal(err)
	}
	names := []string{"TestDoctorNamesABrokenRepositoryBranchAndAgent", "TestEachAgentIsCheckedAsTheServiceRunsIt"}
	out, err := there(os.Args[0], "-test.run=^("+strings.Join(names, "|")+")$", "-test.v", "-test.count=1", "-test.timeout=10m")
	if err != nil {
		t.Errorf("the tests fail where every agent is installed: %v\n%s", err, out)
	}
	for _, name := range names {
		if !strings.Contains(out, "--- PASS: "+name+" ") {
			t.Errorf("%s does not pass where every agent is installed", name)
		}
	}
	if note, err := os.ReadFile(called); !os.IsNotExist(err) {
		t.Errorf("installed agents were called: %v\n%s", err, note)
	}
}
