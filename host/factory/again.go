package factory

import "slices"

type startedWith struct {
	Item   string
	Dir    string
	Words  string
	Args   []string
	Env    []string
	Memory int64
}

func resuming(args []string) []string {
	args = slices.Clone(args)
	args[slices.Index(args, "--session-id")] = "--resume"
	return args
}
