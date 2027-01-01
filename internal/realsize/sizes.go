package realsize

import "time"

const (
	Events          = 200_000
	OpenItems       = 400
	Requests        = 150
	StepsOfARequest = 6
	FilesOfAStep    = 1_700
	LargeEvent      = 280_000
	EventsOfAStory  = 45
	WordsOfAGate    = 900
	EndedEachDay    = 200
	RequestsEachDay = 100

	Machines       = 15
	MachinesAtWork = 8
	EachGitToken   = time.Minute
	EachEvent      = 2 * time.Second
	EachOpening    = 5 * time.Second
	Lasts          = 3 * time.Minute

	LastsForOnePage = time.Minute

	Memory     = 1 << 30
	Processors = 4
	Share      = "25%"
)

var Most = Limits{Memory: 750 << 20, Page: 5 * time.Second, Behind: 10 * time.Second}
