package dashboard

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/session"
)

func collision(path string, peers ...string) protocol.EditCollision {
	c := protocol.EditCollision{Path: path}
	for _, p := range peers {
		c.Peers = append(c.Peers, protocol.EditPeer{Title: p})
	}
	return c
}

func TestInspectorCollisionLines(t *testing.T) {
	s := session.RunningSession{Directory: "/repo", Collisions: []protocol.EditCollision{
		collision("/repo/internal/a.go", "api 🐙"),
		collision("/elsewhere/b.go", "web", "docs"),
	}}
	lines := inspectorCollisionLines(100, s)
	if len(lines) != 2 {
		t.Fatalf("lines = %q", lines)
	}
	first, second := ansi.Strip(lines[0]), ansi.Strip(lines[1])
	if !strings.HasPrefix(first, "Collision") || !strings.HasSuffix(first, "⚠ internal/a.go · also api 🐙") {
		t.Fatalf("first = %q", first)
	}
	if strings.HasPrefix(second, "Collision") || !strings.HasSuffix(second, "⚠ /elsewhere/b.go · also web, docs") {
		t.Fatalf("second = %q", second)
	}
}

func TestInspectorCollisionLinesSummarizeTheRest(t *testing.T) {
	var s session.RunningSession
	for _, p := range []string{"/a", "/b", "/c", "/d", "/e"} {
		s.Collisions = append(s.Collisions, collision(p, "x"))
	}
	lines := inspectorCollisionLines(100, s)
	if len(lines) != inspectorCollisionLimit+1 || !strings.HasSuffix(ansi.Strip(lines[len(lines)-1]), "+2 more") {
		t.Fatalf("lines = %q", lines)
	}
	if got := inspectorCollisionLines(100, session.RunningSession{}); got != nil {
		t.Fatalf("no collision drew %q", got)
	}
}

func TestInspectorShowsCollisionBesideBranch(t *testing.T) {
	s := inspectorSession()
	s.Collisions = []protocol.EditCollision{collision(s.Directory+"/main.go", "peer")}
	lines := renderInspectorLines(t, InspectorInput{Content: InspectorReady, Session: s})
	joined := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(joined, "⚠ main.go · also peer") {
		t.Fatalf("inspector lacks the collision:\n%s", joined)
	}
}

func TestCollisionPeersFallBack(t *testing.T) {
	c := protocol.EditCollision{Peers: []protocol.EditPeer{{RuntimeSessionID: "rs-1"}, {}}}
	if got := CollisionPeers(c); got != "rs-1, another session" {
		t.Fatalf("peers = %q", got)
	}
}
