package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/flcp/heute-todo/internal/todotxt"
)

func historyLines(m Model) []string {
	lines := make([]string, len(m.history))
	for i, entry := range m.history {
		lines[i] = entry.line(0)
	}
	return lines
}

func checkHistory(t *testing.T, m Model, want []string) {
	t.Helper()
	if got := historyLines(m); !slices.Equal(got, want) {
		t.Fatalf("history = %q, want %q", got, want)
	}
}

func historyEdit(m Model, value string) Model {
	m = step(m, key("i"))
	m.editState.input.SetValue(value)
	return step(m, enter())
}

func TestHistoryMutationsAndUndoRedo(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
		apply func(Model) Model
		want  []string
	}{
		{
			name: "add",
			apply: func(m Model) Model {
				m = step(m, key("o"))
				m.editState.input.SetValue("(A) Buy milk +home @shop")
				return step(m, enter())
			},
			want: []string{"Add \"Buy milk\""},
		},
		{
			name: "summary and priority", lines: []string{"Buy milk"},
			apply: func(m Model) Model { return historyEdit(m, "(A) Call Bob") },
			want:  []string{"Edit \"Call Bob\": Summary", "Edit \"Call Bob\": Priority"},
		},
		{
			name: "URL in summary", lines: []string{"Read https://example.com"},
			apply: func(m Model) Model { return historyEdit(m, "Read https://example.org") },
			want:  []string{"Edit \"Read https://example.org\": Summary"},
		},
		{
			name: "project only", lines: []string{"Buy milk +home"},
			apply: func(m Model) Model { return historyEdit(m, "Buy milk +errands") },
			want:  []string{"Edit \"Buy milk\": Project"},
		},
		{
			name: "context and metadata", lines: []string{"Buy milk"},
			apply: func(m Model) Model {
				return historyEdit(m, "Buy milk @shop due:2026-12-19 details:\"Oat milk\" estimate:2")
			},
			want: []string{
				"Edit \"Buy milk\": Context", "Edit \"Buy milk\": Due date",
				"Edit \"Buy milk\": Details", "Edit \"Buy milk\": Estimate",
			},
		},
		{
			name: "remove fields", lines: []string{"(A) Buy milk +home @shop due:2026-12-19 details:\"\""},
			apply: func(m Model) Model { return historyEdit(m, "Buy milk") },
			want: []string{
				"Edit \"Buy milk\": Priority", "Edit \"Buy milk\": Project",
				"Edit \"Buy milk\": Context", "Edit \"Buy milk\": Due date", "Edit \"Buy milk\": Details",
			},
		},
		{
			name: "dates", lines: []string{"x 2026-12-17 2026-12-01 Buy milk"},
			apply: func(m Model) Model { return historyEdit(m, "x 2026-12-18 2026-12-02 Buy milk") },
			want:  []string{"Edit \"Buy milk\": Created", "Edit \"Buy milk\": Done date"},
		},
		{
			name: "priority shortcut", lines: []string{"Buy milk"},
			apply: func(m Model) Model { return step(m, key("9")) },
			want:  []string{"Edit \"Buy milk\": Priority"},
		},
		{
			name: "priority adjustment", lines: []string{"Buy milk"},
			apply: func(m Model) Model { m.sort = sortPriority; return step(m, key("J")) },
			want:  []string{"Edit \"Buy milk\": Priority"},
		},
		{
			name: "complete", lines: []string{"Buy milk"},
			apply: func(m Model) Model { return step(m, key(" ")) },
			want:  []string{"Edit \"Buy milk\": Status"},
		},
		{
			name: "reopen", lines: []string{"x 2026-12-17 Buy milk"},
			apply: func(m Model) Model { return step(m, key(" ")) },
			want:  []string{"Edit \"Buy milk\": Status"},
		},
		{
			name: "delete", lines: []string{"Buy milk"},
			apply: func(m Model) Model { return step(step(m, key("d")), key("d")) },
			want:  []string{"Delete \"Buy milk\""},
		},
		{
			name: "reorder", lines: []string{"Buy milk", "Call Bob"},
			apply: func(m Model) Model { return step(m, key("J")) },
			want:  []string{"Edit \"Buy milk\": Order"},
		},
		{
			name: "formatting", lines: []string{"Buy milk +home @shop"},
			apply: func(m Model) Model { return historyEdit(m, "+home Buy milk @shop") },
			want:  []string{"Edit \"Buy milk\": Formatting"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := filterModel(tt.lines...)
			before := todotxt.ToStringList(m.todos)
			m = tt.apply(m)
			checkHistory(t, m, tt.want)
			after := todotxt.ToStringList(m.todos)

			m = step(m, key("u"))
			if got := todotxt.ToStringList(m.todos); got != before {
				t.Fatalf("undo restored %q, want %q", got, before)
			}
			var undone []string
			for _, line := range tt.want {
				undone = append(undone, "Undo "+line)
			}
			undone = append(undone, tt.want...)
			checkHistory(t, m, undone)

			m = step(m, ctrlR())
			if got := todotxt.ToStringList(m.todos); got != after {
				t.Fatalf("redo restored %q, want %q", got, after)
			}
			var redone []string
			for _, line := range tt.want {
				redone = append(redone, "Redo "+line)
			}
			checkHistory(t, m, append(redone, undone...))
		})
	}
}

