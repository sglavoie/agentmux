package dashboard

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/session"
)

// The collision radar in the session inspector. The daemon reports each file
// this session's agent changed that another live session's agent changed too
// (protocol.EditCollision); the inspector names the file and who else is in
// it, newest first, under a warning-colored label, so two agents quietly
// overwriting each other's work is visible on the session that is doing it.

// CollisionGlyph marks a collision line.
const CollisionGlyph = "⚠"

// inspectorCollisionLimit is how many colliding files the inspector lists
// before it summarizes the rest.
const inspectorCollisionLimit = 3

// inspectorCollisionLines draws one line per colliding file, then a count of
// the files it left out. A session with no collision draws nothing.
func inspectorCollisionLines(width int, s session.RunningSession) []string {
	if len(s.Collisions) == 0 || width <= 0 {
		return nil
	}
	var lines []string
	for i, c := range s.Collisions {
		if i == inspectorCollisionLimit {
			lines = append(lines, inspectorLabelled(width, "", fmt.Sprintf("+%d more", len(s.Collisions)-i)))
			break
		}
		label := ""
		if i == 0 {
			label = "Collision"
		}
		lines = append(lines, inspectorLabelled(width, label, styleStateWarning.Render(CollisionText(s.Directory, c))))
	}
	return lines
}

// CollisionText says one collision: the file, relative to the session's
// directory when it is inside it, and the other sessions that changed it.
func CollisionText(directory string, c protocol.EditCollision) string {
	return CollisionGlyph + " " + CollisionPath(directory, c.Path) + " · also " + CollisionPeers(c)
}

// CollisionPath shortens path to the part below directory when it is inside it.
func CollisionPath(directory, path string) string {
	if directory == "" {
		return path
	}
	rel, err := filepath.Rel(directory, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return path
	}
	return rel
}

// CollisionPeers names the other sessions in a collision.
func CollisionPeers(c protocol.EditCollision) string {
	names := make([]string, 0, len(c.Peers))
	for _, p := range c.Peers {
		name := strings.TrimSpace(p.Title)
		if name == "" {
			name = p.RuntimeSessionID
		}
		if name == "" {
			name = "another session"
		}
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}
