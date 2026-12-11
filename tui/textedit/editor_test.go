package textedit

import "testing"

func TestBashEditing(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		keys       []string
		want       string
		at         int
	}{
		{"cut to start", "one two", []string{"ctrl+b", "ctrl+u"}, "o", 0},
		{"cut and yank", "one two", []string{"home", "ctrl+f", "ctrl+k", "end", "ctrl+y"}, "one two", 7},
		{"previous shell word", "/one/two   ", []string{"ctrl+w"}, "", 0},
		{"previous word", "/one/two   ", []string{"alt+backspace"}, "/one/", 5},
		{"word motion", "one/two", []string{"alt+b", "alt+b", "alt+f"}, "one/two", 3},
		{"cut next word", "/one/two", []string{"ctrl+a", "alt+d"}, "/two", 0},
		{"delete grapheme", "é👩‍💻", []string{"ctrl+a", "ctrl+d", "ctrl+f", "ctrl+h"}, "", 0},
		{"line start", "first\nsecond", []string{"ctrl+b", "ctrl+u"}, "first\nd", 6},
		{"line end", "first\nsecond", []string{"ctrl+a", "left", "ctrl+k"}, "firstsecond", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var edit State
			value := tc.text
			for _, key := range tc.keys {
				if !edit.Edit(&value, key) {
					t.Fatalf("unhandled %s", key)
				}
			}
			if at := edit.Position(value); value != tc.want || at != tc.at {
				t.Fatalf("got %q at %d, want %q at %d", value, at, tc.want, tc.at)
			}
		})
	}
}

func TestPasteCanJoinGraphemesAcrossTheCursor(t *testing.T) {
	value := "👩💻"
	var edit State
	edit.Edit(&value, "left")
	edit.Insert(&value, "\u200d", false)
	if at := edit.Position(value); at != len(value) {
		t.Fatalf("cursor split joined emoji at %d", at)
	}
	edit.Edit(&value, "backspace")
	if value != "" {
		t.Fatalf("backspace left part of the joined emoji: %q", value)
	}
}
