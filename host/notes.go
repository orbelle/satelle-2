package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	GivesNotes = "give-notes"
	partOfNote = 3000

	givensUnread = "that a note was given here is not told: "
)

func (f *Factory) givesNotes(program, session string, it engine.Item) (string, error) {
	satelle, err := os.Executable()
	if err != nil {
		return "", err
	}
	told := uint64(0)
	for _, w := range it.Wishes {
		if w.State == engine.WishNote {
			told = max(told, w.ID)
		}
	}
	return strings.Join([]string{word(satelle), GivesNotes, word(program), word(f.Root), word(it.ID), word(session), strconv.FormatUint(told, 10)}, " "), nil
}

func GiveNotes(in io.Reader, out io.Writer, args []string) error {
	signal.Ignore(syscall.SIGPIPE)
	if err := giveNotes(in, out, args); err != nil {
		return fmt.Errorf("no note of the orchestrator was given, and the work goes on: %w", err)
	}
	return nil
}

func (f *Factory) notesAfter(item string, told uint64) ([]ledger.Event, error) {
	store, err := openStore(f.runtime("ledger.db"), "ro")
	if err != nil {
		return nil, err
	}
	defer store.Close()
	whole, err := store.whole()
	if err != nil {
		return nil, err
	}
	if whole {
		return store.told(item, told)
	}
	kept, err := readStock(f.runtime(stockFile))
	return slices.DeleteFunc(kept.Events, func(e ledger.Event) bool {
		return e.Subject != item || e.Operation != engine.OpWishTold || e.Sequence <= told
	}), err
}

func giveNotes(in io.Reader, out io.Writer, args []string) error {
	if len(args) != 5 || adapters[args[0]].atWork == nil {
		return errors.New("it takes an agent program that is given notes while it works, a factory, an item, a session and the number of the last note that was told")
	}
	use, f, item, session := adapters[args[0]].atWork, &Factory{Root: args[1]}, args[2], args[3]
	told, err := strconv.ParseUint(args[4], 10, 64)
	if err != nil {
		return err
	}
	if ends, err := use.ends(in); err != nil || ends {
		return err
	}
	events, err := f.notesAfter(item, told)
	if err != nil {
		return err
	}
	h := handout{most: use.most, dir: filepath.Join(f.sessionDir(session), "notes")}
	for _, e := range events {
		if w, is := engine.NoteOf(e); is {
			if err := h.takes(w); err != nil {
				return errors.Join(err, h.drops())
			}
		}
	}
	if len(h.said) == 0 {
		return nil
	}
	if err := json.NewEncoder(out).Encode(use.gives(notesWords(h.said))); err != nil {
		return errors.Join(err, h.drops())
	}
	if err := f.gave(h, item, session, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "satelle: that a note was given cannot be written:", err)
	}
	return nil
}

type handout struct {
	most  int
	dir   string
	said  []string
	files []string
	notes [][]string
	ids   []uint64
	full  bool
}

func (h *handout) takes(w engine.Wish) error {
	texts := partsOf(veil(w.Text))
	var all []string
	begun := len(h.files)
	for i, text := range texts {
		file, part := filepath.Join(h.dir, fmt.Sprintf("%d-%d", w.ID, i+1)), ""
		all = append(all, file)
		if h.full || exists(file) {
			continue
		}
		if len(texts) > 1 {
			part = fmt.Sprintf(", part %d of %d", i+1, len(texts))
		}
		said := append(slices.Clone(h.said), notePart(w, part, text))
		if h.full = len(h.said) != 0 && len(utf16.Encode([]rune(notesWords(said)))) > h.most; h.full {
			continue
		}
		if err := os.MkdirAll(h.dir, 0o700); err != nil {
			return err
		}
		claim, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		h.said, h.files = said, append(h.files, file)
		if err := claim.Close(); err != nil {
			return err
		}
	}
	if len(h.files) != begun {
		h.ids, h.notes = append(h.ids, w.ID), append(h.notes, all)
	}
	return nil
}

func (h *handout) drops() (err error) {
	for _, file := range h.files {
		err = errors.Join(err, os.Remove(file))
	}
	return err
}

func partsOf(text string) (parts []string) {
	runes := []rune(text)
	for len(runes) > partOfNote {
		parts, runes = append(parts, string(runes[:partOfNote])), runes[partOfNote:]
	}
	return append(parts, string(runes))
}

func (f *Factory) gave(h handout, item, session string, at time.Time) error {
	for _, file := range h.files {
		if err := writeFile(file, at.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	for i, files := range h.notes {
		if slices.ContainsFunc(files, func(file string) bool {
			info, err := os.Stat(file)
			return err != nil || info.Size() == 0
		}) {
			continue
		}
		g := givenNote{ID: newUUID(), Item: item, Message: h.ids[i], Session: session, At: at}
		data, err := json.Marshal(g)
		if err == nil {
			err = os.MkdirAll(f.runtime("given"), 0o700)
		}
		if err == nil {
			err = writeSynced(f.runtime("given", g.ID+".json"), data)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) givens() ([]givenNote, error) {
	return unnoted(f, "given", func(g givenNote) bool {
		if g.Message == 0 {
			return false
		}
		e, err := f.log().one(g.Message - 1)
		return err != nil || e.Subject == g.Item && engine.IsNote(e)
	})
}

func (f *Factory) noteGivens(hosts []cloud.Host) error {
	for _, h := range hosts {
		notes := h.Offer.Said().Notes
		if h.This {
			var err error
			if notes, err = f.givens(); err != nil {
				f.tell(givensUnread + err.Error())
			}
		}
		for _, g := range notes {
			if g.ID == "" || f.Book.Did(g.ID) {
				continue
			}
			by := satelle
			by.Act, by.Place = g.ID, cloud.NameOf(hosts, h.ID)
			var refused engine.Refusal
			if err := f.Book.GiveNote(g.Item, g.Message, g.Session, g.At, by); err != nil && !errors.Is(err, engine.ErrDone) && !errors.As(err, &refused) {
				return err
			}
		}
	}
	return nil
}
