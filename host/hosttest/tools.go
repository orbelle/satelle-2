package hosttest

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

func Summed(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func ListOf(name, version string) string {
	return ListAt(name, version, "https://tools.example/"+name, Summed(name))
}

func ListAt(name, version, url, sum string) string {
	return fmt.Sprintf("[tools.%s]\nversion = %q\nurl = %q\nsha256 = %q\n", name, version, url, sum)
}

func (w *Trial) Gets(name, version string) {
	w.T.Helper()
	at := filepath.Join(w.ToolsDir(), "bin", name)
	Write(w.T, at+".part", "#!/bin/sh\necho "+name+" "+version+"\n")
	Must(w.T, os.Chmod(at+".part", 0o755))
	Must(w.T, os.Rename(at+".part", at))
}

const PlainWork = "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"
