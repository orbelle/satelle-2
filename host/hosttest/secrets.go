package hosttest

import (
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Vault(read string) {
	w.T.Helper()
	w.Edit("satelle.toml", "[repositories.child]", "[secrets.BUILDER]\ncommand = \"vault\"\n[secrets.OPERATOR]\ncommand = \"vault\"\n[repositories.child]\nsecrets = [\"BUILDER\"]")
	script := filepath.Join(w.Root, factory.Folder, "scripts/vault")
	Write(w.T, script, "#!/bin/sh\n"+read+"\n")
	Must(w.T, os.Chmod(script, 0o755))
	Git(w.T, w.Root, "add", "--all")
	Git(w.T, w.Root, "commit", "--quiet", "-m", "Name secrets")
}

const (
	ofOne  = "[secrets.ONE]\ncommand = \"one\"\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nsecrets = [\"ONE\"]\n"
	HasOne = "name = \"trial\"\n[machine]\n" + ofOne + "[repositories.factory]\npath = \".\"\nbranch = \"main\"\n"

	PrintedOne = "printed-by-the-vault-4714"
	ReadsOne   = "cat ../one || { echo " + PrintedOne + "; echo " + PrintedOne + " >&2; exit 3; }\n"
	UsesOne    = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"use\"\nsecrets = [\"ONE\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	NoOne      = "it has not got secret ONE: secret ONE cannot be read: one ended with exit status 3"
)

func (w *Trial) VaultOne() string { return filepath.Join(filepath.Dir(w.Root), "one") }

func (m *Member) RaiseAs(id, repository, workflow string) {
	m.T.Helper()
	Must(m.T, m.Book.Create(id, engine.Created{Title: id, Repository: repository, Workflow: workflow}, Ann))
}
