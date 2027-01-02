package host

import "net"

func listensAt(*net.UnixConn, int) bool { return true }
