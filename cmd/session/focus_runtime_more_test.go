package session

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/internal/tmux"
)

// A focus command typed in an agent's pane has that session's environment,
// which never says who is viewing it. Whether the terminal showing the pane
// is the workspace's is read from the session's recorded owner, and follows
// ownership as it moves between the workspace and a plain terminal.
func TestFocusHostedPaneUsesWorkspaceOwner(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses BSD script(1) for a pseudo-terminal")
	}
	w := newFocusWorld(t)
	previousTerminal, previousRun := attachIsTerminal, attachRunClient
	attachIsTerminal = func() bool { return true }
	t.Cleanup(func() { attachIsTerminal, attachRunClient = previousTerminal, previousRun })
	// The production answers: nothing here says "hosted" but the attach the
	// workspace ran.
	focusWorkspaceHosted = attachHosted
	inPane := func(title string) {
		t.Helper()
		currentRuntimeSession = func() string { return string(w.id(title)) }
		if _, marked := os.LookupEnv(tmux.WorkspaceHostEnv); marked {
			t.Fatal("the pane's command carries the workspace's marker")
		}
		if err := runFocus(t, focusNextManagedCmd, nil); err != nil {
			t.Fatal(err)
		}
	}
	view := func(title string) protocol.WorkspaceViewRequest {
		return protocol.WorkspaceViewRequest{Kind: protocol.WorkspaceViewSession, RuntimeSessionID: string(w.id(title))}
	}

	// The workspace shows alpha: it is asked for bravo, and its terminal is
	// not moved from under it.
	embedded := w.attachAs(t, "alpha", true)
	inPane("alpha")
	if len(w.views) != 1 || w.views[0] != view("bravo") {
		t.Fatalf("workspace views = %+v, want %+v", w.views, view("bravo"))
	}
	w.on(t, embedded, "alpha", 1)
	if record, err := w.f.Load(t).Get(w.id("bravo")); err != nil || record.Attachment != nil {
		t.Fatalf("bravo's owner = %+v, %v; the workspace was only asked", record.Attachment, err)
	}
	// The agent's environment was told nothing about its viewer.
	for _, scope := range [][]string{{"-g"}, {"-t", w.pane("alpha").ID}} {
		args := append([]string{"-S", w.f.Server.Socket(), "show-environment"}, scope...)
		environment, err := exec.Command(w.f.Server.Binary(), args...).CombinedOutput()
		if err != nil {
			t.Fatalf("show-environment %v: %v: %s", scope, err, environment)
		}
		if strings.Contains(string(environment), tmux.WorkspaceHostEnv) {
			t.Fatalf("the environment (%v) names the session's viewer:\n%s", scope, environment)
		}
	}

	// A plain terminal takes alpha: the workspace's terminal is detached, and
	// the same command now switches the plain one.
	plain := w.attachAs(t, "alpha", false)
	if plain == embedded {
		t.Fatalf("the plain terminal is the workspace's (%s)", plain)
	}
	inPane("alpha")
	w.on(t, plain, "bravo", 1)
	if len(w.views) != 1 {
		t.Fatalf("a plain terminal's command asked the workspace: %+v", w.views)
	}

	// The workspace takes bravo back from it, and is asked again.
	embedded = w.attachAs(t, "bravo", true)
	inPane("bravo")
	if len(w.views) != 2 || w.views[1] != view("charlie") {
		t.Fatalf("workspace views = %+v, want a second one for %+v", w.views, view("charlie"))
	}
	w.on(t, embedded, "bravo", 1)

	// A terminal that is named is switched whoever owns the session.
	if err := runFocus(t, focusNextManagedCmd, map[string]string{"runtime-session": string(w.id("bravo")), "client": embedded}); err != nil {
		t.Fatal(err)
	}
	w.on(t, embedded, "charlie", 1)
	if len(w.views) != 2 {
		t.Fatalf("a named terminal asked the workspace: %+v", w.views)
	}
}

func TestMuteToggleWithoutAFlagMutesTheCurrentRuntimeSession(t *testing.T) {
	w := newFocusWorld(t)
	currentRuntimeSession = func() string { return string(w.id("bravo")) }
	muteToggleRuntimeSession, muteToggleJSON = "", false

	if err := runMuteToggle(muteToggleCmd, nil); err != nil {
		t.Fatal(err)
	}
	panes, err := w.f.Backend.Discover()
	if err != nil {
		t.Fatal(err)
	}
	for _, rs := range session.RunningSessionsFromPanes(runtimesession.BackendTmux, panes, nil) {
		if want := rs.RuntimeSessionID == w.id("bravo"); rs.Muted != want {
			t.Errorf("%s muted = %v, want %v", rs.Base, rs.Muted, want)
		}
	}
}

func TestRuntimeAttentionSkipsAccountedCompletionsButKeepsRequests(t *testing.T) {
	old := sessionCommandsDaemon
	t.Cleanup(func() { sessionCommandsDaemon = old })
	sessionCommandsDaemon = func(protocol.Request) (protocol.Response, error) {
		return protocol.Response{OK: true,
			RuntimeSlots: map[int]protocol.RuntimeSlot{1: {RuntimeSessionID: "done"}, 2: {RuntimeSessionID: "permission"}, 3: {RuntimeSessionID: "error"}},
			States: map[int]protocol.WindowStateSnapshot{
				1: {IconState: "stop", Review: protocol.SessionReview{Accounted: true}},
				2: {IconState: "key", Review: protocol.SessionReview{Accounted: true}},
				3: {IconState: "error", Review: protocol.SessionReview{Accounted: true}},
			}}, nil
	}
	attention := runtimeAttention()
	for _, id := range []string{"done", "permission", "error"} {
		if got := attention(session.RunningSession{RuntimeSessionID: runtimesession.ID(id)}); got != (id != "done") {
			t.Fatalf("%s attention=%v", id, got)
		}
	}
}
