package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/cachefile"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/conversation"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/tmux"
)

// RuntimeSessionVar is the pane metadata key naming the runtime session a
// registered launch created, so discovery can tie a pane back to its record.
const RuntimeSessionVar = "amx_runtime_session_id"

// ColorVar is the metadata key holding the color an operator picked for one
// session (`amx color-picker`). Session lists and terminal frames draw their
// color from this metadata (RunningSession.Color). A launch starts with its
// profile color.
const ColorVar = "cc_color"

// NameVar is the metadata key holding the name an operator gave one session
// (`amx name-session`), empty for none. The daemon publishes it to companions,
// where the desktop workspace shows it above the session's profile.
const NameVar = "cc_name"

// NameMax is the longest name a session is given, in runes.
const NameMax = 64

// CleanName is name as it is kept: on one line, with no control characters,
// its runs of whitespace collapsed, and no longer than NameMax. Empty is no
// name.
func CleanName(name string) string {
	fields := strings.FieldsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	runes := []rune(strings.Join(fields, " "))
	if len(runes) > NameMax {
		runes = runes[:NameMax]
	}
	return strings.TrimSpace(string(runes))
}

// pendingLaunchTimeout is how old a pending registration must be before a
// later launch treats it as left behind by a launcher that died between
// registering and committing. Launches finish in seconds.
const pendingLaunchTimeout = 2 * time.Minute

// ErrAgentMayBeRunning marks a failed launch whose agent could not be
// stopped: the launch is reported as failed, yet its process may still be
// running in whatever directory it was given. A caller that would clean up
// after a failed launch (an isolated fork removing its worktree) must check
// for it with errors.Is and keep what the agent may be using.
var ErrAgentMayBeRunning = errors.New("the agent may still be running")

// Runtime launches agents on the private tmux server and records each launch
// as a runtime session in Registry.
type Runtime struct {
	// Tmux is the private tmux server.
	Tmux backend.TargetLauncher
	// Registry records tmux launches. Nil means the default registry file.
	Registry *runtimesession.Store
}

// Kind reports the selected backend.
func (r Runtime) Kind() runtimesession.BackendKind {
	return runtimesession.BackendTmux
}

// Terminal is the selected backend's terminal seam, or nil when none is set.
func (r Runtime) Terminal() backend.Backend {
	return r.Tmux
}

// Owns reports whether running is hosted by the selected backend. Actions on
// an existing session follow its recorded backend, never the default.
func (r Runtime) Owns(running RunningSession) error {
	if running.BackendKind() != r.Kind() {
		return fmt.Errorf("session %q runs on %s, not %s", running.EffectiveProject(), running.BackendKind(), r.Kind())
	}
	return nil
}

func (r Runtime) registry() (*runtimesession.Store, error) {
	if r.Registry != nil {
		return r.Registry, nil
	}
	return runtimesession.NewStore(runtimesession.DefaultRegistryPath())
}

// LaunchResult is what one launch did.
type LaunchResult struct {
	// LaunchID identifies an invocation before its conversation is reported.
	LaunchID string
	Backend  runtimesession.BackendKind
	// Deduplicated is true when the project/profile key was already running
	// and nothing was launched; Group, Pane, and RuntimeSessionID then name
	// the existing session when the backend reports them.
	Deduplicated bool
	// RuntimeSessionID is set for launches that registered a runtime session.
	RuntimeSessionID runtimesession.ID
	Group            backend.Ref
	Pane             backend.Ref
}

func (r LaunchResult) deduplicated(existing RunningSession) LaunchResult {
	r.Deduplicated = true
	if existing.Backend != "" {
		r.Group, r.Pane = existing.Group, existing.Pane
		r.RuntimeSessionID = existing.RuntimeSessionID
	}
	return r
}

// lineage is how a launch relates to what came before it.
type lineage struct {
	operation string
	// parent is the runtime session a restart replaces.
	parent runtimesession.ID
	// conversation is the conversation a resume continues.
	conversation *conversation.Identity
}

func (l lineage) beginRequest(project, launchID string, relation runtimesession.Relation) runtimesession.BeginRequest {
	request := runtimesession.BeginRequest{Project: project, LaunchID: launchID, Relation: runtimesession.RelationFresh, Conversation: l.conversation}
	// The registry requires a parent for every non-fresh relation; a resume
	// or restart of something never registered is recorded as fresh and keeps
	// its conversation.
	if l.parent != "" {
		request.Relation, request.Parent = relation, l.parent
	}
	return request
}

// processStartToken reads a process's start time as an opaque token that,
// with the PID, survives PID reuse. It is replaceable in tests.
var processStartToken = psStartToken

func psStartToken(pid int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// #nosec G204 -- the only argument is a decimal PID formatted here.
	cmd := exec.CommandContext(ctx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "TZ=UTC")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("reading start time of pid %d: %w", pid, err)
	}
	token := strings.Join(strings.Fields(string(out)), " ")
	if token == "" {
		return "", fmt.Errorf("reading start time of pid %d: no such process", pid)
	}
	return token, nil
}