func TestHistoryNoopsAndViewChanges(t *testing.T) {
	tests := []struct {
		name  string
		apply func(Model) Model
	}{
		{"unchanged edit", func(m Model) Model { return historyEdit(m, "(B) Buy milk") }},
		{"blank add", func(m Model) Model { return step(step(m, key("o")), enter()) }},
		{"canceled add", func(m Model) Model { return step(step(step(m, key("o")), key("discard")), esc()) }},
		{"canceled edit", func(m Model) Model { return step(step(step(m, key("i")), key("discard")), esc()) }},
		{"canceled delete", func(m Model) Model { return step(step(m, key("d")), esc()) }},
		{"unchanged priority", func(m Model) Model { return step(m, key("0")) }},
		{"clamped priority", func(m Model) Model { m.sort = sortPriority; return step(m, key("K")) }},
		{"boundary reorder", func(m Model) Model { return step(m, key("J")) }},
		{"empty undo", func(m Model) Model { return step(m, key("u")) }},
		{"empty redo", func(m Model) Model { return step(m, ctrlR()) }},
		{"view changes", func(m Model) Model {
			for _, msg := range []tea.Msg{
				key("j"), key("G"), key("s"), key("z"), slash(), key("milk"), enter(), esc(),
				tab(), key(" "), tab(), key(" "), esc(), tea.WindowSizeMsg{Width: 80, Height: 20},
			} {
				m = step(m, msg)
			}
			return m.WithTheme("default")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.apply(filterModel("(B) Buy milk"))
			checkHistory(t, m, nil)
			if got := todotxt.ToStringList(m.todos); got != "(B) Buy milk\n" {
				t.Fatalf("todos = %q", got)
			}
			if len(m.undo.undoStack) != 0 {
				t.Fatal("no-op should not push an undo snapshot")
			}
		})
	}
}

func TestHistoryUnchangedEditPreservesRedo(t *testing.T) {
	m := historyEdit(filterModel("Buy milk"), "(A) Buy milk")
	m = step(m, key("u"))
	previous := historyLines(m)
	m = step(m, key("i"))
	next, cmd := m.Update(enter())
	m = next.(Model)
	if cmd != nil {
		t.Fatal("unchanged edit should not autosave")
	}
	checkHistory(t, m, previous)
	m = step(m, ctrlR())
	if m.todos[0].Priority != 'A' || m.history[0].line(0) != "Redo Edit \"Buy milk\": Priority" {
		t.Fatalf("redo was lost after unchanged edit: %v", historyLines(m))
	}
}

func TestHistoryEmptyFilteredListHasNoMutations(t *testing.T) {
	m := filterModel("Buy milk")
	m.search.input.SetValue("no matching todo")
	for _, msg := range []tea.Msg{key("i"), enter(), key("a"), key("0"), key(" "), key("J"), key("K"), key("d"), key("d")} {
		m = step(m, msg)
	}
	checkHistory(t, m, nil)
	if got := todotxt.ToStringList(m.todos); got != "Buy milk\n" {
		t.Fatalf("hidden todo changed: %q", got)
	}
}

func TestHistoryRetentionAndOlderUndoLabels(t *testing.T) {
	m := filterModel()
	for i := 0; i < 25; i++ {
		previous := m
		previousHistory := historyLines(previous)
		m = step(m, key("o"))
		m.editState.input.SetValue(fmt.Sprintf("Task %02d", i))
		m = step(m, enter())
		checkHistory(t, previous, previousHistory)
	}
	if len(m.history) != 20 || m.history[0].line(0) != "Add \"Task 24\"" || m.history[19].line(0) != "Add \"Task 05\"" {
		t.Fatalf("retained history = %v", historyLines(m))
	}
	for i := 0; i < 25; i++ {
		m = step(m, key("u"))
	}
	if len(m.todos) != 0 || m.history[0].line(0) != "Undo Add \"Task 00\"" {
		t.Fatalf("oldest undo = %v", historyLines(m))
	}
	m = step(m, ctrlR())
	if len(m.todos) != 1 || m.history[0].line(0) != "Redo Add \"Task 00\"" {
		t.Fatalf("oldest redo = %v", historyLines(m))
	}
}

func TestHistorySnapshotsRenamedAndDeletedTitles(t *testing.T) {
	m := filterModel()
	m = step(m, key("o"))
	m.editState.input.SetValue("Buy milk")
	m = step(m, enter())
	renamed := m.todos[0]
	renamed.Description = "Call Bob"
	m = historyEdit(m, renamed.String())
	m = step(step(m, key("d")), key("d"))
	checkHistory(t, m, []string{
		"Delete \"Call Bob\"", "Edit \"Call Bob\": Summary", "Add \"Buy milk\"",
	})
}

