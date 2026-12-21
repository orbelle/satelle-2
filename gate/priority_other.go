//go:build !linux

package gate

// GateNice is the nice value a gate process runs at on Linux; elsewhere the
// driver leaves a gate's priority as it is.
const GateNice = 10

func lower(pid int) {}
