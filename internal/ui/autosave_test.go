package ui

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/flcp/heute-todo/internal/todotxt"
)

// executeSave runs the same commands Bubble Tea would run, including batches.
func executeSave(t *testing.T, cmd tea.Cmd) savedMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a save command")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		results := make(chan tea.Msg, len(batch))
		for _, command := range batch {
			go func() { results <- command() }()
		}
		deadline := time.After(5 * time.Second)
		for {
			select {
			case result := <-results:
				if saved, ok := result.(savedMsg); ok {
					return saved
				}
			case <-deadline:
				t.Fatal("save command did not finish")
			}
		}
	}
	saved, ok := msg.(savedMsg)
	if !ok {
		t.Fatalf("expected savedMsg, got %T", msg)
	}
	return saved
}

func testAutosaveTick(time.Duration, func(time.Time) tea.Msg) tea.Cmd {
	return func() tea.Msg { return nil }
}

type manualAutosaveTimer struct {
	deadline time.Time
	callback func(time.Time) tea.Msg
}

type manualAutosaveClock struct {
	now    time.Time
	timers []manualAutosaveTimer
}

func (c *manualAutosaveClock) tick(delay time.Duration, callback func(time.Time) tea.Msg) tea.Cmd {
	c.timers = append(c.timers, manualAutosaveTimer{c.now.Add(delay), callback})
	return func() tea.Msg { return nil }
}

func (c *manualAutosaveClock) advance(duration time.Duration) []tea.Msg {
	c.now = c.now.Add(duration)
	var messages []tea.Msg
	waiting := c.timers[:0]
	for _, timer := range c.timers {
		if timer.deadline.After(c.now) {
			waiting = append(waiting, timer)
		} else {
			messages = append(messages, timer.callback(c.now))
		}
	}
	c.timers = waiting
	return messages
}

func saveOnTick(t *testing.T, m Model) (Model, savedMsg) {
	t.Helper()
	if m.autosave.tick == nil {
		m.autosave.tick = testAutosaveTick
	}
	next, cmd := m.Update(autosaveTickMsg{})
	m = next.(Model)
	if !m.autosave.saving {
		t.Fatal("dirty todos should be saved on the tick")
	}
	saved := executeSave(t, cmd)
	return step(m, saved), saved
}

func checkSavedTodos(t *testing.T, m Model) {
	t.Helper()
	data, err := os.ReadFile(m.path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), todotxt.ToStringList(m.todos); got != want {
		t.Fatalf("saved todos = %q, want %q", got, want)
	}
}

func checkQuit(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a quit command")
	}
	if msg := cmd(); msg != (tea.QuitMsg{}) {
		t.Fatalf("expected quit, got %T", msg)
	}
}

func TestAutosaveBatchesEditsUntilScheduledTick(t *testing.T) {
	m := filterModel("Buy milk")
	clock := &manualAutosaveClock{}
	m.autosave.tick = clock.tick
	m.path = filepath.Join(t.TempDir(), "todo.txt")
	m = step(step(m, key("1")), key("9"))
	if _, err := os.Stat(m.path); !os.IsNotExist(err) {
		t.Fatalf("edits should stay in memory until the tick: %v", err)
	}

	m.Init()()
	if ticks := clock.advance(4 * time.Second); len(ticks) != 0 {
		t.Fatal("autosave should wait for the full five-second interval")
	}
	ticks := clock.advance(time.Second)
	if len(ticks) != 1 {
		t.Fatalf("expected one tick after five seconds, got %d", len(ticks))
	}
	next, cmd := m.Update(ticks[0])
	m = step(next.(Model), executeSave(t, cmd))
	checkSavedTodos(t, m)
	if m.autosave.dirty || m.autosave.saving {
		t.Fatal("successful save should leave the current todos clean")
	}
	checkHistory(t, m, []string{"Edit \"Buy milk\": Priority", "Edit \"Buy milk\": Priority"})
	if ticks := clock.advance(4 * time.Second); len(ticks) != 0 {
		t.Fatal("next tick should also wait five seconds")
	}
	ticks = clock.advance(time.Second)
	if len(ticks) != 1 {
		t.Fatalf("expected a recurring tick, got %d", len(ticks))
	}
	next, cmd = m.Update(ticks[0])
	if next.(Model).autosave.saving || cmd == nil {
		t.Fatal("a clean recurring tick should schedule the next timer")
	}
}

