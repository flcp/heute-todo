// Package ui implements the Bubble Tea model, update loop and view for the
// heute todo TUI.
package ui

import (
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/flcp/heute-todo/internal/config"
	"github.com/flcp/heute-todo/internal/store"
	"github.com/flcp/heute-todo/internal/todotxt"
)

// mode is the editor's modal state.
type mode int

const (
	modeNormal mode = iota
	modeInsert
)

// sortMode controls how todos are ordered in the list view.
type sortMode int

const (
	sortFree      sortMode = iota // file order
	sortPriority                  // priority order (A first, unprioritized last)
	sortName                      // alphabetical by description
	sortModeCount                 // sentinel: total number of sort modes
)

// Model is the root Bubble Tea model.
type Model struct {
	path   string
	todos  []todotxt.Todo
	mode   mode
	sort   sortMode
	width  int // terminal width, used to lay out the header panels
	height int // terminal height, used to pin the command line to the bottom

	normalState normalState
	editState   editState
	filter      filterState
	search      searchState

	theme   string // active palette name, persisted to config
	cfgPath string // todo path recorded in the config (the remembered default)

	styles Styles // active theme's rendered styles

	undo     undoState      // undo/redo history of the todo list
	history  []historyEntry // recent actions for this session, newest first
	autosave autosaveState

	err error // last autosave error, shown in the footer
}

// undoState holds the todo-list history. undo stacks hold past states (most
// recent on top); redo stacks hold states undone away (ready to reapply). Any
// fresh change clears redo, so forward history is severed once you edit after
// undoing.
type undoState struct {
	undoStack []undoSnapshot
	redoStack []undoSnapshot
}

// undoSnapshot pairs a todo state with the action that changes it.
type undoSnapshot struct {
	todos   []todotxt.Todo
	entries []historyEntry
}

// normalState holds state used while navigating in normal mode.
type normalState struct {
	cursorPosition int
	pendingDelete  bool // armed by the first d of a dd delete
}

// filterFocus identifies where keyboard input is directed: the todo list or one
// of the header filter boxes.
type filterFocus int

const (
	focusList filterFocus = iota
	focusProjects
	focusContexts
)

// filterState holds the project/context filter selections and which box (if any)
// currently has focus. Deselected keys are stored (rather than selected ones) so
// that newly-added tags default to visible ("all selected"). The empty-string
// key "" represents the "(none)" row: untagged todos.
type filterState struct {
	focus         filterFocus
	projectCursor int
	contextCursor int
	offProjects   map[string]bool
	offContexts   map[string]bool
	hideDone      bool // hide completed tasks from the list
}

// searchState holds the free-text search. The input's value is the query; it is
// kept even after the cursor returns to the list (Enter), so the filter stays
// applied and reopening search (/) prefills the previous text. typing reports
// whether the search bar currently has focus. Escape clears the query entirely.
// The search filter is independent of the project/context filter: opening,
// typing, or clearing a search never touches the filter selections.
type searchState struct {
	input  textinput.Model
	typing bool
}

// editField identifies a field in the detail panel that edit mode can jump the
// cursor to with Tab.
type editField int

const (
	fieldTitle editField = iota
	fieldPriority
	fieldProject
	fieldContext
	fieldDue
	fieldDetails
)

// editFieldOrder is the Tab cycle through the detail panel's editable fields.
// Created/Done dates are shown but are read-only and skipped.
var editFieldOrder = []editField{fieldTitle, fieldPriority, fieldProject, fieldContext, fieldDue, fieldDetails}

// advanceField returns the field after (forward) or before f in editFieldOrder,
// wrapping around the ends.
func advanceField(f editField, forward bool) editField {
	i := int(f)
	n := len(editFieldOrder)
	if forward {
		return editFieldOrder[(i+1)%n]
	}
	return editFieldOrder[(i-1+n)%n]
}

// editState holds state used while adding or editing a todo in insert mode.
type editState struct {
	input        textinput.Model
	insertAt     int       // index a newly added todo lands at
	isAddingItem bool      // add a new todo rather than replacing the selected one
	field        editField // field the Tab cursor currently targets
}

// New creates a Model backed by the todo.txt file at path, loading any existing
// todos.
func New(path string) (Model, error) {
	todos, err := store.Load(path)
	if err != nil {
		return Model{}, err
	}
	return Model{
		path:      path,
		cfgPath:   path,
		todos:     todos,
		theme:     DefaultTheme,
		editState: editState{input: newInput()},
		search:    searchState{input: newSearchInput()},
		styles:    buildStylesWithPalette(paletteFor(DefaultTheme)),
	}, nil
}

// WithTheme returns a copy of the model styled with the named theme, falling
// back to Nord when the name is not registered.
func (m Model) WithTheme(name string) Model {
	m.theme = name
	m.styles = buildStylesWithPalette(paletteFor(name))
	return m
}

// WithConfig applies persisted preferences (sort, done visibility, theme) to the
// model and records the config's todo path so later saves keep the same default.
func (m Model) WithConfig(cfg config.Config) Model {
	m.sort = parseSortMode(cfg.Sort)
	m.filter.hideDone = !cfg.ShowDone
	m.cfgPath = cfg.Path
	return m.WithTheme(cfg.Theme)
}

