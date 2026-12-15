package main

import (
	"errors"
	"os"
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
		return map[string]any{"Factory": s.Config.Name, "Sequence": s.Sequence, "Items": s.Items}
	}
	stories := make(map[string]storyView, len(s.Items))
	for id, it := range s.Items {
		stories[id] = storyView{it.Repo, it.Station, it.Revision, it.ApprovedBy, it.Cancelled, it.Hold, it.Lease}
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
