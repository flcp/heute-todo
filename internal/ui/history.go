package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/flcp/heute-todo/internal/todotxt"
)

const (
	historyLimit      = 20
	historyTitleWidth = 30
)

// historyEntry captures the action and title at the time of the change.
type historyEntry struct {
	action string
	title  string
	field  string
}

func newHistoryEntry(action string, todo todotxt.Todo, field string) historyEntry {
	return historyEntry{
		action: action,
		title:  ansi.Truncate(detailTitle(todo), historyTitleWidth, "…"),
		field:  field,
	}
}

// line fits the title around the action and field so the field remains visible
// in narrow panes. Quoting also escapes control characters in todo text.
func (e historyEntry) line(width int) string {
	suffix := ""
	if e.field != "" {
		suffix = ": " + e.field
	}
	title := strconv.Quote(e.title)
	if width > 0 {
		available := max(0, width-ansi.StringWidth(e.action+" \"\""+suffix))
		title = "\"" + ansi.Truncate(title[1:len(title)-1], available, "…") + "\""
		return ansi.Truncate(e.action+" "+title+suffix, width, "…")
	}
	return e.action + " " + title + suffix
}

// recordHistory prepends a batch in field order without sharing the backing
// slice with previous model values or undo metadata.
func (m *Model) recordHistory(entries []historyEntry, prefix string) {
	if len(entries) == 0 {
		return
	}
	count := min(historyLimit, len(entries)+len(m.history))
	history := make([]historyEntry, count)
	n := copy(history, entries)
	for i := 0; i < n; i++ {
		history[i].action = prefix + history[i].action
	}
	copy(history[n:], m.history)
	m.history = history
}

// editHistory compares displayed fields independently of the raw description,
// which also contains project, context, and metadata tokens.
func editHistory(before, after todotxt.Todo) []historyEntry {
	beforeTitle, beforeMeta := splitDescription(before.Description)
	afterTitle, afterMeta := splitDescription(after.Description)
	fields := []struct {
		name    string
		changed bool
	}{
		{"Summary", beforeTitle != afterTitle},
		{"Priority", before.Priority != after.Priority},
		{"Project", !slices.Equal(before.Projects, after.Projects)},
		{"Context", !slices.Equal(before.Contexts, after.Contexts)},
		{"Due date", tagChanged(before, after, "due")},
		{"Details", tagChanged(before, after, "details")},
		{"Status", before.Done != after.Done},
		{"Created", historyDate(before.CreatedAt) != historyDate(after.CreatedAt)},
		// A completion toggle already describes its automatically stamped date.
		{"Done date", before.Done == after.Done && historyDate(before.CompletedAt) != historyDate(after.CompletedAt)},
	}
	var entries []historyEntry
	for _, field := range fields {
		if field.changed {
			entries = append(entries, newHistoryEntry("Edit", after, field.name))
		}
	}

	keys := make(map[string]bool)
	for _, meta := range []string{beforeMeta, afterMeta} {
		for _, token := range todotxt.Fields(meta) {
			if isKeyValue(token) {
				k, _, _ := strings.Cut(token, ":")
				keys[k] = true
			}
		}
	}
	var changedTags []string
	for k := range keys {
		if k != "due" && k != "details" && tagChanged(before, after, k) {
			changedTags = append(changedTags, k)
		}
	}
	slices.Sort(changedTags)
	for _, k := range changedTags {
		label := []rune(k)
		label[0] = unicode.ToUpper(label[0])
		entries = append(entries, newHistoryEntry("Edit", after, string(label)))
	}

	// Token ordering or whitespace can change the stored line while every
	// displayed field stays the same. Keep those mutations visible as well.
	if len(entries) == 0 && before.String() != after.String() {
		entries = append(entries, newHistoryEntry("Edit", after, "Formatting"))
	}
	return entries
}

func tagChanged(before, after todotxt.Todo, key string) bool {
	oldValue, oldPresent := before.Tags[key]
	newValue, newPresent := after.Tags[key]
	return oldPresent != newPresent || oldValue != newValue
}

func historyDate(date *time.Time) string {
	if date == nil {
		return ""
	}
	return date.Format(todotxt.DateLayout)
}

func (m Model) renderHistory(maxRows, width int) string {
	lines := []string{m.styles.FilterTitle.Render(ansi.Truncate("History", width, "…"))}
	if len(m.history) == 0 {
		lines = append(lines, m.styles.Empty.Render(ansi.Truncate("(no changes yet)", width, "…")))
	} else {
		for _, entry := range m.history[:min(len(m.history), max(0, maxRows-1))] {
			lines = append(lines, entry.line(width))
		}
	}
	return strings.Join(lines, "\n")
}
