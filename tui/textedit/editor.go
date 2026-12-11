// Package textedit implements the line-editing keys shared by dashboard prompts.
package textedit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// State keeps a byte cursor and the last text killed in this field.
// Indirection keeps killed text out of enclosing model dumps.
type State struct {
	Tail   int // Bytes after the caret. The zero value edits at the end of prefilled text.
	killed *string
}

func (s State) Position(text string) int { return len(text) - min(max(0, s.Tail), len(text)) }

func (s *State) Insert(value *string, text string, multiline bool) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || !multiline && (r == '\n' || r == '\u2028' || r == '\u2029'):
			return ' '
		case r != '\n' && unicode.IsControl(r):
			return -1
		default:
			return r
		}
	}, text)
	at := s.Position(*value)
	s.replace(value, at, at, text)
}

func (s *State) replace(value *string, start, end int, text string) {
	s.Tail = len(*value) - end
	*value = (*value)[:start] + text + (*value)[end:]
	at := start + len(text)
	if at > 0 && at < len(*value) && ((*value)[at-1] >= utf8.RuneSelf || (*value)[at] >= utf8.RuneSelf) {
		g := uniseg.NewGraphemes(*value)
		for g.Next() {
			_, end := g.Positions()
			if end >= at {
				s.Tail = len(*value) - end
				break
			}
		}
	}
}

func previous(text string, cursor int) int {
	g := uniseg.NewGraphemes(text[:cursor])
	start := 0
	for g.Next() {
		start, _ = g.Positions()
	}
	return start
}

func next(text string, cursor int) int {
	cluster, _, _, _ := uniseg.FirstGraphemeClusterInString(text[cursor:], -1)
	return cursor + len(cluster)
}

func wordChar(cluster string) bool {
	r, _ := utf8.DecodeRuneInString(cluster)
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func previousWord(text string, whitespaceOnly bool) int {
	g := uniseg.NewGraphemes(text)
	start, inWord := 0, false
	for g.Next() {
		word := wordChar(g.Str())
		if whitespaceOnly {
			word = strings.TrimSpace(g.Str()) != ""
		}
		if word && !inWord {
			start, _ = g.Positions()
		}
		inWord = word
	}
	return start
}

func nextWord(text string) int {
	g := uniseg.NewGraphemes(text)
	inWord := false
	for g.Next() {
		word := wordChar(g.Str())
		if inWord && !word {
			start, _ := g.Positions()
			return start
		}
		inWord = word
	}
	return len(text)
}

// Edit handles horizontal motion, deletion and yank. The caller owns focus,
// submission, and vertical movement through wrapped rows.
func (s *State) Edit(value *string, key string) bool {
	text, at := *value, s.Position(*value)
	start, end := at, at
	switch key {
	case "left", "ctrl+b":
		s.Tail = len(text) - previous(text, at)
	case "right", "ctrl+f":
		s.Tail = len(text) - next(text, at)
	case "home", "ctrl+a", "ctrl+u":
		start = strings.LastIndexByte(text[:at], '\n') + 1
		if key != "ctrl+u" {
			s.Tail = len(text) - start
			return true
		}
	case "end", "ctrl+e", "ctrl+k":
		end = len(text)
		if n := strings.IndexByte(text[at:], '\n'); n >= 0 {
			end = at + n
		}
		if key != "ctrl+k" {
			s.Tail = len(text) - end
			return true
		}
		if at == end && end < len(text) {
			end++
		}
	case "alt+b", "ctrl+left", "alt+left":
		s.Tail = len(text) - previousWord(text[:at], false)
	case "alt+f", "ctrl+right", "alt+right":
		s.Tail = len(text[at:]) - nextWord(text[at:])
	case "backspace", "ctrl+h":
		s.replace(value, previous(text, at), at, "")
	case "delete", "ctrl+d":
		s.replace(value, at, next(text, at), "")
	case "ctrl+w", "alt+backspace":
		start = previousWord(text[:at], key == "ctrl+w")
	case "alt+d":
		end = at + nextWord(text[at:])
	case "ctrl+y":
		if s.killed != nil {
			s.replace(value, at, at, *s.killed)
		}
	default:
		return false
	}
	if start < end {
		kill := text[start:end]
		s.killed = &kill
		s.replace(value, start, end, "")
	}
	return true
}
