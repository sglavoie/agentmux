package sendform

import (
	"fmt"

	"github.com/rivo/uniseg"

	"github.com/sglavoie/agentmux/tui/layout"
	"github.com/sglavoie/agentmux/tui/textedit"
)

// Draft formats without its text, including inside a model or operation dump.
type Draft string

func (d Draft) String() string   { return fmt.Sprintf("sendform.Draft{bytes:%d}", len(d)) }
func (d Draft) GoString() string { return d.String() }

// Drafts is process-local storage. Formatting it never exposes prompt text.
// Pointer values keep recursive formatting of an enclosing model opaque too:
// fmt does not invoke String methods on a model's unexported fields.
type Drafts struct{ values map[string]*string }

func (d Drafts) String() string   { return fmt.Sprintf("sendform.Drafts{count:%d}", len(d.values)) }
func (d Drafts) GoString() string { return d.String() }
func (d Drafts) Get(id string) string {
	if value := d.values[id]; value != nil {
		return *value
	}
	return ""
}
func (d *Drafts) Put(id, text string) {
	if text == "" {
		delete(d.values, id)
		return
	}
	if d.values == nil {
		d.values = make(map[string]*string)
	}
	d.values[id] = &text
}

// ClearDraft discards both the draft and any text the yank key could restore.
func (s *State) ClearDraft() {
	s.Draft, s.Cursor, s.editor = "", 0, textedit.State{}
}

// Insert treats pasted control characters as text input, never as commands.
func (s *State) Insert(text string) {
	s.editor.Tail = len(s.Draft) - min(max(s.Cursor, 0), len(s.Draft))
	s.editor.Insert(&s.Draft, text, true)
	s.Cursor = s.editor.Position(s.Draft)
	s.Confirmed = false
}

// Edit handles only editor keys; the form owns submit, dismissal and focus.
func (s *State) Edit(key string, width int) bool {
	s.Cursor = min(max(s.Cursor, 0), len(s.Draft))
	switch key {
	case "ctrl+home":
		s.Cursor = 0
	case "ctrl+end":
		s.Cursor = len(s.Draft)
	case "up":
		s.moveVertical(-1, width)
	case "down":
		s.moveVertical(1, width)
	case "pgup":
		s.moveVertical(-editorLines, width)
	case "pgdown":
		s.moveVertical(editorLines, width)
	case "enter":
		s.Insert("\n")
	default:
		before := s.Draft
		s.editor.Tail = len(s.Draft) - s.Cursor
		if !s.editor.Edit(&s.Draft, key) {
			return false
		}
		s.Cursor = s.editor.Position(s.Draft)
		if s.Draft != before {
			s.Confirmed = false
		}
	}
	return true
}

type editorRow struct{ start, end int }

// Rows retain byte offsets while wrapping whole graphemes. One cell is reserved
// for the caret, including when it follows a full-width line.
// editorRows soft-wraps the draft between words: a row that would overflow
// breaks after its last space, and only a word wider than the row is broken
// inside. Rows stay contiguous byte ranges (the space ends the row it follows),
// so the caret arithmetic never has to account for characters that are not
// drawn.
func editorRows(text string, width int) []editorRow {
	width = max(1, width-1)
	rows := []editorRow{}
	start, cells := 0, 0
	// breakAt is the byte just past the last space in the current row, or -1.
	breakAt := -1
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		a, b := g.Positions()
		if g.Str() == "\n" {
			rows = append(rows, editorRow{start, a})
			start, cells, breakAt = b, 0, -1
			continue
		}
		w := layout.Width(g.Str())
		if cells > 0 && cells+w > width {
			if breakAt > start {
				rows = append(rows, editorRow{start, breakAt})
				start, cells = breakAt, layout.Width(text[breakAt:a])
			} else {
				rows = append(rows, editorRow{start, a})
				start, cells = a, 0
			}
			breakAt = -1
		}
		cells += w
		if g.Str() == " " {
			breakAt = b
		}
	}
	return append(rows, editorRow{start, len(text)})
}
func cursorRow(rows []editorRow, cursor int) int {
	for i := len(rows) - 1; i >= 0; i-- {
		if cursor >= rows[i].start {
			return i
		}
	}
	return 0
}
func (s *State) moveVertical(delta, width int) {
	rows := editorRows(s.Draft, width)
	current := cursorRow(rows, s.Cursor)
	column := layout.Width(s.Draft[rows[current].start:s.Cursor])
	target := min(max(current+delta, 0), len(rows)-1)
	row := rows[target]
	s.Cursor = row.start
	g := uniseg.NewGraphemes(s.Draft[row.start:row.end])
	cells := 0
	for g.Next() {
		cells += layout.Width(g.Str())
		if cells > column {
			break
		}
		_, end := g.Positions()
		s.Cursor = row.start + end
	}
	// A soft-wrap boundary belongs to the next row. Keep an upward move
	// on its intended row even when that row is shorter than the source.
	if target+1 < len(rows) && s.Cursor == rows[target+1].start && s.Cursor > row.start {
		s.Edit("left", width)
	}
}
