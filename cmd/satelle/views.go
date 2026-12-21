package main

import "github.com/orbelle/satelle/v2/factory"

func rawNote(s *factory.State) string {
	if !s.Reduced() {
		return ""
	}
	return "satelle: this replica holds the active set: finished items are stubs and only held events are kept; satelle status --raw --hub URL prints the hub's full state"
}
