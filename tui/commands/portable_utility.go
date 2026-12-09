package commands

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/conversation"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/session"
)

// AttachDoneMsg reports that an attached view ended: the operator detached,
// or the attach could not start. Switched says the session is now shown by
// the terminal under this surface, so the surface has nothing left to do but
// get out of its way.
type AttachDoneMsg struct {
	Err      error
	Switched bool
}

// Attach shows a portable session. Hosted by the desktop workspace, that is
// the workspace's own view of the session, and this surface carries on at
// once. In a popup over an attached terminal, that terminal is switched to
// the session and the surface ends. Anywhere else, or when the workspace
// cannot show it, this terminal is handed to the session until the operator
// detaches.
func Attach(rs session.RunningSession) tea.Cmd {
	if switchTo := Portable.Switch; switchTo != nil {
		return func() tea.Msg {
			err := switchTo(rs)
			return AttachDoneMsg{Err: err, Switched: err == nil}
		}
	}
	here := attachHere(rs)
	desktop := Portable.Desktop
	if desktop == nil || rs.RuntimeSessionID == "" {
		return here
	}
	view := protocol.WorkspaceViewRequest{Kind: protocol.WorkspaceViewSession, RuntimeSessionID: string(rs.RuntimeSessionID)}
	return func() tea.Msg {
		if err := desktop(view); err != nil {
			return here()
		}
		return AttachDoneMsg{}
	}
}

// attachHere hands this terminal to a portable session until the operator
// detaches, then gives it back to the surface.
func attachHere(rs session.RunningSession) tea.Cmd {
	if Portable.Attach == nil {
		return func() tea.Msg { return AttachDoneMsg{Err: errNoAttach} }
	}
	cmd, err := Portable.Attach(rs)
	if err != nil {
		return func() tea.Msg { return AttachDoneMsg{Err: err} }
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return AttachDoneMsg{Err: err} })
}

// inWorkspace asks the desktop workspace for a utility view and reports done
// when it took it; otherwise it runs here, which shows the same thing in this
// terminal. With no workspace hosting the surface it is here unchanged.
func inWorkspace(view protocol.WorkspaceViewRequest, done func(error) tea.Msg, here tea.Cmd) tea.Cmd {
	desktop := Portable.Desktop
	if desktop == nil {
		return here
	}
	return func() tea.Msg {
		if err := desktop(view); err != nil {
			return here()
		}
		return done(nil)
	}
}

// utilityPath is a directory or file as a workspace view names it: absolute
// and clean, or empty when it cannot be made so.
func utilityPath(path string) string {
	abs, err := filepath.Abs(config.ExpandTilde(path))
	if err != nil {
		return ""
	}
	return abs
}

// ReadScrollback reads the whole scrollback of a tmux pane.
func ReadScrollback(windowID int) (string, error) {
	if rs, ok := PortableSession(windowID); ok {
		if Portable.Tmux == nil {
			return "", ErrNoTerminal
		}
		return Portable.Tmux.Capture(rs.PaneRef(), backend.ExtentAll)
	}
	return "", ErrNoTerminal
}

// SessionDetailRequest names a tmux session by runtime session ID.
func SessionDetailRequest(windowID int) (protocol.Request, error) {
	if rs, ok := PortableSession(windowID); ok {
		return protocol.Request{Type: protocol.TypeSessionDetail, RuntimeSessionID: string(rs.RuntimeSessionID)}, nil
	}
	return protocol.Request{}, fmt.Errorf("runtime session unavailable")
}

// UtilityDoneMsg reports that a utility view run in this terminal ended.
type UtilityDoneMsg struct{ Err error }

// pagerCommand opens a scrollback view at the end of the text.
func pagerCommand(path string) *exec.Cmd {
	// #nosec G204 -- fixed program; path is a file this process just wrote.
	return exec.Command("less", "-R", "+G", path)
}

// PageText pages text this surface already holds, from its first line, in
// this terminal: the surface is suspended while the pager runs and done
// reports how it ended. Unlike a scrollback, a report is read from the top.
func PageText(text string, done func(error) tea.Msg) tea.Cmd {
	return tea.Exec(&scrollbackView{capture: func() (string, error) { return text, nil }, fromTop: true}, done)
}

// peekPortable pages a portable session's scrollback: the text is captured
// through the backend and handed to a pager, in a view of the desktop
// workspace when one hosts this surface and in this terminal otherwise.
func peekPortable(rs session.RunningSession) tea.Cmd {
	done := func(err error) tea.Msg { return PeekDoneMsg{Err: err} }
	here := func() tea.Msg { return PeekDoneMsg{Err: ErrNoTerminal} }
	if capturer := Portable.Tmux; capturer != nil {
		here = tea.Exec(NewScrollbackView(func() (string, error) { return capturer.Capture(rs.PaneRef(), backend.ExtentAll) }), done)
	}
	if rs.RuntimeSessionID == "" {
		return here
	}
	return inWorkspace(protocol.WorkspaceViewRequest{
		Kind:             protocol.WorkspaceViewPager,
		RuntimeSessionID: string(rs.RuntimeSessionID),
		Title:            rs.EffectiveProject(),
	}, done, here)
}

