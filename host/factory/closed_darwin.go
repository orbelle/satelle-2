package factory

import (
	"errors"
	"syscall"
)

var KeepsApart func() error

func Closes() error { return nil }

func Readable() {}

func Become(program string, args, environment []string) error {
	return syscall.Exec(program, args, environment)
}

func Apart() error { return nil }

func InDomain(all, own string, do func() error) error { return errors.New("only Linux can do it") }
