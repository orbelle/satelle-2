package pages

import "github.com/orbelle/satelle/v2/engine"

const (
	queueWaits = "waits"
	queueEmpty = "empty"
	issueEnded = "ended"
	mendNobody = "nobody"
)

var fivePlaces = []string{"ID", "State", "Who", "Title", "Age"}

func (t *table) lists() { t.Class, t.Heads, t.Listed = "placed", fivePlaces, true }

func inPlaces(id, state, who, title, age cell) []cell {
	id.Class, state.Class, who.Class, title.Class, age.Class = "id", "stage", "who", "says", "updated"
	return []cell{id, state, who, title, age}
}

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
