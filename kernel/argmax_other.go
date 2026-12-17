//go:build !linux

package kernel

func HostArgMax() (Limit, bool) { return Limit{}, false }
