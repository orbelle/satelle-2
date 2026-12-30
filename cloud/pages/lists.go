package pages

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	queueWaits = "waits"
	queueEmpty = "empty"
)

func plain(c chip) cell {
	c.Look, c.Key = "word", ""
	return cell{Chips: []chip{c}}
}

func queued(carries []engine.Carried) cell {
	if len(carries) == 0 {
		return plain(chip{Text: queueEmpty})
	}
	return plain(chip{Text: queueWaits})
}

func stands(state cell, who [][]chip) []cell {
	all := []cell{state}
	if len(who) != 0 {
		all = append(all, cell{Class: "who", Names: who})
	}
	return all
}

func (p page) since(before string, at time.Time, after string) cell {
	c := p.age(at)
	c.Class, c.Text, c.After = "since", before, after
	return c
}

func (p page) tagging(it *engine.Item) (all []chip) {
	for _, tag := range it.Tags {
		if tag == "" {
			continue
		}
		c := ofTag.chip(tag)
		if _, ok := p.Content.(*list); ok {
			c.Form = finds
		} else if c.Href = p.search(ofTag, tag); it.Ended {
			c.Href += "&ended=1"
		}
		all = append(all, c)
	}
	return all
}

func (r *row) finding(parts string) {
	if parts != "" {
		r.Under = append(r.Under, cell{Class: "found", Text: "found in: " + parts})
	}
}

func (p page) itemRow(e placed) row {
	it := e.it
	r := p.row(cell{}, e.key(), p.kept.viewAt(e), p.headline(e))
	r.Key = rowKey(e)
	call := p.numbered(e)
	switch {
	case it == nil:
		r.ID, r.Stands = cell{Href: r.Title.Href, Text: capital(kindQueue)}, stands(queued(e.carries()), p.awaited(e))
	case call != nil:
		r.ID, r.Stands = cell{ID: fmt.Sprint(call.ID)}, stands(plain(chip{Text: call.Kind}), p.awaited(e))
	default:
		r.ID, r.Stands = cell{ID: it.ID}, stands(plain(p.stopped(it, p.label(it, ofStep, it.Step))), p.awaited(e))
	}
	if r.cues(p.cue(e)); it == nil || call != nil {
		r.finding(p.foundIn(e))
		r.Updated = p.age(p.kept.stood(e))
		return r
	}
	r.Under = append(r.Under, p.since("for ", it.Entered, ""))
	r.finding(p.foundIn(e))
	r.Tags = p.tagging(it)
	r.Updated = p.age(p.kept.lastOf(e))
	return r
}

func (p page) numbered(e placed) *engine.OpenCall {
	if !e.listed() {
		return nil
	}
	call := p.kept.first(e.it)
	if call != nil && (call == e.it.Call || call.Judges() || call.Station != "" && !engine.Faulted(p.applied, p.state, e.it.ID)) {
		return call
	}
	return nil
}

func (k *kept) lastOf(e placed) time.Time {
	at := e.last
	if at.IsZero() && k.live != nil {
		at = k.live.Lasts[e.it.ID]
	} else if at.IsZero() {
		if log := k.side(e.it.ID).log; len(log) != 0 {
			at = log[len(log)-1].at
		}
	}
	if at.Before(e.it.Entered) {
		return e.it.Entered
	}
	return at
}

func nameOf(it *engine.Item) string {
	if it.IsTask() {
		return cmp.Or(it.Title, it.Workflow, it.ID)
	}
	return cmp.Or(it.Title, it.ID)
}

func (p page) requestRow(it *engine.Item, state chip, cue string) row {
	e, known := p.kept.placed[it.ID]
	if !known {
		e = placed{it: it}
	}
	r := p.row(cell{ID: it.ID}, it.ID, cloud.StoryAt(it.ID), nameOf(it))
	r.Key, r.Stands = "s-"+it.ID, stands(plain(state), p.awaited(e))
	r.cues(cue)
	r.Under, r.Tags = append(r.Under, p.since("raised ", it.Raised.At, " ago")), p.tagging(it)
	r.Updated = p.age(p.kept.lastOf(e))
	return r
}

func (p page) shortRow(l *list, e placed) row {
	it, name := e.it, p.name(e)
	title, _ := shorten(name, l.clip)
	if unanswered(it) {
		if says, after := strings.CutPrefix(p.headline(e), name); after {
			title += says
		} else {
			title, _ = shorten(says, l.clip)
		}
	}
	r := p.row(cell{ID: it.ID}, e.key(), p.kept.viewAt(e), title)
	r.Key, r.Stands = rowKey(e), stands(p.shortly(it), worded(p.awaited(e)))
	r.cues(p.cue(e))
	r.Under = append(r.Under, cell{Class: "since", Text: "for ", Age: age(p.now.Sub(it.Entered))})
	r.finding(p.foundIn(e))
	if tags := tagsIn(it.Tags, l.room); tags != "" {
		r.Under = append(r.Under, cell{Class: "tags", Text: tags})
	}
	r.Updated = p.age(p.kept.lastOf(e))
	return r
}

func tagsIn(tags []string, room int) string {
	const more = "…"
	size := func(text string) int { return 5*len(text) - 4*len(strings.Map(unescaped, text)) }
	text := ""
	for i, tag := range tags {
		next, left := tag, 0
		if text != "" {
			next = text + ", " + tag
		}
		if i != len(tags)-1 {
			left = len(more) + 1
		}
		if size(next)+left <= room {
			text = next
			continue
		}
		if text != "" {
			return text + " " + more
		}
		left = room - len(more)
		for _, r := range tag {
			if left -= size(string(r)); left < 0 {
				break
			}
			text += string(r)
		}
		if text == "" {
			return ""
		}
		return text + more
	}
	return text
}

func unescaped(r rune) rune {
	if strings.ContainsRune(`<>&"'+`, r) {
		return -1
	}
	return r
}
