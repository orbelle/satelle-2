package frame

import (
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const HubSilence = 2 * time.Minute

const (
	AttentionPrimary     = "primary"
	AttentionHub         = "hub"
	AttentionCandidate   = "candidate"
	AttentionStory       = "story"
	AttentionRequest     = "request"
	AttentionStale       = "stale"
	AttentionUnconfirmed = "unconfirmed"
)

type Attention struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Since   string `json:"since,omitempty"`
	Age     string `json:"age"`
	Cause   string `json:"cause"`
	Command string `json:"command"`
}

func (a Attention) Line() string {
	return fmt.Sprintf("%s %s %s: %s; release: %s", a.ID, a.Kind, a.Age, a.Cause, a.Command)
}

func AttentionOf(f Frame, now time.Time) []Attention {
	out := []Attention{}
	seen := map[string]bool{}
	add := func(a Attention) {
		if seen[a.ID] {
			return
		}
		seen[a.ID] = true
		if a.Age == "" {
			a.Age = ageSince(a.Since, now)
		}
		out = append(out, a)
	}
	if p := f.Primary; p == nil || !p.Live {
		a := Attention{ID: "primary", Kind: AttentionPrimary, Cause: "no live driver lease: nothing claims or gates work",
			Command: "satelle service restart"}
		if p != nil {
			a.Since, a.Cause = p.Until, fmt.Sprintf("the driver lease of epoch %d on %s is released or lapsed", p.Epoch, p.Host)
		}
		add(a)
	}
	if since, silent := hubSilent(f.Hub, now); silent {
		add(Attention{ID: "hub", Kind: AttentionHub, Since: since, Age: factory.FormatAge(hubAge(f.Hub, now)),
			Cause: "the hub has not answered for " + factory.FormatAge(HubSilence) + " or more", Command: "satelle sync"})
	}
	for _, c := range f.Candidates {
		if c.State != "held" {
			continue
		}
		add(Attention{ID: c.ID, Kind: AttentionCandidate, Since: c.HeldSince,
			Cause:   held("release candidate of "+c.Member+" held at "+c.Station, c.Obligation, c.Reason),
			Command: "satelle unpark " + c.ID + " --why REASON"})
	}
	for _, st := range f.Stories {
		if st.State != Held || st.Hold == nil || st.Hold.Parked {
			continue
		}
		add(Attention{ID: st.ID, Kind: AttentionStory, Since: st.Since,
			Cause:   held("story held at "+st.Hold.Station, st.Obligation, st.Hold.Reason),
			Command: command(st.Hold.Recovery, "satelle resume "+st.ID+" --why REASON")})
	}
	for _, r := range f.Approvals {
		answer := "ANSWER"
		if len(r.Options) > 0 {
			answer = strings.Join(r.Options, "|")
		}
		add(Attention{ID: r.ID, Kind: AttentionRequest, Since: r.Raised,
			Cause:   "open " + r.Kind + " request: " + r.Question,
			Command: "satelle answer " + r.ID + " " + answer})
	}
	if f.Flow != nil {
		for _, x := range f.Flow.Stale {
			add(Attention{ID: x.ID, Kind: AttentionStale, Since: x.Since, Age: x.Age,
				Cause:   fmt.Sprintf("waiting %s past the factory's wait limit %s (%s)", x.Where, f.Flow.StaleAge, x.Station),
				Command: x.Recovery})
		}
	}
	for _, st := range f.Stories {
		if st.Unconfirmed == nil {
			continue
		}
		add(Attention{ID: st.ID, Kind: AttentionUnconfirmed, Since: st.Unconfirmed.At,
			Cause:   "raised by " + st.Unconfirmed.RaisedBy + ", waits unconfirmed in the inbox",
			Command: "satelle story confirm " + st.ID})
	}
	return out
}

func held(what, obligation, reason string) string {
	if obligation != "" {
		what += " for " + obligation
	}
	if reason != "" {
		what += ": " + reason
	}
	return what
}

func command(recovery, fallback string) string {
	if strings.HasPrefix(recovery, "satelle ") {
		return recovery
	}
	return fallback
}

func hubAge(h Hub, now time.Time) time.Duration {
	if t, err := time.Parse(time.RFC3339, h.UnreachableSince); err == nil {
		return now.Sub(t)
	}
	return time.Duration(h.AgeMS) * time.Millisecond
}

func hubSilent(h Hub, now time.Time) (string, bool) {
	if h.OK {
		return "", false
	}
	if hubAge(h, now) < HubSilence {
		return "", false
	}
	return h.UnreachableSince, true
}

func ageSince(at string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return "unknown"
	}
	return factory.FormatAge(now.Sub(t))
}