func TestAutosaveSkipsCleanTodosAndViewChanges(t *testing.T) {
	m := filterModel("(B) Buy milk")
	for _, msg := range []tea.Msg{key("0"), key("i"), enter(), key("j"), key("s"), key("z"), tab(), key(" "), esc()} {
		m = step(m, msg)
	}
	if m.autosave.dirty {
		t.Fatal("unchanged todos and view settings should not require a save")
	}
	next, cmd := m.Update(autosaveTickMsg{})
	m = next.(Model)
	if m.autosave.saving || cmd == nil {
		t.Fatal("clean tick should only schedule the next tick")
	}
}

func TestAutosaveKeepsEditsMadeDuringActiveSave(t *testing.T) {
	m := filterModel("Buy milk")
	m.path = filepath.Join(t.TempDir(), "todo.txt")
	m = step(m, key("1"))
	firstSnapshot := todotxt.ToStringList(m.todos)
	next, firstSave := m.Update(autosaveTickMsg{})
	m = step(next.(Model), key("9"))
	version := m.autosave.version
	next, _ = m.Update(autosaveTickMsg{})
	m = next.(Model)
	if !m.autosave.dirty || m.autosave.version != version {
		t.Fatal("a tick during an active save should keep later edits waiting")
	}
	firstResult := executeSave(t, firstSave)
	data, err := os.ReadFile(m.path)
	if err != nil || string(data) != firstSnapshot {
		t.Fatalf("active save should use its captured snapshot: %q, %v", data, err)
	}
	m = step(m, firstResult)
	if !m.autosave.dirty {
		t.Fatal("completing an older snapshot should preserve later pending edits")
	}
	m, saved := saveOnTick(t, m)
	if saved.err != nil {
		t.Fatal(saved.err)
	}
	m = step(m, firstResult)
	checkSavedTodos(t, m)
	if m.autosave.dirty || m.autosave.saving {
		t.Fatal("late duplicate results should not change save state")
	}
}

func TestQuitFlushesPendingTodosInEveryMode(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(Model) Model
		quit    tea.Msg
	}{
		{"normal", func(m Model) Model { return m }, key("q")},
		{"filter", func(m Model) Model { return step(m, tab()) }, key("q")},
		{"insert", func(m Model) Model { return step(m, key("i")) }, tea.KeyMsg{Type: tea.KeyCtrlC}},
		{"search", func(m Model) Model { return step(m, slash()) }, tea.KeyMsg{Type: tea.KeyCtrlC}},
		{"delete pending", func(m Model) Model { return step(m, key("d")) }, tea.KeyMsg{Type: tea.KeyCtrlC}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := filterModel("Buy milk")
			m.path = filepath.Join(t.TempDir(), "todo.txt")
			m = tt.prepare(step(m, key("9")))
			next, cmd := m.Update(tt.quit)
			m = next.(Model)
			if !m.autosave.quitting {
				t.Fatal("quit should wait for pending todos to be saved")
			}
			next, quit := m.Update(executeSave(t, cmd))
			m = next.(Model)
			checkSavedTodos(t, m)
			checkQuit(t, quit)
		})
	}
}

