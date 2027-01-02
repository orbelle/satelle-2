package work

import (
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
)

type Factory struct {
	*factory.Factory

	Seen  sync.Map
	Turns sync.Map
	Mu    sync.Mutex
	Kept  sync.Mutex
	Told  factory.Told
	Talks talks

	endedTrials endings
	endedHanded endings

	overTrials []string
	overHanded map[string]bool

	handedPrime bool

	At       sync.Map
	stays    sync.Map
	Pushed   sync.Map
	Unpushed sync.Map
	Paused   sync.Map
	unread   sync.Map
	dropped  sync.Map
	Swept    time.Time
	seats    map[string]bool
	called   bool
	fetching sync.Map

	Reasons reasons
}
