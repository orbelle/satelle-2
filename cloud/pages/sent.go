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

func (p page) lines(ids []string, found map[string]shownLine, refresh bool) (lines []notice, left []string) {
	for _, id := range ids {
		act, fresh := strings.CutPrefix(id, unseen)
		l, there := found[act]
		if !there {
			continue
		}
		s := l.Sent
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
		lines, left = append(lines, notice{s, l.subject()}), append(left, act)
	}
	return lines, left
}

func (l shownLine) subject() string {
	about := l.Sent.About
	switch {
	case l.Sent.What == cloud.ActStart:
		return "queue " + about
	case l.Title != about:
		return l.Title + " (" + about + ")"
	}
	return about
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

func (p page) awaits(e placed) (says string, waits bool) {
	s, ok := p.replying(e)
	switch {
	case !ok:
		return "", false
	case s.Back:
		return "is being taken back: " + s.Says(), true
	}
	return "answered by " + s.By + ", waits for a machine: " + s.Says(), true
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
	s, waits := p.replying(e)
	_, refused := p.refused(e)
	switch {
	case waits && s.Back:
		return "taking back"
	case waits:
		return "answered"
	case refused:
		return "refused"
	}
	return ""
}
