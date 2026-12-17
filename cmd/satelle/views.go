package main

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/pool"
)

func remote(server, actor, tokenPath string) (*pool.Client, error) {
	if actor == "" || tokenPath == "" {
		return nil, errors.New("remote access requires -actor and -token-file")
	}
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		return nil, err
	}
	return pool.NewClient(server, pool.WithClientCredentials(actor, strings.TrimSpace(string(token))))
}

type storyView struct {
	Repo, Station, Revision, ApprovedBy string
	Cancelled                           bool
	Hold                                *factory.Hold  `json:",omitempty"`
	Lease                               *factory.Lease `json:",omitempty"`
	Held                                string         `json:",omitempty"`
}

type candidateView struct {
	Items                     []string
	ArtifactDigest, Diagnosis string
	Integrated, Released      bool
	Hold                      *factory.Hold `json:",omitempty"`
}

// Produce every view from one snapshot, never a second mutable backlog.
func report(s *factory.State) any {
	if s.Blank {
		return map[string]any{"Blank": true, "Sequence": s.Sequence}
	}
	if s.Config.Substrate == factory.Workflows {
		out := map[string]any{"Factory": s.Config.Name, "Sequence": s.Sequence, "Items": s.Items}
		if held := stubs(s); len(held) > 0 {
			out["Stubs"] = held
		}
		return out
	}
	stories := make(map[string]storyView, len(s.Items))
	for id, it := range s.Items {
		stories[id] = storyView{it.Repo, it.Station, it.Revision, it.ApprovedBy, it.Cancelled, it.Hold, it.Lease, ""}
		if it.Stubbed() {
			stories[id] = storyView{Station: it.Station, Cancelled: it.Cancelled, Held: "hub"}
		}
	}
	candidates := make(map[string]candidateView, len(s.Candidates))
	for id, c := range s.Candidates {
		candidates[id] = candidateView{c.Items, c.ArtifactDigest, c.Diagnosis, c.Integration != nil, c.Released, c.Hold}
	}
	return map[string]any{
		"Factory": s.Config.Name, "Sequence": s.Sequence, "Stories": stories,
		"Goals": s.Goals, "Requests": s.Requests, "Candidates": candidates,
	}
}

func stubs(s *factory.State) []string {
	var out []string
	for id, it := range s.Items {
		if it.Stubbed() {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func rawNote(s *factory.State) string {
	if !s.Reduced() {
		return ""
	}
	return "satelle: this replica holds the active set: finished items are stubs and only held events are kept; satelle status --raw --hub URL prints the hub's full state"
}
