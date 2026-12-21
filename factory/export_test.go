package factory

import "encoding/json"

func jsonMarshal(s *State) ([]byte, error) { return json.Marshal(s) }

var ToSealOne = toSealOne

// The whole scans the incremental history scan stands in for, and a scan to
// attach to a State as a LedgerView does.
func ScannedPinned(s *State) []uint64                 { return pinnedScan(s) }
func ScannedTraceable(s *State) map[string]string     { return traceableScan(s) }
func IncrementalTraceable(s *State) map[string]string { return lastTraceableCandidates(s) }
func ScannedDeferred(s *State) []DeferredStory {
	waiting := s.waitingDeferrals(s.Events)
	out := make([]DeferredStory, len(waiting))
	for i, x := range waiting {
		out[i] = x.d
	}
	return out
}

type HistoryScan = historyScan

func NewHistoryScan() *HistoryScan      { return newHistoryScan() }
func (sc *historyScan) Attach(s *State) { s.history = sc.historyOf(s) }
func (sc *historyScan) Scanned() uint64 { sc.mu.Lock(); defer sc.mu.Unlock(); return sc.fold.scanned }
func HasHistory(s *State) bool          { return s.historySummary() != nil }

var HeldLandedCandidate = heldLandedCandidate
