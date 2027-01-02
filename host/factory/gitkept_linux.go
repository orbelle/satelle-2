package factory

import (
	"net"

	"golang.org/x/sys/unix"
)

func listensAt(conn *net.UnixConn, pid int) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	held := false
	err = raw.Control(func(fd uintptr) {
		peer, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		held = err == nil && int(peer.Pid) == pid
	})
	return err == nil && held
}