// launchTmux launches on the private tmux server. Deduplication, launch, and
// registration happen under one launch lock beside the registry, so two
// launchers can never both decide a key is free, and every launch either
// ends live in the registry or leaves nothing running: a failed launch ends
// its pending record, and a launch whose registration cannot be committed is
// closed again (and its record ended only once the close succeeded).
func launchTmux(rt Runtime, sess config.Session, acc config.Account, cfg *config.Config, formattedTitle string, build func() (harness.Invocation, error), policy LaunchPolicy, lin lineage) (LaunchResult, error) {
	result := LaunchResult{Backend: runtimesession.BackendTmux}
	if rt.Tmux == nil {
		return result, errors.New("launching session: no tmux server")
	}
	store, err := rt.registry()
	if err != nil {
		return result, fmt.Errorf("launching session %q: %w", formattedTitle, err)
	}
	var launched tmuxLaunch
	err = cachefile.WithExclusive(store.Path()+".launch", func() error {
		panes, err := rt.Tmux.Discover()
		if err != nil {
			return fmt.Errorf("listing running sessions: %w", err)
		}
		if policy != LaunchPolicyAlwaysNewInstance {
			key := SessionKey(effectiveSessionProfile(sess, acc), sess.Title)
			if existing, ok := FindByKey(RunningSessionsFromPanes(runtimesession.BackendTmux, panes, cfg), key); ok {
				launchDebug.Printf("Launch: tmux dedup hit %s", existing.Group)
				result = result.deduplicated(existing)
				return nil
			}
		}
		invocation, err := build()
		if err != nil {
			return err
		}
		launched, err = startTmux(rt, store, sess, acc, cfg, formattedTitle, invocation, lin, activePaneLaunchIDs(panes))
		result.RuntimeSessionID, result.Group, result.Pane = launched.id, launched.Group, launched.Pane
		return err
	})
	if err != nil || result.Deduplicated {
		return result, err
	}
	exit := launched.earlyExit
	if exit == nil {
		// Watch outside the launch lock so the settle window does not hold up the next launch.
		exit = launched.watchExit(rt.Tmux, launchSettle)
	}
	if launchExitFailed(exit) {
		output, _ := rt.Tmux.Capture(launched.Pane, backend.ExtentAll)
		recordHarnessLaunch(cfg, sess, acc, launched.invocation, "error", launchReasonExitedAtLaunch, launched.nativeReport)
		failure := exitedAtLaunchError(formattedTitle, *exit, lastOutputLines(output, exitedAtLaunchOutputLines))
		var cleanup []error
		if closeErr := rt.Tmux.Close(launched.Group); closeErr != nil && !errors.Is(closeErr, tmux.ErrServerNotRunning) {
			cleanup = append(cleanup, fmt.Errorf("closing the exited session %s: %w", launched.id, closeErr))
		}
		if endErr := store.Update(func(registry *runtimesession.Registry) error {
			_, err := registry.End(launched.id, time.Now())
			return err
		}); endErr != nil {
			cleanup = append(cleanup, fmt.Errorf("ending runtime session %s: %w", launched.id, endErr))
		}
		return result, errors.Join(append([]error{failure}, cleanup...)...)
	}
	recordHarnessLaunch(cfg, sess, acc, launched.invocation, "success", "launched", launched.nativeReport, launchFlightIdentity{runtimeID: string(launched.id), operation: lin.operation})
	return result, nil
}

// ErrAgentExitedAtLaunch marks a launch whose agent started and then exited
// with a failure before the launch settled: the harness refused to run (a
// working directory it cannot read, a missing executable, a broken login
// shell), so there is no session to show.
var ErrAgentExitedAtLaunch = errors.New("the agent exited as soon as it started")

// launchSettle is how long a launch watches its new pane before reporting
// success; launchSettlePoll is how often it looks. A harness that cannot
// start (the incident this guards against: every pane of a tmux server whose
// own working directory was deleted) exits well inside the window, while one
// that is running keeps its pane alive past it. In a test binary it is zero
// (one look at the pane), so the many tests that launch a long-running stub
// do not each wait out the window; the tests of the watch itself set it.
var (
	launchSettle     = defaultLaunchSettle()
	launchSettlePoll = 100 * time.Millisecond
)

func defaultLaunchSettle() time.Duration {
	if testing.Testing() {
		return 0
	}
	return 1500 * time.Millisecond
}

// exitedAtLaunchOutputLines bounds how much of the agent's last output an
// exited-at-launch error quotes.
const exitedAtLaunchOutputLines = 8

// When the child has disappeared from the process table, give tmux a moment
// to publish its wait status before treating the fingerprint error as a failure.
const launchExitProbeWindow = 250 * time.Millisecond

// watchExit returns the launched pane's exit, if tmux confirms one. A missing
// or unreadable pane is not evidence of how the process ended.
func (l tmuxLaunch) watchExit(term backend.TargetLauncher, window time.Duration) *backend.Exit {
	deadline := time.Now().Add(window)
	for {
		panes, err := term.Discover()
		if err != nil {
			return nil
		}
		pane, ok := backend.FindPane(panes, l.Pane)
		if !ok || pane.Group != l.Group || pane.Vars[RuntimeSessionVar] != string(l.id) {
			return nil
		}
		if pane.Exit != nil {
			return pane.Exit
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		time.Sleep(min(launchSettlePoll, remaining))
	}
}

func launchExitFailed(exit *backend.Exit) bool {
	return exit != nil && (exit.Status != 0 || exit.Signal != "")
}