func TestQuitWaitsForActiveSaveThenFlushesLatestTodos(t *testing.T) {
	m := filterModel("Buy milk")
	m.path = filepath.Join(t.TempDir(), "todo.txt")
	m = step(m, key("1"))
	next, firstSave := m.Update(autosaveTickMsg{})
	m = step(next.(Model), key("9"))
	next, quit := m.Update(key("q"))
	m = next.(Model)
	if quit != nil || !m.autosave.quitting {
		t.Fatal("quit should wait for the running save")
	}
	m = step(m, key("0"))
	if m.todos[0].Priority != digitToPriority(9) {
		t.Fatal("quitting should keep the final state stable")
	}
	firstResult := executeSave(t, firstSave)
	next, finalSave := m.Update(firstResult)
	m = next.(Model)
	if !m.autosave.saving {
		t.Fatal("finishing the active write should start saving the latest todos")
	}
	m = step(m, firstResult)
	next, quit = m.Update(executeSave(t, finalSave))
	m = next.(Model)
	checkQuit(t, quit)
	checkSavedTodos(t, m)
}

func TestAutosaveRetriesFailureOnNextTick(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := filterModel("Buy milk")
	m.path = filepath.Join(blocked, "todo.txt")
	m = step(m, key("9"))
	m, saved := saveOnTick(t, m)
	if saved.err == nil || m.err == nil || !m.autosave.dirty {
		t.Fatal("failed saves should preserve the pending changes and report the error")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	m, saved = saveOnTick(t, m)
	if saved.err != nil || m.err != nil || m.autosave.dirty {
		t.Fatalf("next tick should retry successfully: %v", saved.err)
	}
	checkSavedTodos(t, m)
	checkHistory(t, m, []string{"Edit \"Buy milk\": Priority"})
}

func TestFailedFinalSaveKeepsAppOpen(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := filterModel("Buy milk")
	m.path = filepath.Join(blocked, "todo.txt")
	m = step(m, key("9"))
	next, save := m.Update(key("q"))
	m = next.(Model)
	next, quit := m.Update(executeSave(t, save))
	m = next.(Model)
	if quit != nil || m.autosave.quitting || !m.autosave.dirty || m.err == nil {
		t.Fatal("a failed final save should keep the app open with pending changes")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	next, save = m.Update(key("q"))
	m = next.(Model)
	next, quit = m.Update(executeSave(t, save))
	m = next.(Model)
	checkQuit(t, quit)
	checkSavedTodos(t, m)
}

func TestProgramQuitMessageFlushesPendingTodos(t *testing.T) {
	m := filterModel("Buy milk")
	m.path = filepath.Join(t.TempDir(), "todo.txt")
	m = step(m, key("9"))
	program := tea.NewProgram(m, tea.WithoutRenderer(), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutSignalHandler(), tea.WithFilter(FilterQuit))
	done := make(chan error, 1)
	go func() {
		_, err := program.Run()
		done <- err
	}()
	program.Send(tea.QuitMsg{})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		program.Kill()
		t.Fatal("program did not finish saving before quitting")
	}
	checkSavedTodos(t, m)
}

func TestSecondCtrlCForcesQuitInEveryMode(t *testing.T) {
	prepareModes := []struct {
		name    string
		prepare func(Model) Model
	}{
		{"normal", func(m Model) Model { return m }},
		{"filter", func(m Model) Model { return step(m, tab()) }},
		{"insert", func(m Model) Model { return step(m, key("i")) }},
		{"search", func(m Model) Model { return step(m, slash()) }},
		{"delete pending", func(m Model) Model { return step(m, key("d")) }},
	}
	for _, tt := range prepareModes {
		t.Run(tt.name, func(t *testing.T) {
			m := filterModel("Buy milk")
			m.path = filepath.Join(t.TempDir(), "todo.txt")
			m = tt.prepare(step(m, key("9")))
			next, save := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			m = next.(Model)
			if save == nil || !m.autosave.quitting || m.autosave.forceQuit {
				t.Fatal("first Ctrl+C should start saving before quitting")
			}
			if !strings.Contains(m.renderCommandLine(), "Exiting") {
				t.Fatal("exit status should replace the current mode in the footer")
			}
			next, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			m = next.(Model)
			checkQuit(t, quit)
			if msg := FilterQuit(m, quit()); msg != (tea.QuitMsg{}) {
				t.Fatalf("force quit was intercepted: %T", msg)
			}
			if _, err := os.Stat(m.path); !os.IsNotExist(err) {
				t.Fatalf("force quit should skip the pending save: %v", err)
			}
		})
	}
}

func TestForceQuitStopsWaitingForActiveSave(t *testing.T) {
	m := filterModel("Buy milk")
	m = step(m, key("1"))
	next, _ := m.Update(autosaveTickMsg{})
	m = step(next.(Model), key("9"))
	next, waiting := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m = next.(Model)
	if waiting != nil || !m.autosave.quitting || m.autosave.forceQuit {
		t.Fatal("first Ctrl+C should wait for the periodic save")
	}
	status := m.renderCommandLine()
	if !strings.Contains(status, "Exiting") || !strings.Contains(status, "^c") {
		t.Fatal("waiting for a save should show exit status and the force-quit shortcut")
	}
	next, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m = next.(Model)
	checkQuit(t, quit)
	if msg := FilterQuit(m, quit()); msg != (tea.QuitMsg{}) {
		t.Fatalf("force quit should bypass the active write: %T", msg)
	}
	for _, msg := range []tea.Msg{savedMsg{version: m.autosave.version}, autosaveTickMsg{}, key("0")} {
		next, cmd := m.Update(msg)
		m = next.(Model)
		if cmd != nil {
			t.Fatal("force quit should stop scheduling work")
		}
	}
}

func TestForceQuitAfterSaveFailure(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := filterModel("Buy milk")
	m.path = filepath.Join(blocked, "todo.txt")
	m = step(m, key("9"))
	next, save := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m = step(next.(Model), executeSave(t, save))
	if m.err == nil {
		t.Fatal("expected failed final save")
	}
	status := m.renderCommandLine()
	if !strings.Contains(status, "Exiting") || !strings.Contains(status, "^c") {
		t.Fatal("failed exit should keep the exit status and force-quit shortcut visible")
	}
	next, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m = next.(Model)
	checkQuit(t, quit)
	if msg := FilterQuit(m, quit()); msg != (tea.QuitMsg{}) {
		t.Fatalf("failed save should allow explicit force quit: %T", msg)
	}
}

func TestProgramSecondCtrlCForcesQuitWithFailedSave(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := filterModel("Buy milk")
	m.path = filepath.Join(blocked, "todo.txt")
	program := tea.NewProgram(m, tea.WithoutRenderer(), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutSignalHandler(), tea.WithFilter(FilterQuit))
	done := make(chan error, 1)
	go func() {
		_, err := program.Run()
		done <- err
	}()
	program.Send(key("9"))
	program.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	program.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		program.Kill()
		t.Fatal("program did not force quit")
	}
	data, err := os.ReadFile(blocked)
	if err != nil || string(data) != "blocked" {
		t.Fatalf("force quit should leave the saved file unchanged: %q, %v", data, err)
	}
}

func TestResumingEditingResetsQuitAttempt(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := filterModel("Buy milk")
	m.path = filepath.Join(blocked, "todo.txt")
	m = step(m, key("9"))
	next, save := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m = step(next.(Model), executeSave(t, save))
	m = step(m, key("i"))
	next, save = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m = next.(Model)
	if save == nil || m.autosave.forceQuit || !m.autosave.quitting {
		t.Fatal("Ctrl+C after resuming editing should try saving again")
	}
}

func TestCtrlQDoesNotForceQuit(t *testing.T) {
	m := step(filterModel("Buy milk"), key("9"))
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlQ})
	m = next.(Model)
	if cmd != nil || m.autosave.forceQuit || m.autosave.quitting {
		t.Fatal("Ctrl+Q should not force quit")
	}
}
