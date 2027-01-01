package hosttest

import (
	"path/filepath"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	Looks = `name = "small"
start = "first"
[look]
gate = "wanted"
finished = 1
to = { keep = "first", stale = "dropped" }
[steps.first]
command = "small"
pass = "last"
[steps.last]
end = true
[steps.dropped]
end = true
[[route]]
from = ["*"]
to = "dropped"
[[route]]
from = ["dropped"]
to = "first"
[depends]
tag = "after"
met_by = ["last"]
[gates.wanted]
`
	Reader = "[agents.reader]\nprogram = \"claude\"\nmodel = \"reader\"\nfamily = \"one\"\nlimit = \"5m\"\n"
)

func (m *Member) Aged(text string) (tip string) {
	m.T.Helper()
	Must(m.T, m.Book.Create("sto_look", engine.Created{Title: "the old one", Text: text, Repository: "child", Tags: []string{"after:sto_never"}}, Ann))
	Must(m.T, m.Book.Create("sto_next", engine.Created{Title: "the next one", Repository: "child", Tags: []string{"after:sto_look"}}, Ann))
	m.Until("the worktree is made", func() bool {
		it, err := m.Item("sto_look")
		return err == nil && it.Revision.ID != ""
	})
	Write(m.T, filepath.Join(m.Child, "since"), "made since\n")
	Git(m.T, m.Child, "add", "--all")
	Git(m.T, m.Child, "commit", "--quiet", "-m", "Since")
	Must(m.T, m.Book.Create("sto_done", engine.Created{Title: "the done one", Repository: "child"}, Ann))
	return Git(m.T, m.Child, "rev-parse", "HEAD")
}
