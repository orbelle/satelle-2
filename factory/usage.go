package factory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"
)

type Usage struct {
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CachedTokens     int64    `json:"cached_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	CostUSD          *float64 `json:"cost_usd,omitempty"`
}

func (u *Usage) add(o *Usage) *Usage {
	if o == nil {
		return u
	}
	if u == nil {
		u = &Usage{}
	}
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CachedTokens += o.CachedTokens
	u.CacheWriteTokens += o.CacheWriteTokens
	if o.CostUSD != nil {
		cost := *o.CostUSD
		if u.CostUSD != nil {
			cost += *u.CostUSD
		}
		u.CostUSD = &cost
	}
	return u
}

type streamResult struct {
	Type         string   `json:"type"`
	TotalCostUSD *float64 `json:"total_cost_usd"`
	Usage        *struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

var resultMarker = []byte(`"result"`)

func StreamUsage(r io.Reader) *Usage {
	var last *Usage
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] == '{' && bytes.Contains(line, resultMarker) {
			var res streamResult
			if json.Unmarshal(line, &res) == nil && res.Type == "result" && (res.Usage != nil || res.TotalCostUSD != nil) {
				u := &Usage{CostUSD: res.TotalCostUSD}
				if res.Usage != nil {
					u.InputTokens, u.OutputTokens = res.Usage.InputTokens, res.Usage.OutputTokens
					u.CachedTokens, u.CacheWriteTokens = res.Usage.CacheReadInputTokens, res.Usage.CacheCreationInputTokens
				}
				last = u
			}
		}
		if err != nil {
			return last
		}
	}
}

type SessionRecord struct {
	Epoch   uint64 `json:"epoch"`
	Station string `json:"station"`
	Session string `json:"session"`
	Agent   string `json:"agent,omitempty"`
	Harness string `json:"harness,omitempty"`
	Started string `json:"started"`
	Ended   string `json:"ended,omitempty"`
	Seconds int64  `json:"seconds"`
	Usage   *Usage `json:"usage,omitempty"`
}

type UsageTotal struct {
	Station  string `json:"station,omitempty"`
	Sessions int    `json:"sessions"`
	Seconds  int64  `json:"seconds"`
	Usage    *Usage `json:"usage,omitempty"`
}

type SessionUsage struct {
	Sessions []SessionRecord `json:"sessions"`
	Stations []UsageTotal    `json:"stations"`
	Total    UsageTotal      `json:"total"`
}

func (s *State) SessionUsage(id string, now time.Time) *SessionUsage {
	return sessionUsage(s.ItemEvents(id), id, now)
}

func (s *State) SessionUsages(now time.Time) map[string]*SessionUsage {
	byItem := map[string][]Event{}
	for _, e := range s.bodies() {
		if e.Operation == OpLaunch || e.Operation == OpRunState {
			byItem[e.Subject] = append(byItem[e.Subject], e)
		}
	}
	out := map[string]*SessionUsage{}
	for id, events := range byItem {
		if u := sessionUsage(events, id, now); u != nil {
			out[id] = u
		}
	}
	return out
}

func sessionUsage(events []Event, id string, now time.Time) *SessionUsage {
	var records []SessionRecord
	at := map[uint64]int{}
	started := map[uint64]time.Time{}
	for _, e := range events {
		if e.Subject != id {
			continue
		}
		switch e.Operation {
		case OpLaunch:
			if i, seen := at[e.Epoch]; seen {
				records[i].Ended, records[i].Usage = "", nil
				continue
			}
			var ev struct{ Agent, Harness, Session string }
			_ = json.Unmarshal([]byte(e.Evidence), &ev)
			t, _ := time.Parse(time.RFC3339Nano, e.At)
			at[e.Epoch], started[e.Epoch] = len(records), t
			records = append(records, SessionRecord{Epoch: e.Epoch, Station: e.Station, Session: ev.Session, Agent: ev.Agent, Harness: ev.Harness, Started: e.At})
		case OpRunState:
			i, ok := at[e.Epoch]
			if !ok || records[i].Ended != "" {
				continue
			}
			var ev struct {
				State string
				Usage *Usage
			}
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil || ev.State != RunStopped {
				continue
			}
			records[i].Ended, records[i].Usage = e.At, ev.Usage
		}
	}
	if len(records) == 0 {
		return nil
	}
	out := &SessionUsage{Sessions: records}
	stations := map[string]int{}
	for i := range out.Sessions {
		r := &out.Sessions[i]
		end := now
		if t, err := time.Parse(time.RFC3339Nano, r.Ended); err == nil {
			end = t
		}
		if begin := started[r.Epoch]; !begin.IsZero() && end.After(begin) {
			r.Seconds = int64(end.Sub(begin) / time.Second)
		}
		j, ok := stations[r.Station]
		if !ok {
			j = len(out.Stations)
			stations[r.Station] = j
			out.Stations = append(out.Stations, UsageTotal{Station: r.Station})
		}
		for _, t := range []*UsageTotal{&out.Stations[j], &out.Total} {
			t.Sessions++
			t.Seconds += r.Seconds
			t.Usage = t.Usage.add(r.Usage)
		}
	}
	return out
}

func (s *State) SessionRound(id, station string, epoch uint64) int {
	var epochs []uint64
	for _, e := range s.ItemEvents(id) {
		if e.Subject == id && e.Operation == OpLaunch && e.Station == station && !slices.Contains(epochs, e.Epoch) {
			epochs = append(epochs, e.Epoch)
		}
	}
	if epoch != 0 && !slices.Contains(epochs, epoch) {
		epochs = append(epochs, epoch)
	}
	return len(epochs)
}

type RunEnd struct {
	Usage *Usage
	Ended *Ended
}

type Ended struct {
	Count    int      `json:"count"`
	Commands []string `json:"commands"`
}

func EndedProcesses(commands []string) *Ended {
	if len(commands) == 0 {
		return nil
	}
	return &Ended{Count: len(commands), Commands: commands}
}

func (f *Factory) EndRun(id string, epoch uint64, why string, end RunEnd) (bool, error) {
	return f.setRunState("satelle", id, epoch, RunStopped, 0, why, end)
}

func UsageText(u *Usage) string {
	if u == nil {
		return "no usage reported"
	}
	text := fmt.Sprintf("tokens in %d out %d cached %d cache-write %d", u.InputTokens, u.OutputTokens, u.CachedTokens, u.CacheWriteTokens)
	if u.CostUSD != nil {
		text += fmt.Sprintf(", cost $%.4f", *u.CostUSD)
	}
	return text
}
