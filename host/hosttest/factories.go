package hosttest

func (w *Trial) CopyOf(of *Trial) {
	w.T.Helper()
	events, err := of.Store.Read(0)
	Must(w.T, err)
	Must(w.T, w.Store.Append(events))
	Must(w.T, w.Book.Follow())
}
