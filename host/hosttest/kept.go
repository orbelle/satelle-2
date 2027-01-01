package hosttest

import "path/filepath"

func (w *Trial) Worded(title string) string {
	w.T.Helper()
	file := filepath.Join(w.T.TempDir(), "story.toml")
	Write(w.T, file, "title = \""+title+"\"\nrepository = \"child\"\n")
	return file
}
