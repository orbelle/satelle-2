package pgtest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const CopyEnv = "SATELLE_TEST_COPY"

const guard = `
trap '' HUP INT TERM PIPE
name=$1
shift
hold() {
	cat
	docker rm -f -v "$name" >/dev/null
}
filled() {
	[ -z "${SATELLE_TEST_COPY-}" ] || docker cp --quiet "${SATELLE_TEST_COPY%:*}" "$name:${SATELLE_TEST_COPY##*:}" </dev/null >/dev/null
}
if docker create -i --name "$name" "$@" </dev/null && filled && docker start "$name" </dev/null >/dev/null && echo started; then
	exec >/dev/null 2>&1
	hold | docker attach "$name"
else
	exec >/dev/null 2>&1
	hold
fi
`

func Run(ctx context.Context, env []string, name string, args ...string) (id string, remove func(), err error) {
	cmd := exec.Command("/bin/sh", append([]string{"-c", guard, "guard", name}, args...)...)
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = slices.DeleteFunc(slices.Clone(env), func(e string) bool { return strings.HasPrefix(e, testutil.ReapEnv+"=") })
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	alive, err := cmd.StdinPipe()
	if err != nil {
		return "", nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", nil, err
	}
	if err := cmd.Start(); err != nil {
		return "", nil, err
	}
	remove = func() {
		_ = alive.Close()
		_ = cmd.Wait()
	}
	unwatch := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	out, err := io.ReadAll(stdout)
	if !unwatch() {
		go remove()
		return "", nil, fmt.Errorf("docker run %s: %w", name, context.Cause(ctx))
	}
	id, started := strings.CutSuffix(strings.TrimSpace(string(out)), "\nstarted")
	if err != nil || !started {
		remove()
		return "", nil, fmt.Errorf("docker run %s: %s", name, strings.TrimSpace(stderr.String()))
	}
	return id, remove, nil
}
