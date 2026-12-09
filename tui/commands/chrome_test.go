package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommandListsUseNormalizedRenderer is this package's copy of the root
// TUI's source-level selection guard, which the command palette was covered
// by before it moved here. New semantic row styling may be composed freely,
// but selection must always pass through renderSelectedRow instead of
// directly nesting the reverse style around it.
func TestCommandListsUseNormalizedRenderer(t *testing.T) {
	for _, name := range []string{"palette_layout.go"} {
		t.Run(name, func(t *testing.T) {
			source, err := os.ReadFile(filepath.Join(".", name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			text := string(source)
			if !strings.Contains(text, "renderSelectedRow(") {
				t.Fatalf("%s no longer routes its selected rows through renderSelectedRow", name)
			}
			if strings.Contains(text, "styleSelected.Render(") {
				t.Fatalf("%s directly wraps a styled row with styleSelected", name)
			}
		})
	}
}
