package host

import "net"

func heldBy(*net.UnixConn, int) bool { return true }
