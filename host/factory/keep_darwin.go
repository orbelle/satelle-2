package factory

import "os"

func adopt() error { return nil }

func itself() (string, error) { return os.Executable() }

func below(program int) []int { return []int{-program} }
