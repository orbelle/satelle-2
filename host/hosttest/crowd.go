package hosttest

import "github.com/orbelle/satelle/v2/cloud"

func (w *Trial) RoomTold() *cloud.Room {
	w.T.Helper()
	return cloud.Host{Prime: true, Serves: true, Offer: w.Offer(w.T.Context())}.Room()
}
