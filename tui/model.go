package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/orbelle/satelle/v2/frame"
)

const refreshEvery = time.Second

type frameMsg struct {
	f   frame.Frame
	err error
}

type tickMsg struct{}

type model struct {
	read          func(bool) (frame.Frame, error)
	mine          bool
	look          look
	f             frame.Frame
	ready         bool
	v             View
	width, height int
	busy          bool
	err           error
}

func newModel(read func(bool) (frame.Frame, error), opts Options, lk look) *model {
	return &model{read: read, mine: opts.Mine, look: lk}
}

func (m *model) fetch() tea.Cmd {
	if m.busy {
		return nil
	}
	m.busy = true
	read, mine := m.read, m.mine
	return func() tea.Msg {
		f, err := read(mine)
		return frameMsg{f, err}
	}
}

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.fetch(), tick())
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		return m, tea.Batch(m.fetch(), tick())
	case frameMsg:
		m.busy = false
		if msg.err != nil {
			m.err = msg.err
			return m, tea.Quit
		}
		if (msg.f.View == "mine") != m.mine {
			return m, m.fetch()
		}
		if m.ready {
			m.v.reselect(m.f, msg.f)
		}
		m.f, m.ready = msg.f, true
	case tea.KeyPressMsg:
		switch msg.String() {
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
		}
	}
	if m.ready {
		_, m.v.Scroll = dashboard(m.f, m.v, m.width, m.height, m.look)
	}
	return m, nil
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
