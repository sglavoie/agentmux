package tmux_test

import (
	"fmt"
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/testutil"
	"github.com/sglavoie/agentmux/internal/tmux"
	"github.com/sglavoie/agentmux/internal/tmux/tmuxtest"
)

// These tests run real tmux clients on pseudo-terminals against a private
// server, because who owns a session's keyboard and size is decided by the
// server and nowhere else.

func launchAgent(t *testing.T, f *tmuxtest.Fixture, argv ...string) backend.Launched {
	t.Helper()
	if len(argv) == 0 {
		argv = []string{"/bin/sh", "-c", "exec sleep 600"}
	}
	launched, err := f.Backend.LaunchTarget(backend.LaunchSpec{Title: "agent", Directory: t.TempDir(), Argv: argv})
	if err != nil {
		t.Fatal(err)
	}
	return launched
}

func survey(t *testing.T, f *tmuxtest.Fixture) tmux.Survey {
	t.Helper()
	s, err := f.Backend.Survey()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// eventually polls the server until ok, failing with the last survey.
func eventually(t *testing.T, f *tmuxtest.Fixture, what string, ok func(tmux.Survey) bool) tmux.Survey {
	t.Helper()
	var s tmux.Survey
	testutil.Eventually(t, what, func() bool {
		s = survey(t, f)
		return ok(s)
	}, testutil.Every(25*time.Millisecond), testutil.Detail(func() string {
		return fmt.Sprintf("clients=%+v sizes=%+v", s.Clients, s.Sizes)
	}))
	return s
}

func attach(t *testing.T, f *tmuxtest.Fixture, pane backend.Ref, cols, rows int) *tmuxtest.Viewer {
	t.Helper()
	client, err := f.Backend.AttachCommand(pane, tmux.AttachView{})
	if err != nil {
		t.Fatal(err)
	}
	return tmuxtest.StartViewer(t, client, cols, rows)
}

func sized(pane backend.Ref, cols, rows int) func(tmux.Survey) bool {
	return func(s tmux.Survey) bool {
		return len(s.ClientsOf(pane)) == 1 && s.Sizes[pane.ID] == tmux.Size{Cols: cols, Rows: rows}
	}
}

func TestSurveyOfAServerThatIsNotRunning(t *testing.T) {
	f := tmuxtest.New(t)
	s := survey(t, f)
	if s.Running || s.Instance.Generation != "" || len(s.Panes) != 0 || len(s.Clients) != 0 {
		t.Fatalf("survey = %+v, want a server that is not running", s)
	}
	if s.Instance.Address != f.Server.Socket() {
		t.Fatalf("address = %q, want the socket", s.Instance.Address)
	}
}

func TestOwnerSetsTheSizeAndLosingItKeepsTheSize(t *testing.T) {
	f := tmuxtest.New(t)
	launched := launchAgent(t, f)
	before := survey(t, f)
	if len(before.Clients) != 0 || before.Instance != launched.Instance {
		t.Fatalf("fresh server: %+v", before)
	}

	attach(t, f, launched.Pane, 101, 31)
	owned := eventually(t, f, "the owner's size", sized(launched.Pane, 101, 31))

	// The viewer dies without a word, as a crashed app's terminal does.
	if err := syscall.Kill(owned.ClientsOf(launched.Pane)[0].PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	after := eventually(t, f, "the dead client to go", func(s tmux.Survey) bool { return len(s.Clients) == 0 })
	if got := after.Sizes[launched.Pane.ID]; got != (tmux.Size{Cols: 101, Rows: 31}) {
		t.Fatalf("size after the owner died = %+v, want the owner's last size kept", got)
	}
	pane, _ := backend.FindPane(after.Panes, launched.Pane)
	if pane.Exit != nil || len(pane.Foreground) != 1 || pane.Foreground[0].PID != launched.PID {
		t.Fatalf("agent after its viewer died = %+v, want pid %d untouched", pane, launched.PID)
	}
	if after.Instance != launched.Instance {
		t.Fatalf("server generation changed: %+v", after.Instance)
	}
}

func TestReadingAPaneNeitherAttachesNorResizes(t *testing.T) {
	f := tmuxtest.New(t)
	launched := launchAgent(t, f)
	attach(t, f, launched.Pane, 97, 29)
	owned := eventually(t, f, "the owner's size", sized(launched.Pane, 97, 29))
	owner := owned.ClientsOf(launched.Pane)[0]

	// Everything a preview, a probe, or the daemon does to look at a pane.
	for range 3 {
		if _, err := f.Backend.Capture(launched.Pane, backend.ExtentScreen); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Backend.Capture(launched.Pane, backend.ExtentAll); err != nil {
			t.Fatal(err)
		}
		if screen, err := f.Backend.Observe(launched.Pane); err != nil || screen.Cols != 97 || screen.Rows != 29 {
			t.Fatalf("Observe = %+v, %v; want the owner's 97x29", screen, err)
		}
		if _, err := f.Backend.Discover(); err != nil {
			t.Fatal(err)
		}
	}
	after := survey(t, f)
	clients := after.ClientsOf(launched.Pane)
	if len(clients) != 1 || clients[0].Name != owner.Name || clients[0].PID != owner.PID {
		t.Fatalf("clients after reading = %+v, want only the owner %+v", clients, owner)
	}
	if got := after.Sizes[launched.Pane.ID]; got != (tmux.Size{Cols: 97, Rows: 29}) {
		t.Fatalf("size after reading = %+v, want 97x29", got)
	}

	// With nobody attached a read still attaches nothing and resizes nothing.
	if err := f.Backend.DetachClient(owner); err != nil {
		t.Fatal(err)
	}
	eventually(t, f, "the owner to detach", func(s tmux.Survey) bool { return len(s.Clients) == 0 })
	if _, err := f.Backend.Observe(launched.Pane); err != nil {
		t.Fatal(err)
	}
	unowned := survey(t, f)
	if len(unowned.Clients) != 0 || unowned.Sizes[launched.Pane.ID] != (tmux.Size{Cols: 97, Rows: 29}) {
		t.Fatalf("unowned pane after a read: clients=%+v size=%+v", unowned.Clients, unowned.Sizes[launched.Pane.ID])
	}
}

func TestAttachingElsewhereTransfersOwnership(t *testing.T) {
	f := tmuxtest.New(t)
	launched := launchAgent(t, f)
	first := attach(t, f, launched.Pane, 100, 30)
	a := eventually(t, f, "the first owner", sized(launched.Pane, 100, 30)).ClientsOf(launched.Pane)[0]

	attach(t, f, launched.Pane, 80, 20)
	now := eventually(t, f, "the second owner's size", sized(launched.Pane, 80, 20))
	b := now.ClientsOf(launched.Pane)[0]
	if b.Name == a.Name {
		t.Fatalf("the owner is still %+v", a)
	}
	if !first.Exited(5 * time.Second) {
		t.Fatal("the first viewer kept running after ownership moved")
	}
	if pane, _ := backend.FindPane(now.Panes, launched.Pane); len(pane.Foreground) != 1 || pane.Foreground[0].PID != launched.PID {
		t.Fatalf("agent after the transfer = %+v, want pid %d untouched", pane, launched.PID)
	}
}

func TestACompetingClientIsFoundAndDetached(t *testing.T) {
	f := tmuxtest.New(t)
	launched := launchAgent(t, f)
	other := launchAgent(t, f)
	attach(t, f, launched.Pane, 100, 30)
	a := eventually(t, f, "the owner", sized(launched.Pane, 100, 30)).ClientsOf(launched.Pane)[0]
	attach(t, f, other.Pane, 70, 18)
	eventually(t, f, "the other session's owner", sized(other.Pane, 70, 18))
	if competing := survey(t, f).Competing(); len(competing) != 0 {
		t.Fatalf("one owner per session, yet competing = %+v", competing)
	}

	// A client that attaches without detaching the owner, as a hand-typed
	// `tmux attach` does. Created is in whole seconds: make it later.
	time.Sleep(1100 * time.Millisecond)
	raw := exec.Command(f.Server.Binary(), "-S", f.Server.Socket(), "-f", f.Server.ConfigPath(), "attach-session", "-t", launched.Pane.ID)
	raw.Env = slices.DeleteFunc(raw.Environ(), func(kv string) bool { return len(kv) > 5 && kv[:5] == "TMUX=" })
	tmuxtest.StartViewer(t, raw, 120, 40)
	shared := eventually(t, f, "two clients on one session", func(s tmux.Survey) bool { return len(s.ClientsOf(launched.Pane)) == 2 })

	competing := shared.Competing()
	if len(competing) != 1 || competing[0].Name != a.Name {
		t.Fatalf("competing = %+v, want only the earlier client %+v", competing, a)
	}
	if err := f.Backend.DetachClient(competing[0]); err != nil {
		t.Fatal(err)
	}
	// Detaching a client that is already gone is not an error.
	if err := f.Backend.DetachClient(competing[0]); err != nil {
		t.Fatalf("detaching a gone client: %v", err)
	}
	left := eventually(t, f, "one owner at its own size", sized(launched.Pane, 120, 40))
	if left.ClientsOf(launched.Pane)[0].Name == a.Name {
		t.Fatal("the later client was detached instead of the earlier one")
	}
	if got := left.Sizes[other.Pane.ID]; got != (tmux.Size{Cols: 70, Rows: 18}) || len(left.ClientsOf(other.Pane)) != 1 {
		t.Fatalf("the other session was disturbed: size=%+v clients=%+v", got, left.ClientsOf(other.Pane))
	}
	if err := f.Backend.DetachClient(tmux.Client{Name: "$0; kill-server"}); err == nil {
		t.Fatal("a name that is not a terminal was accepted")
	}
}
