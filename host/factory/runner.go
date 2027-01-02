package factory

import (
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var Satelle = engine.Actor{Name: ledger.KindSatelle, Kind: ledger.KindSatelle}

type Running struct {
	Place
	Item      engine.Item
	Substrate string
	Env       []string
	Config    Config
	Draft     DraftText
}

const NoProgram = 127