func TestHistoryUnicodeAndNarrowPane(t *testing.T) {
	entry := newHistoryEntry("Edit", todotxt.Todo{Description: strings.Repeat("界", 20)}, "Priority")
	if !utf8.ValidString(entry.title) || ansi.StringWidth(entry.title) > 30 || !strings.HasSuffix(entry.title, "…") {
		t.Fatalf("truncated title = %q", entry.title)
	}
	entry.action = "Undo Edit"
	line := entry.line(38)
	if ansi.StringWidth(line) > 38 || !strings.HasSuffix(line, ": Priority") || !strings.HasPrefix(line, "Undo Edit \"") {
		t.Fatalf("narrow history line = %q", line)
	}
	entry.title = "Buy \"milk\"\t\n"
	if line := entry.line(0); strings.ContainsAny(line, "\t\n") {
		t.Fatalf("unescaped title = %q", line)
	}
}

func TestHistorySessionAndSaveCallbacks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "todo.txt")
	m, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	m = step(m, key("o"))
	m.editState.input.SetValue("Buy milk")
	next, cmd := m.Update(enter())
	m = next.(Model)
	checkHistory(t, m, []string{"Add \"Buy milk\""})
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("recording history wrote files: %v, %v", files, err)
	}
	if cmd == nil {
		t.Fatal("add should autosave")
	}
	msg := cmd()
	if saved := msg.(savedMsg); saved.err != nil {
		t.Fatal(saved.err)
	}
	m = step(step(m, msg), msg)
	checkHistory(t, m, []string{"Add \"Buy milk\""})
	files, err = os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "todo.txt" {
		t.Fatalf("saved files = %v, %v", files, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "Add") {
		t.Fatalf("todo file contains history: %q, %v", data, err)
	}
	restarted, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	checkHistory(t, restarted, nil)
	if len(restarted.todos) != 1 {
		t.Fatal("restart should load the saved todo")
	}
}

func TestHistorySaveFailureKeepsAppliedChange(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := filterModel("Buy milk")
	m.path = filepath.Join(blocked, "todo.txt")
	next, cmd := m.Update(key("9"))
	m = next.(Model)
	m = step(m, cmd())
	checkHistory(t, m, []string{"Edit \"Buy milk\": Priority"})
	if m.err == nil || m.todos[0].Priority != digitToPriority(9) {
		t.Fatal("save failure should preserve the applied change and report the error")
	}
}

func TestHistoryHeaderFitsAndKeepsExistingFocusCycle(t *testing.T) {
	m := filterModel("Buy milk details:\"" + strings.Repeat("long details ", 50) + "\"").WithTheme("nord")
	for _, digit := range []string{"1", "2", "3", "4", "5", "6"} {
		m = step(m, key(digit))
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 24}, {Width: 80, Height: 16}, {Width: 80, Height: 20}, {Width: 80, Height: 24}, {Width: 100, Height: 24}, {Width: 140, Height: 24}} {
		m = step(m, size)
		out := m.View()
		if lipgloss.Height(out) > size.Height || lipgloss.Width(out) > size.Width {
			t.Fatalf("view is %dx%d, terminal is %dx%d:\n%s", lipgloss.Width(out), lipgloss.Height(out), size.Width, size.Height, out)
		}
		if !strings.Contains(m.renderHeader(), "History") {
			t.Fatalf("history missing from header in %dx%d terminal:\n%s", size.Width, size.Height, out)
		}
		if size.Width >= 80 && !strings.Contains(out, "Edit \"Buy milk\": Priority") {
			t.Fatalf("recent history missing in %dx%d terminal:\n%s", size.Width, size.Height, out)
		}
		if size.Width >= 80 && strings.Count(out, "Edit \"Buy milk\": Priority") != 5 {
			t.Fatalf("expected five recent entries in %dx%d terminal:\n%s", size.Width, size.Height, out)
		}
	}
	previous := historyLines(m)
	for _, want := range []filterFocus{focusProjects, focusContexts, focusList} {
		m = step(m, tab())
		if m.filter.focus != want {
			t.Fatalf("focus = %v, want %v", m.filter.focus, want)
		}
	}
	checkHistory(t, m, previous)
	if out := filterModel().WithTheme("nord").renderHistory(3, 38); !strings.Contains(out, "(no changes yet)") {
		t.Fatalf("empty history = %q", out)
	}
}

func TestHistoryHeaderPositionAndDetailSpace(t *testing.T) {
	m := filterModel("Buy milk +errands @shop due:2026-12-19 details:\"Oat milk\"").WithTheme("nord")
	m = step(m, key("9"))
	m.width = 140
	header := m.renderHeader()
	contexts := strings.Index(header, "contexts")
	history := strings.Index(header, "History")
	view := strings.Index(header, "view")
	if contexts < 0 || history <= contexts || view <= history {
		t.Fatalf("history should appear between contexts and view:\n%s", header)
	}
	body := m.renderBody(12)
	if strings.Contains(body, "History") || !strings.Contains(body, "Oat milk") {
		t.Fatalf("detail area should have its full height:\n%s", body)
	}
}
