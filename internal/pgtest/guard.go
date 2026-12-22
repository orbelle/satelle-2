package pgtest

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
)

const guard = `
trap '' HUP INT TERM
name=$1
shift
docker run -d --name "$name" "$@" </dev/null && echo started
exec >/dev/null 2>&1
cat
docker rm -f -v "$name"
`

func Run(name string, args ...string) (id string, remove func(), err error) {
	cmd := exec.Command("/bin/sh", append([]string{"-c", guard, "guard", name}, args...)...)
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
	out, err := io.ReadAll(stdout)
	id, started := strings.CutSuffix(strings.TrimSpace(string(out)), "\nstarted")
	if err != nil || !started {
		remove()
		return "", nil, fmt.Errorf("docker run %s: %s", name, strings.TrimSpace(stderr.String()))
	}
	return id, remove, nil
}
