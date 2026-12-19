package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
)

func attentionRows() []frame.Attention {
	return []frame.Attention{
		{ID: "rel_1", Kind: frame.AttentionCandidate, Age: "3h44m", Cause: "release candidate held", Command: "satelle unpark rel_1 --why REASON"},
		{ID: "req_1", Kind: frame.AttentionRequest, Age: "30m", Cause: "open decision request", Command: "satelle answer req_1 pay|stop"},
	}
}

func TestAC1StatusAttentionPrintsALinePerItemAndExits1(t *testing.T) {
	var out bytes.Buffer
	err := printAttention(&out, attentionRows(), false)
	var status exitStatus
	if !errors.As(err, &status) || status != 1 {
		t.Fatalf("AC1: err %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || lines[0] != attentionRows()[0].Line() || lines[1] != attentionRows()[1].Line() {
		t.Fatalf("AC1: %q", out.String())
	}
}

func TestAC2StatusAttentionPrintsNothingAndExits0WhenNothingWaits(t *testing.T) {
	var out bytes.Buffer
	if err := printAttention(&out, []frame.Attention{}, false); err != nil || out.Len() != 0 {
		t.Fatalf("AC2: err %v, output %q", err, out.String())
	}
}

func TestAC4StatusAttentionJSONIsAnArrayOfTheSameItems(t *testing.T) {
	var out bytes.Buffer
	err := printAttention(&out, attentionRows(), true)
	var status exitStatus
	if !errors.As(err, &status) || status != 1 {
		t.Fatalf("AC4: err %v", err)
	}
	var got []frame.Attention
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != attentionRows()[0] || got[1] != attentionRows()[1] {
		t.Fatalf("AC4: %+v", got)
	}
	out.Reset()
	if err := printAttention(&out, []frame.Attention{}, true); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("AC4: nothing waits: %v %q", err, out.String())
	}
}
