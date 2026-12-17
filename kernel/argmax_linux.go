package kernel

import "syscall"

const linuxStackLimit = 8 << 20

func HostArgMax() (Limit, bool) {
	var r syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_STACK, &r); err != nil {
		return Limit{}, false
	}
	limit := uint64(linuxStackLimit / 4 * 3)
	if r.Cur != ^uint64(0) {
		limit = min(limit, r.Cur/4)
	}
	return Limit{Bytes: max(int(limit), 128<<10), Origin: OriginHost,
		Source: "a quarter of RLIMIT_STACK, as getconf ARG_MAX reports (2097152 under ulimit -s 8192, measured 2026-12-16)"}, true
}
