package factory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud/client"
)

type automode struct {
	file    string
	builtIn string
	read    func(data []byte) ([]string, error)
	write   func(data []byte, list []string) ([]byte, error)
}

type permit struct {
	Factory  string `json:"factory"`
	Name     string `json:"name"`
	Sentence string `json:"sentence"`
}

type Permits struct {
	Entries []permit    `json:"entries"`
	Next    *Unfinished `json:"next,omitempty"`
}

type Unfinished struct {
	Entries  []permit `json:"entries"`
	Settings string   `json:"settings"`
}

type Permitted struct {
	Old string
	New string
}

type Automode struct {
	Path    string
	Changes []Permitted

	counts   bool
	use      *automode
	record   string
	held     []byte
	settings []byte
	Made     []byte
	Before   []permit
	After    []permit
}

type unread struct {
	err error
	fix string
}

func (u unread) Error() string { return u.err.Error() + ": " + u.fix }

func Automodes() (programs []string) {
	for _, name := range slices.Sorted(maps.Keys(Adapters)) {
		if Adapters[name].automode != nil {
			programs = append(programs, name)
		}
	}
	return programs
}

func wrongPermits(asked map[string]string) error {
	by := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(asked)) {
		sentence := asked[name]
		other, twice := by[sentence]
		switch {
		case strings.TrimSpace(sentence) == "":
			return fmt.Errorf("permits.%s is blank", name)
		case strings.ContainsFunc(sentence, func(r rune) bool { return !unicode.IsPrint(r) }):
			return fmt.Errorf("permits.%s is not one plain sentence: it holds a character that a person would not see, such as the end of a line", name)
		case slices.ContainsFunc(Automodes(), func(p string) bool { return Adapters[p].automode.builtIn == strings.TrimSpace(sentence) }):
			return fmt.Errorf("permits.%s is %s, which is no sentence but the built-in rules of an agent program", name, sentence)
		case twice:
			return fmt.Errorf("permits.%s says the same as permits.%s", name, other)
		}
		by[sentence] = name
	}
	return nil
}

func (f *Factory) Automode(ctx context.Context, program string) (*Automode, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return nil, err
	}
	return AutomodeOf(program, f.Root, c.Permits)
}

