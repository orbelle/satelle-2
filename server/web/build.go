package web

import (
	"cmp"
	"sync/atomic"
)

const ServerName = "satelle-server"

const DevVersion = "dev"

type Build struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

func (b Build) Resolved() Build {
	return Build{Version: cmp.Or(b.Version, DevVersion), Commit: b.Commit}
}

func (b Build) ShortCommit() string {
	return b.Commit[:min(len(b.Commit), 7)]
}

func (b Build) Stamp() string {
	s := ServerName + " " + b.Resolved().Version
	if c := b.ShortCommit(); c != "" {
		s += " " + c
	}
	return s
}

var build atomic.Pointer[Build]

func SetBuild(b Build) {
	r := b.Resolved()
	build.Store(&r)
}

func CurrentBuild() Build {
	if b := build.Load(); b != nil {
		return *b
	}
	return Build{}.Resolved()
}
