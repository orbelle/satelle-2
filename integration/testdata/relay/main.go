package main

import (
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

func main() {
	sockets, err := filepath.Glob(filepath.Join(os.Args[1], "*.sock"))
	if err != nil || len(sockets) == 0 {
		log.Fatal("there is no socket in ", os.Args[1])
	}
	for _, socket := range sockets {
		l, err := net.Listen("tcp", "127.0.0.1:"+strings.TrimSuffix(filepath.Base(socket), ".sock"))
		if err != nil {
			log.Fatal(err)
		}
		go forward(l, socket)
	}
	select {}
}

func forward(l net.Listener, socket string) {
	for {
		from, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			to, err := net.Dial("unix", socket)
			if err != nil {
				from.Close()
				return
			}
			end := sync.OnceFunc(func() { from.Close(); to.Close() })
			go func() { io.Copy(to, from); end() }()
			io.Copy(from, to)
			end()
		}()
	}
}
