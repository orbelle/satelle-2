package offers

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

type Offer struct {
	Items  int               `json:"items"`
	Cannot string            `json:"cannot,omitempty"`
	Full   string            `json:"full,omitempty"`
	Room   *Room             `json:"room,omitempty"`
	Ends   bool              `json:"ends,omitempty"`
	Has    []string          `json:"has,omitempty"`
	Lacks  map[string]string `json:"lacks,omitempty"`
	Waits  map[string]string `json:"waits,omitempty"`
	Load   *Load             `json:"load,omitempty"`

	Places   []string            `json:"places,omitempty"`
	PlacesAt map[string][]string `json:"places_at,omitzero"`

	Drains  []string `json:"drains,omitempty"`
	Nowhere []string `json:"nowhere,omitempty"`

	Stops bool      `json:"stops,omitempty"`
	Kept  []Unheard `json:"kept,omitempty"`

	Unbrought []Unbrought `json:"unbrought,omitempty"`

	Unsent string `json:"unsent,omitempty"`

	Runs     *Program   `json:"runs,omitempty"`
	Making   bool       `json:"making,omitempty"`
	Prepares *Preparing `json:"prepares,omitempty"`
	Turn     *Turn      `json:"turn,omitempty"`

	Aside   *Aside       `json:"aside,omitempty"`
	Cut     []Cut        `json:"cut,omitempty"`
	Refused []RefusedAct `json:"refused,omitempty"`
	Notes   []GivenNote  `json:"notes,omitempty"`

	Exceptions []KeptException `json:"exceptions,omitempty"`

	Short string `json:"short,omitempty"`
	Type  string `json:"type,omitempty"`

	Tags []string `json:"tags,omitempty"`

	CanRun []string `json:"can_run,omitempty"`

	MaxStories int `json:"max_stories,omitempty"`

	Heavy []string          `json:"heavy,omitempty"`
	Turns map[string]string `json:"turns,omitempty"`

	Missing []string `json:"missing,omitempty"`
	Files   []string `json:"files,omitempty"`

	Does []Doing `json:"does,omitempty"`

	Scripts []ScriptAt `json:"scripts,omitempty"`

	Session *time.Time `json:"session,omitempty"`

	Check *Check `json:"check,omitempty"`
	Asks  []Ask  `json:"asks,omitempty"`

	Heard  []Lately `json:"heard,omitempty"`
	Absent []string `json:"absent,omitempty"`

	Pool *Pool `json:"pool,omitempty"`

	Overrun uint64 `json:"overrun,omitempty"`

	Still *Still `json:"still,omitempty"`

	Others *Others `json:"others,omitempty"`
}

var forWork = []string{"items", "cannot", "full", "ends", "has", "lacks", "check", "load", "runs", "can_run", "heavy", "others"}

type read struct {
	Offer
	Pressed string `json:"pressed"`
}

type Fault struct {
	Field string
	Err   error
}

func (f Fault) Error() string {
	if f.Field == "" {
		return f.Err.Error()
	}
	return f.Field + ": " + f.Err.Error()
}

type received struct {
	text   []byte
	once   sync.Once
	read   read
	faults []Fault
}

type Received struct{ *received }

func Write(o Offer) (Received, error) { return written(o) }

func written(offer any) (Received, error) {
	text, err := json.Marshal(offer)
	if err != nil {
		return Received{}, err
	}
	return Received{&received{text: text}}, nil
}

func (r Received) IsZero() bool { return r.received == nil }

func (r Received) MarshalJSON() ([]byte, error) {
	if r.IsZero() {
		return []byte("null"), nil
	}
	return r.text, nil
}

func (r *Received) UnmarshalJSON(text []byte) error {
	r.received = &received{text: bytes.Clone(text)}
	return nil
}

func (r Received) decoded() *received {
	if r.IsZero() {
		return &received{}
	}
	r.once.Do(func() { r.read, r.faults = decode(r.text) })
	return r.received
}

func decode(text []byte) (all read, faults []Fault) {
	if json.Unmarshal(text, &all) == nil {
		return all, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(text, &fields); err != nil {
		return read{}, []Fault{{Err: err}}
	}
	all = read{}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		one, err := json.Marshal(map[string]json.RawMessage{name: fields[name]})
		if err = errors.Join(err, json.Unmarshal(one, new(read))); err != nil {
			faults = append(faults, Fault{name, err})
			continue
		}
		json.Unmarshal(one, &all)
	}
	return all, faults
}

func (r Received) Said() Offer { return r.decoded().read.Offer }

func (r Received) Pressed() string { return r.decoded().read.Pressed }

func (r Received) Faults() []Fault { return slices.Clone(r.decoded().faults) }

func (r Received) Unsure() []Fault {
	return slices.DeleteFunc(r.Faults(), func(f Fault) bool {
		return f.Field != "" && !slices.ContainsFunc(forWork, func(name string) bool { return strings.EqualFold(name, f.Field) })
	})
}

func (r Received) Starting(runs *Program, drains []string) (Received, error) {
	offer := map[string]any{}
	if !r.IsZero() {
		var fields map[string]json.RawMessage
		json.Unmarshal(r.text, &fields)
		for name, field := range fields {
			offer[name] = field
		}
	}
	delete(offer, "stops")
	delete(offer, "prepares")
	offer["making"], offer["runs"], offer["drains"] = true, runs, drains
	return written(offer)
}
