package cloud

import (
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

type FoundItem struct {
	Factories []ItemIn `json:"factories"`
	Only      string   `json:"only,omitempty"`
	Unread    []string `json:"unread,omitempty"`
	Says      string   `json:"says"`
}

type ItemIn struct {
	Factory string         `json:"factory"`
	Title   string         `json:"title"`
	Text    string         `json:"text"`
	Step    string         `json:"step"`
	Results []ItemResult   `json:"results,omitempty"`
	Log     []ledger.Event `json:"log,omitempty"`
	LeftOut string         `json:"left_out,omitempty"`
}

type ItemResult struct {
	Gate     string    `json:"gate"`
	JudgedBy string    `json:"judged_by"`
	Verdict  string    `json:"verdict"`
	Reason   string    `json:"reason"`
	At       time.Time `json:"at"`
}
