package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/orbelle/satelle/v2/frame"
)

type frameMsg struct {
	f   frame.Frame
	err error
}

type tickMsg struct{}

type changedMsg struct{}

type model struct {
	ctx           context.Context
	read          func(bool) (frame.Frame, error)
	changed       <-chan struct{}
	answer        Answerer
	mine          bool
	look          look
	f             frame.Frame
	ready         bool
	v             View
	width, height int
	busy, again   bool
	err           error
}

func newModel(read func(bool) (frame.Frame, error), opts Options, lk look) *model {
	return &model{ctx: context.Background(), read: read, answer: opts.Answer, mine: opts.Mine, look: lk}
}

func (m *model) fetch() tea.Cmd {
	if m.busy {
		m.again = true
		return nil
	}
	m.busy, m.again = true, false
	read, mine := m.read, m.mine
	return func() tea.Msg {
		f, err := read(mine)
		return frameMsg{f, err}
	}
}

func tick() tea.Cmd {
	return tea.Tick(Refresh, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *model) watch() tea.Cmd {
	changed := m.changed
	if changed == nil {
		return nil
	}
	return func() tea.Msg {
		if _, ok := <-changed; !ok {
			return nil
		}
		return changedMsg{}
	}
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.fetch(), tick(), m.watch())
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		return m, tea.Batch(m.fetch(), tick())
	case changedMsg:
		return m, tea.Batch(m.fetch(), m.watch())
	case frameMsg:
		m.busy = false
		if msg.err != nil {
			m.err = msg.err
			return m, tea.Quit
		}
		mismatch := (msg.f.View == "mine") != m.mine
		if m.again || mismatch {
			cmd = m.fetch()
		}
		if mismatch {
			return m, cmd
		}
		if m.ready {
			m.v.reselect(m.f, msg.f)
		}
		m.f, m.ready = msg.f, true
	case tea.KeyPressMsg:
		switch k := msg.String(); k {
		case "q", "ctrl+c", "ctrl+d":
			return m, tea.Quit
		case "m":
			m.mine = !m.mine
			return m, m.fetch()
		case "tab":
			m.v.key(m.f, '\t')
		case "enter":
			m.v.key(m.f, '\r')
		case "up", "left":
			m.v.key(m.f, up)
		case "down", "right":
			m.v.key(m.f, down)
		case "a", "d", "o":
			if !m.ready {
				break
			}
			m.v.Press(m.ctx, m.f, k[0], m.answer)
			if k != "o" {
				cmd = m.fetch()
			}
		}
	}
	if m.ready {
		_, m.v.Scroll = dashboard(m.f, m.v, m.width, m.height, m.look)
	}
	return m, cmd
}

func (m *model) View() tea.View {
	content := "satelle tui: reading the ledger"
	if m.ready {
		content, _ = dashboard(m.f, m.v, m.width, m.height, m.look)
	}
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}