func AutomodeOf(program, root string, asked map[string]string) (*Automode, error) {
	m := &Automode{use: Adapters[program].automode}
	if m.use == nil {
		return nil, fmt.Errorf("%s has no auto mode that Satelle knows", program)
	}
	folder, err := client.Folder("automode")
	if err != nil {
		return nil, err
	}
	m.record = filepath.Join(folder, program+".json")
	var record Permits
	m.held, err = os.ReadFile(m.record)
	if err == nil {
		err = json.Unmarshal(m.held, &record)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return nil, unread{fmt.Errorf("%s cannot be read as the record of the auto mode entries that Satelle wrote: %w", m.record, err),
			fmt.Sprintf("mv %s %s, and the entries that are installed already then count as the person's", Word(m.record), Word(m.record+".old"))}
	}
	all := record.Entries
	if record.Next != nil {
		all = slices.Concat(all, record.Next.Entries)
	}
	m.counts = len(asked) != 0 || slices.ContainsFunc(all, func(p permit) bool { return p.Factory == root })
	if !m.counts {
		return m, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	m.Path = filepath.Join(home, m.use.file)
	var list []string
	_, m.settings, err = homeFile(m.use.file)
	if err == nil {
		list, err = m.use.read(m.settings)
	}
	if err != nil {
		return nil, unread{fmt.Errorf("%s cannot be read as settings, and it is left as it is: %w", m.Path, err),
			fmt.Sprintf("mend %s by hand, or cp BACKUP %s", Word(m.Path), Word(m.Path))}
	}
	m.Before = record.Entries
	if record.Next != nil && record.Next.Settings == Sum(m.settings) {
		m.Before = record.Next.Entries
	}
	now := m.compare(root, asked, list)
	if len(m.Changes) != 0 {
		m.Made, err = m.use.write(m.settings, now)
	}
	return m, err
}

func Sum(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (m *Automode) compare(root string, asked map[string]string, list []string) []string {
	now := slices.Clone(list)
	var own []permit
	for _, p := range m.Before {
		switch {
		case !slices.Contains(list, p.Sentence):
		case p.Factory == root:
			own = append(own, p)
		default:
			m.After = append(m.After, p)
		}
	}
	wanted := slices.Collect(maps.Values(asked))
	replaced := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(asked)) {
		sentence := asked[name]
		mine := permit{root, name, sentence}
		if slices.Contains(list, sentence) {
			if slices.ContainsFunc(own, func(p permit) bool { return p.Sentence == sentence }) {
				m.After = append(m.After, mine)
			}
			continue
		}
		m.After = append(m.After, mine)
		at := slices.IndexFunc(own, func(p permit) bool { return p.Name == name && !slices.Contains(wanted, p.Sentence) })
		if at >= 0 {
			old := own[at].Sentence
			replaced[old] = true
			now[slices.Index(now, old)] = sentence
			m.Changes = append(m.Changes, Permitted{old, sentence})
			continue
		}
		if len(now) == 0 {
			now = append(now, m.use.builtIn)
			m.Changes = append(m.Changes, Permitted{New: m.use.builtIn})
		}
		now = append(now, sentence)
		m.Changes = append(m.Changes, Permitted{New: sentence})
	}
	for _, p := range own {
		if replaced[p.Sentence] || slices.Contains(wanted, p.Sentence) {
			continue
		}
		at := slices.Index(now, p.Sentence)
		now = slices.Delete(now, at, at+1)
		m.Changes = append(m.Changes, Permitted{Old: p.Sentence})
	}
	return now
}

func (m *Automode) Install() (kept string, err error) {
	if err := os.MkdirAll(filepath.Dir(m.record), 0o700); err != nil {
		return "", err
	}
	lock, err := os.OpenFile(m.record+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", err
	}
	noted := false
	err = inHome(m.use.file, func(data []byte) ([]byte, error) {
		held, err := os.ReadFile(m.record)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if !bytes.Equal(data, m.settings) || !bytes.Equal(held, m.held) {
			return nil, errors.New("it, or the record of what Satelle wrote there, has changed since it was shown, and nothing is written: run the command again")
		}
		if data != nil {
			if kept, err = m.copied(data); err != nil {
				return nil, err
			}
		}
		noted = true
		return m.Made, m.Keep(Permits{m.Before, &Unfinished{m.After, Sum(m.Made)}})
	})
	if err != nil {
		if noted {
			err = errors.Join(err, m.restore())
		}
		return kept, err
	}
	if err := m.Keep(Permits{Entries: m.After}); err != nil {
		return kept, fmt.Errorf("the entries are installed, and their record is not finished: %w", err)
	}
	return kept, nil
}

func (m *Automode) copied(data []byte) (string, error) {
	path := m.Path + ".before-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return "", err
	}
	return path, nil
}

func (m *Automode) Keep(record Permits) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	return WriteSynced(m.record, append(data, '\n'))
}

func (m *Automode) restore() error {
	if m.held != nil {
		return WriteSynced(m.record, m.held)
	}
	if err := os.Remove(m.record); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (d *Examination) automodes(asked map[string]string) {
	for _, program := range Automodes() {
		what := "auto mode of " + program
		m, err := AutomodeOf(program, d.F.Root, asked)
		var u unread
		switch {
		case errors.As(err, &u):
			d.Found(what, u.err, u.fix)
		case err != nil:
			d.Found(what, err, "set XDG_CONFIG_HOME to another folder")
		case m.counts:
			d.Found(what, m.differs(), "satelle "+program+" install automode, at a terminal")
		}
	}
}

func (m *Automode) differs() error {
	if len(m.Changes) == 0 {
		return nil
	}
	var added, changed, taken int
	for _, c := range m.Changes {
		switch {
		case c.Old == "":
			added++
		case c.New == "":
			taken++
		default:
			changed++
		}
	}
	return fmt.Errorf("%s is not what the factory asks for: entries to add: %d, to change: %d, to take away: %d", m.Path, added, changed, taken)
}