// toConfig snapshots the model's persistable preferences.
func (m Model) toConfig() config.Config {
	return config.Config{
		Path:     m.cfgPath,
		Sort:     sortModeName(m.sort),
		ShowDone: !m.filter.hideDone,
		Theme:    m.theme,
	}
}

// sortModeName / parseSortMode convert between the sortMode enum and its
// persisted string form.
func sortModeName(s sortMode) string {
	switch s {
	case sortPriority:
		return "priority"
	case sortName:
		return "name"
	default:
		return "file"
	}
}

func parseSortMode(s string) sortMode {
	switch s {
	case "priority":
		return sortPriority
	case "name":
		return sortName
	default:
		return sortFree
	}
}

// newInput builds the textinput used to add and edit todos in insert mode.
func newInput() textinput.Model {
	ti := textinput.New()
	ti.Prompt = "› "
	ti.Placeholder = "(A) Buy milk +errands @home due:2026-09-20"
	return ti
}

// newSearchInput builds the textinput used for the / free-text search.
func newSearchInput() textinput.Model {
	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "search…"
	return ti
}

// displayIndices returns a slice mapping display-position → m.todos index, in
// the active sort order and with the project/context filter applied.
func (m Model) displayIndices() []int {
	var order []int
	switch m.sort {
	case sortPriority:
		order = todotxt.SortIndicesByPriority(m.todos)
	case sortName:
		order = todotxt.SortIndicesByName(m.todos)
	default:
		order = make([]int, len(m.todos))
		for i := range order {
			order[i] = i
		}
	}
	filtered := order[:0:0]
	query := m.search.input.Value()
	for _, i := range order {
		if m.passesFilter(m.todos[i]) && matchesSearch(m.todos[i], query) {
			filtered = append(filtered, i)
		}
	}
	return filtered
}

// searchActive reports whether a non-empty search query is currently narrowing
// the list.
func (m Model) searchActive() bool {
	return strings.TrimSpace(m.search.input.Value()) != ""
}

// matchesSearch reports whether t matches query. The query is split on spaces
// into fragments; the todo matches only when its full serialized line (every
// field: completion, priority, dates, description with +projects, @contexts and
// key:value tags) contains every fragment, case-insensitively. An empty query
// matches everything.
func matchesSearch(t todotxt.Todo, query string) bool {
	fragments := strings.Fields(query)
	if len(fragments) == 0 {
		return true
	}
	hay := strings.ToLower(t.String())
	for _, frag := range fragments {
		if !strings.Contains(hay, strings.ToLower(frag)) {
			return false
		}
	}
	return true
}

// visibleCount is the number of todos currently shown after filtering.
func (m Model) visibleCount() int {
	return len(m.displayIndices())
}

// noneKey is the internal key for the "(none)" filter row: todos with no tag in
// that dimension.
const noneKey = ""

// projectKeys returns the filter rows for projects: the "(none)" key followed by
// the sorted unique +projects present across all todos.
func (m Model) projectKeys() []string {
	return tagKeys(m.todos, func(t todotxt.Todo) []string { return t.Projects })
}

// contextKeys returns the filter rows for contexts: the "(none)" key followed by
// the sorted unique @contexts present across all todos.
func (m Model) contextKeys() []string {
	return tagKeys(m.todos, func(t todotxt.Todo) []string { return t.Contexts })
}

// tagKeys collects the sorted unique tags produced by tagsOf, prefixed with the
// "(none)" key.
func tagKeys(todos []todotxt.Todo, tagsOf func(todotxt.Todo) []string) []string {
	set := map[string]bool{}
	for _, t := range todos {
		for _, tag := range tagsOf(t) {
			set[tag] = true
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return append([]string{noneKey}, names...)
}

// passesFilter reports whether t survives both the project and context filters.
// A dimension passes when any of the todo's keys in that dimension (its tags, or
// the "(none)" key when it has none) is currently selected.
func (m Model) passesFilter(t todotxt.Todo) bool {
	if m.filter.hideDone && t.Done {
		return false
	}
	return passesDimension(t.Projects, m.filter.offProjects) &&
		passesDimension(t.Contexts, m.filter.offContexts)
}

func passesDimension(tags []string, off map[string]bool) bool {
	if len(tags) == 0 {
		return !off[noneKey]
	}
	for _, tag := range tags {
		if !off[tag] {
			return true
		}
	}
	return false
}

// cursorSourceIndex returns the m.todos index for the item under the cursor.
func (m Model) cursorSourceIndex() int {
	if len(m.todos) == 0 {
		return 0
	}
	indices := m.displayIndices()
	if m.normalState.cursorPosition >= len(indices) {
		return 0
	}
	return indices[m.normalState.cursorPosition]
}

// displayIndexOf returns the display position for the given m.todos source index.
func (m Model) displayIndexOf(sourceIdx int) int {
	for dispIdx, srcIdx := range m.displayIndices() {
		if srcIdx == sourceIdx {
			return dispIdx
		}
	}
	return 0
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return m.autosaveTickCmd()
}