// NewScrollbackView returns a utility view that pages what capture reads. Its
// Run needs the terminal: give it one with SetStdin, SetStdout and SetStderr.
func NewScrollbackView(capture func() (string, error)) tea.ExecCommand {
	return &scrollbackView{capture: capture}
}

// scrollbackView is a utility view that captures a pane's scrollback and
// pages it. The capture happens inside Run, once the surface has released the
// terminal, so one command covers the read, the pager, and the cleanup.
type scrollbackView struct {
	capture        func() (string, error)
	fromTop        bool
	stdin          io.Reader
	stdout, stderr io.Writer
}

func (v *scrollbackView) SetStdin(r io.Reader)  { v.stdin = r }
func (v *scrollbackView) SetStdout(w io.Writer) { v.stdout = w }
func (v *scrollbackView) SetStderr(w io.Writer) { v.stderr = w }

func (v *scrollbackView) Run() error {
	text, err := v.capture()
	if err != nil {
		return err
	}
	file, err := os.CreateTemp("", "amx-scrollback-*.txt")
	if err != nil {
		return err
	}
	path := file.Name()
	defer func() { _ = os.Remove(path) }()
	_, err = file.WriteString(text)
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	pager := pagerCommand(path)
	if v.fromTop {
		// #nosec G204 -- fixed program; path is a file this process just wrote.
		pager = exec.Command("less", "-R", path)
	}
	pager.Stdin, pager.Stdout, pager.Stderr = v.stdin, v.stdout, v.stderr
	return pager.Run()
}

// utilityShell is the program a directory view runs.
func utilityShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/sh"
}

// utilityEditor resolves the editor:
// defaults.editor, then $VISUAL, then $EDITOR, then vi.
func utilityEditor(cfg *config.Config) []string {
	candidates := []string{os.Getenv("VISUAL"), os.Getenv("EDITOR"), "vi"}
	if cfg != nil {
		candidates = append([]string{cfg.Defaults.Editor}, candidates...)
	}
	for _, candidate := range candidates {
		if fields := strings.Fields(candidate); len(fields) > 0 {
			return fields
		}
	}
	return []string{"vi"}
}

// openedHere reports a utility view that ran from this surface and returned.
func openedHere(err error) tea.Msg { return PickerOpenDoneMsg{Err: err} }

// RunHere runs argv in dir as a utility view in this terminal: the surface is
// suspended while it runs and done reports how it ended.
func RunHere(dir string, argv []string, done func(error) tea.Msg) tea.Cmd {
	// #nosec G204 -- the operator's configured shell or editor.
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = config.ExpandTilde(dir)
	return tea.ExecProcess(cmd, done)
}

// OpenHere runs in this terminal the shell or editor an open action left to
// its caller (actions.UtilityHere).
func OpenHere(cfg *config.Config, view actions.UtilityView, done func(error) tea.Msg) tea.Cmd {
	if view.Editor {
		return RunHere(view.Path, append(utilityEditor(cfg), view.Path), done)
	}
	return RunHere(view.Path, []string{utilityShell()}, done)
}

// ShellHere opens a shell in dir: a shell view of the desktop workspace when
// one hosts this surface, and otherwise a shell in this terminal.
func ShellHere(dir string, done func(error) tea.Msg) tea.Cmd {
	here := RunHere(dir, []string{utilityShell()}, done)
	target := utilityPath(dir)
	if target == "" {
		return here
	}
	return inWorkspace(protocol.WorkspaceViewRequest{
		Kind: protocol.WorkspaceViewShell, Directory: target, Title: filepath.Base(target),
	}, done, here)
}

// EditHere opens path in the configured editor: an editor view of the desktop
// workspace when one hosts this surface, and otherwise in this terminal.
func EditHere(cfg *config.Config, path string, done func(error) tea.Msg) tea.Cmd {
	path = config.ExpandTilde(path)
	here := RunHere(path, append(utilityEditor(cfg), path), done)
	target := utilityPath(path)
	if target == "" {
		return here
	}
	return inWorkspace(protocol.WorkspaceViewRequest{
		Kind: protocol.WorkspaceViewEditor, Path: target, Title: filepath.Base(target),
	}, done, here)
}

var portableConversations = struct {
	sync.Mutex
	byIdentity map[conversation.Identity]int
}{}

// LivePortableConversation returns the portable session the daemon last
// reported as running a conversation. It is what lets "continue" show a
// conversation that is already live instead of resuming it a second time.
func LivePortableConversation(identity conversation.Identity) (session.RunningSession, bool) {
	portableConversations.Lock()
	id, ok := portableConversations.byIdentity[identity]
	portableConversations.Unlock()
	if !ok {
		return session.RunningSession{}, false
	}
	return PortableSession(id)
}

// OverviewCaptureSources is what a grid of live tiles reads panes through.
func OverviewCaptureSources() CaptureSources {
	sources := CaptureSources{}
	if Portable.Tmux != nil {
		sources.Panes = map[runtimesession.BackendKind]backend.Capturer{runtimesession.BackendTmux: Portable.Tmux}
	}
	return sources
}
