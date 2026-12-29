package pages

import (
	"net/http"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	atNow      = "now"
	atInbox    = engine.InInbox
	sentCookie = "satelle-sent"
	sentMost   = 10
	unseen     = "~"
	Refreshes  = "Satelle-Refresh"
)

type notice struct {
	sent
	For string
}

func homeward(what string) bool {
	return slices.Contains([]string{cloud.ActMove, cloud.ActAnswer, cloud.ActReply, cloud.ActHold, cloud.ActUnhold, cloud.ActStart}, what)
}

func sentBy(r *http.Request) (ids []string) {
	c, err := r.Cookie(sentCookie)
	if err != nil {
		return nil
	}
	for _, id := range strings.Split(c.Value, ".") {
		if cloud.ActID(strings.TrimPrefix(id, unseen)) && len(ids) < sentMost {
			ids = append(ids, id)
		}
	}
	return ids
}

func without(ids []string, act string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return strings.TrimPrefix(id, unseen) == act })
}

func (h *Pages) remember(w http.ResponseWriter, factory string, ids []string) {
	c := &http.Cookie{Name: sentCookie, Value: strings.Join(ids[:min(sentMost, len(ids))], "."), Path: Address(factory), HttpOnly: true,
		Secure: strings.HasPrefix(h.site.Base, "https:"), SameSite: http.SameSiteLaxMode}
	if len(ids) == 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (p page) mine(a cloud.Act) bool { return p.Account != nil && a.By == p.Account.Name }

func (p page) lines(ids []string, refresh bool) (lines []notice, left []string) {
	for _, id := range ids {
		act, fresh := strings.CutPrefix(id, unseen)
		i := slices.IndexFunc(p.acts, func(a cloud.Act) bool { return a.ID == act })
		if i < 0 {
			continue
		}
		s := p.sent(p.acts[i])
		if !p.mine(s.Act) && (p.Account == nil || s.BackBy != p.Account.Name) {
			continue
		}
		if replies(s.Act) && s.State != stateRefused && s.State != stateStands {
			if s.State == stateWaits {
				left = append(left, act)
			}
			continue
		}
		if !fresh && !refresh && (s.State == stateMade || s.State == stateBack) {
			continue
		}
		lines, left = append(lines, notice{s, p.subject(s.Act)}), append(left, act)
	}
	return lines, left
}

func (p page) subject(a cloud.Act) string {
	if a.What == cloud.ActStart {
		return "queue " + a.About
	}
	if title := p.Title(a.About); title != a.About {
		return title + " (" + a.About + ")"
	}
	return a.About
}

func (p page) replied(it *engine.Item, question uint64) bool {
	return slices.ContainsFunc(p.of(it.ID), func(a cloud.Act) bool { return replies(a) && a.For == question && p.sent(a).State == stateWaits })
}

func replies(a cloud.Act) bool { return a.What == cloud.ActReply || a.What == cloud.ActAnswer }

func (p page) replying(e placed) (first sent, all bool) {
	if e.it == nil || e.kind == engine.InRunning {
		return sent{}, false
	}
	of := p.of(e.it.ID)
	for _, question := range p.kept.questions(e.it) {
		i := slices.IndexFunc(of, func(a cloud.Act) bool { return replies(a) && a.For == question && p.sent(a).State == stateWaits })
		if i < 0 {
			return sent{}, false
		}
		if !all {
			first, all = p.sent(of[i]), true
		}
	}
	return first, all
}

func (p page) pending(e placed) (sent, bool) {
	if s, ok := p.replying(e); ok {
		return s, true
	}
	if _, ok := p.Content.(current); !ok {
		return sent{}, false
	}
	for _, a := range p.of(e.about()) {
		if !homeward(a.What) || replies(a) {
			continue
		}
		if s := p.sent(a); s.State == stateWaits {
			return s, true
		}
	}
	return sent{}, false
}

func (p page) awaits(e placed) (says string, waits bool) {
	s, ok := p.pending(e)
	if !ok || !replies(s.Act) && !p.mine(s.Act) {
		return "", false
	}
	state := "waits for a machine: "
	switch {
	case s.Back:
		state = "is being taken back: "
	case replies(s.Act):
		state = "answered by " + s.By + ", " + state
	}
	return state + s.Says(), true
}

func (p page) refused(e placed) (sent, bool) {
	if e.it == nil {
		return sent{}, false
	}
	for _, question := range p.kept.questions(e.it) {
		var last cloud.Act
		for _, a := range p.of(e.it.ID) {
			if replies(a) && a.For == question && !a.Waiting() && !a.Made.Before(last.Made) {
				last = a
			}
		}
		if last.ID == "" {
			continue
		}
		if s := p.sent(last); s.State == stateRefused {
			return s, true
		}
	}
	return sent{}, false
}

func (p page) cue(e placed) string {
	if e.it != nil && slices.Contains(p.kept.broken, e.it.ID) {
		return "behind"
	}
	if _, waits := p.awaits(e); waits {
		switch s, _ := p.pending(e); {
		case s.Back:
			return "taking back"
		case replies(s.Act):
			return "answered"
		}
		return "sent"
	}
	if _, refused := p.refused(e); refused {
		return "refused"
	}
	return ""
}
