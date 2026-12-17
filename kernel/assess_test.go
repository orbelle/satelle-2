package kernel

import "testing"

func TestAssessAC2CandidatesExcludeThePerformersAndTheRaisersFamily(t *testing.T) {
	var p Process
	p.Agents = map[string]Agent{
		"claude": {Family: "anthropic"},
		"gemini": {Family: "google"},
		"kimi":   {Family: "moonshot"},
	}
	f := Flow{Start: "backlog", Stations: map[string]Station{"backlog": {}, "code": {Agent: "claude"}}}
	roster := []string{"claude", "gemini", "kimi"}
	entries, _, excluded := p.AssessCandidates(f, roster, "")
	if len(entries) != 2 || entries[0] != "gemini" || entries[1] != "kimi" || excluded["claude"] == "" {
		t.Fatalf("without a raiser: %v %v", entries, excluded)
	}
	entries, _, excluded = p.AssessCandidates(f, roster, "google")
	if len(entries) != 1 || entries[0] != "kimi" || excluded["gemini"] != "the raising agent's family" {
		t.Fatalf("with a raiser of family google: %v %v", entries, excluded)
	}
}
