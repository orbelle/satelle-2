package cloud

type Log interface {
	Printf(format string, args ...any)
}

type Own string

func (o Own) Error() string { return string(o) }

func (o Own) Shown() string { return string(o) }
