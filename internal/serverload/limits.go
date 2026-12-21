package serverload

import "time"

type Limits struct {
	Events     int
	Stories    int
	StateBytes int
	SeedBytes  int64
	Accepted   int
	Pins       int

	CPUs   float64
	Memory int64

	Run     time.Duration
	Renew   time.Duration
	Command time.Duration
	TUIs    int
	Wait    time.Duration

	P95   time.Duration
	Max   time.Duration
	Drift float64

	Fold    string
	Profile bool
	Refused int
}

var Production = Limits{
	Events:     30000,
	Stories:    500,
	StateBytes: 3 << 20,
	SeedBytes:  500 << 20,
	CPUs:       0.25,
	Memory:     1 << 30,
	Run:        10 * time.Minute,
	Renew:      30 * time.Second,
	Command:    2 * time.Second,
	TUIs:       2,
	Wait:       25 * time.Second,
	P95:        time.Second,
	Max:        5 * time.Second,
	Drift:      0.5,
}

const RecordEnv = "SERVER_LOAD_RECORD"
