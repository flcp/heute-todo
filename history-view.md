# History view — implementation draft

Add a compact, read-only history pane of recent todo changes. This is guidance for a
trusted implementation agent: inspect the current code first and adapt file
placement, UI layout, and suggested defaults as the app evolves. Preserve the
recording rules, entry format, in-memory-only storage, and non-interactive
pane behavior below.

## Behavior

- Record every applied todo mutation: add, edit any field, delete,
  complete/reopen, manual reordering, and undo/redo.
- Exclude filters, search, sort-mode changes, visibility, navigation, and theme.
  Manual reordering changes stored todo order;
  choosing a display sort mode does not.
- Record changes when applied, never on individual keystrokes. Canceled edits,
  invalid input, unchanged values, and other no-ops produce no entries.
- Keep history independent of undo/redo stacks. Undo/redo append clearly
  labeled entries, such as `Undo Edit "Buy milk": Priority`, without removing
  earlier entries.

## Entry format

```text
Add "I have to clean up ..."
Edit "I have to clean up ...": Summary
Edit "I have to clean up ...": Priority
Delete "I have to clean up ..."
```

- Use the human-readable title without todo.txt metadata. Truncate to about
  30 characters, including an ellipsis when needed; handle Unicode safely.
- Snapshot the title when recording: use the resulting title for add/edit and
  the previous title for delete. Later renames must not alter older entries.
- Show only field names after the colon, never old/new values. Use `Summary`
  for the title, plus labels such as `Priority`, `Project`, `Context`,
  `Due date`, `Details`, `Status`, and `Order`. Cover dates and other metadata
  too, using readable field names.
- For an edit affecting multiple fields, emit one row per changed field in a
  consistent order. Detect actual field differences so changing a tag does
  not also appear as a Summary edit. Add/delete need only their single row.

## Suggested implementation

- Keep history only in memory for the current app session; never write it to
  disk or restore it on startup. Each launch starts with an empty history.
  Retain the latest 20 entries, newest first; the entry limit is adjustable.
- Render a passive History pane alongside the existing UI. It never takes
  focus and has no selection, navigation, scrolling, shortcuts, or actions
  to restore earlier states. Show the newest entries that fit, with an empty
  state when needed. Fit the existing theme and small terminal sizes.
- Start with `internal/ui/model.go`, mutation handlers in `update.go`, and
  rendering in `view.go`. Reuse title extraction and centralize history
  recording/field comparison. Capture deleted titles before removal.
- Record applied model changes once; autosave callbacks must not duplicate
  entries. Preserve todo save-error feedback and handle empty history gracefully.
- Document the read-only history pane in README.

## Verification

Cover mutation types, multiple-field edits, no-ops and excluded UI actions,
undo/redo, retention, deleted/renamed titles, and Unicode truncation. Verify
that each launch starts with empty history and that history causes no disk
writes. Confirm the pane never takes focus and existing navigation and
undo/redo still work. Run `go test ./...` and manually check the history pane
in a small terminal.
