package ui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/flcp/heute-todo/internal/store"
)

const autosaveInterval = 5 * time.Second

// autosaveState belongs to the update loop. A save captures the current dirty
// state, while later edits mark it dirty again for the next write.
type autosaveState struct {
	dirty         bool
	saving        bool
	quitting      bool
	quitAttempted bool // stays armed after a failed quit until normal input resumes
	forceQuit     bool
	version       uint64
	tick          func(time.Duration, func(time.Time) tea.Msg) tea.Cmd
}

type autosaveTickMsg struct{}
type quitRequestedMsg struct{}

type savedMsg struct {
	err     error
	version uint64
}

func (m Model) autosaveTickCmd() tea.Cmd {
	tick := m.autosave.tick
	if tick == nil {
		tick = tea.Tick
	}
	return tick(autosaveInterval, func(time.Time) tea.Msg {
		return autosaveTickMsg{}
	})
}

// startSave runs at most one write at a time. The next tick picks up edits
// made during this write, or retries the dirty state after a failed save.
func (m *Model) startSave() tea.Cmd {
	if !m.autosave.dirty || m.autosave.saving {
		return nil
	}
	m.autosave.dirty = false
	m.autosave.saving = true
	m.autosave.version++
	version := m.autosave.version
	path := m.path
	snapshot := m.snapshotTodos()
	return func() tea.Msg {
		return savedMsg{err: store.Save(path, snapshot), version: version}
	}
}

func (m Model) updateSaved(msg savedMsg) (tea.Model, tea.Cmd) {
	if !m.autosave.saving || msg.version != m.autosave.version {
		return m, nil
	}
	m.autosave.saving = false
	m.err = msg.err
	if msg.err != nil {
		m.autosave.dirty = true
		m.autosave.quitting = false
		return m, nil
	}
	if m.autosave.quitting {
		cmd := m.requestQuit()
		return m, cmd
	}
	return m, nil
}

func (m *Model) requestQuit() tea.Cmd {
	m.autosave.quitAttempted = true
	m.autosave.quitting = true
	if m.autosave.saving {
		return nil
	}
	if m.autosave.dirty {
		return m.startSave()
	}
	return tea.Quit
}

// FilterQuit routes ordinary quit messages through the final save. Explicit
// force quits pass through so they can stop waiting for a stalled write.
func FilterQuit(model tea.Model, msg tea.Msg) tea.Msg {
	if _, quitting := msg.(tea.QuitMsg); quitting {
		if m, ok := model.(Model); ok && !m.autosave.forceQuit && (m.autosave.dirty || m.autosave.saving) {
			return quitRequestedMsg{}
		}
	}
	return msg
}
