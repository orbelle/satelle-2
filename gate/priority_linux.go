package gate

import (
	"golang.org/x/sys/unix"
)

// GateNice is the nice value a gate process and its children run at, below
// satelle serve's own (SPEC: a host's gate runs never starve its hub client).
const GateNice = 10

const (
	ioprioWhoPgrp          = 2
	ioprioClassBestEffort  = 2
	ioprioBestEffortLowest = 7
	ioprioClassShift       = 13
)

// lower puts the process group led by pid (a gate command started with
// Setpgid) at GateNice and the lowest level of the best-effort IO class
// (not idle: an idle-class gate gets no IO while anything else wants the
// disk, and would time out on a busy host). Applied to the group, it
// reaches any child the shell already started; later children inherit it.
// Best effort: a group already lower (a serve run under nice 15) keeps
// its own, since raising it back needs a privilege serve lacks.
func lower(pid int) {
	_ = unix.Setpriority(unix.PRIO_PGRP, pid, GateNice)
	_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, ioprioWhoPgrp, uintptr(pid), ioprioClassBestEffort<<ioprioClassShift|ioprioBestEffortLowest)
}
