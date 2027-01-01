package hosttest

func (w *Trial) AtWork(id string) (line string) {
	w.T.Helper()
	it, err := w.Item(id)
	Must(w.T, err)
	line, err = w.GivesNotes("claude", "a session", it)
	Must(w.T, err)
	return line + " || exit 1"
}
