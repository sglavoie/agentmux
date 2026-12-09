package session

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/diagnostics"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/palette"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/tmux"
)

// lastOutputLines keeps the last n non-blank lines of a captured pane,
// without tmux's own "Pane is dead" line.
func lastOutputLines(output string, n int) string {
	var lines []string
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "Pane is dead") {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func exitedAtLaunchError(title string, exit backend.Exit, output string) error {
	how := fmt.Sprintf("exit status %d", exit.Status)
	if exit.Signal != "" {
		how = "signal " + exit.Signal
	}
	message := fmt.Sprintf("launching session %q: %v (%s)", title, ErrAgentExitedAtLaunch, how)
	if output != "" {
		message += ". Its last output:\n  " + strings.ReplaceAll(output, "\n", "\n  ")
	}
	message += "\nIf every launch ends this way, run `amx doctor`: the private tmux server may be broken, and `amx backend stop --yes` replaces it."
	return &exitedAtLaunch{message: message}
}

type exitedAtLaunch struct{ message string }

func (e *exitedAtLaunch) Error() string { return e.message }
func (e *exitedAtLaunch) Unwrap() error { return ErrAgentExitedAtLaunch }

type tmuxLaunch struct {
	backend.Launched
	id           runtimesession.ID
	invocation   harness.Invocation
	nativeReport diagnostics.NativeReport
	earlyExit    *backend.Exit
}

func startTmux(rt Runtime, store *runtimesession.Store, sess config.Session, acc config.Account, cfg *config.Config, formattedTitle string, invocation harness.Invocation, lin lineage, active map[string]struct{}) (tmuxLaunch, error) {
	launchID := invocation.LaunchID
	if launchID == "" {
		launchID = "unlogged-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	relation := runtimesession.RelationRestart
	if lin.conversation != nil {
		relation = runtimesession.RelationResume
	}
	var record runtimesession.Record
	err := store.Update(func(registry *runtimesession.Registry) error {
		now := time.Now()
		registry.AbandonInterrupted(now.Add(-pendingLaunchTimeout), now)
		var err error
		record, err = registry.Begin(lin.beginRequest(sess.Title, launchID, relation), now)
		return err
	})
	if err != nil {
		if errors.Is(err, runtimesession.ErrConversationInUse) {
			return tmuxLaunch{}, fmt.Errorf("launching session %q: conversation is already running: %w", formattedTitle, err)
		}
		return tmuxLaunch{}, fmt.Errorf("launching session %q: registering runtime session: %w", formattedTitle, err)
	}
	id := record.ID
	end := func() error {
		return store.Update(func(registry *runtimesession.Registry) error {
			_, err := registry.End(id, time.Now())
			return err
		})
	}

	env := maps.Clone(invocation.Environment)
	if env == nil {
		env = map[string]string{}
	}
	env[runtimesession.EnvVar] = string(id)
	vars := buildLaunchUserVars(sess, acc, cfg.Defaults, invocation)
	vars[RuntimeSessionVar] = string(id)
	// Record the profile color for session lists and terminal frames.
	if acc.Color != "" {
		vars[ColorVar] = acc.Color
	}
	nativeReport := maintainNativeForActive(cfg, active, invocation.LaunchID)
	spec := backend.LaunchSpec{
		Title:     formattedTitle,
		Directory: invocation.CWD,
		Env:       env,
		Vars:      vars,
		Argv:      []string{loginShell(), "-lic", RenderInvocation(invocation)},
	}
	launchDebug.Printf("Launch: tmux LaunchTarget: runtime=%s title=%q dir=%q", id, spec.Title, spec.Directory)
	launched, err := rt.Tmux.LaunchTarget(spec)
	if err != nil {
		recordHarnessLaunch(cfg, sess, acc, invocation, "error", tmuxLaunchFailureReason(err), nativeReport)
		failure := fmt.Errorf("launching session %q: %w", formattedTitle, err)
		if errors.Is(err, tmux.ErrPartialLaunchRemains) {
			// The server may have started the agent and it could not be
			// killed, so the record stays pending, as for an uncommitted
			// launch that cannot be closed below.
			return tmuxLaunch{}, fmt.Errorf("%w; %w", failure, ErrAgentMayBeRunning)
		}
		return tmuxLaunch{}, errors.Join(failure, end())
	}
	launch := tmuxLaunch{Launched: launched, id: id, invocation: invocation, nativeReport: nativeReport}
	registrationErr := func() error {
		process, err := ProcessFingerprint(launched.PID)
		if err != nil {
			launch.earlyExit = launch.watchExit(rt.Tmux, launchExitProbeWindow)
			switch {
			case launch.earlyExit == nil:
				return err
			case launchExitFailed(launch.earlyExit):
				return nil // launchTmux captures the exit and cleans up as usual.
			default:
				return end() // A completed command needs no live process registration.
			}
		}
		return store.Update(func(registry *runtimesession.Registry) error {
			_, err := registry.Commit(id,
				runtimesession.Target{Instance: launched.Instance, Ref: launched.Pane.ID}, process, time.Now())
			return err
		})
	}()
	if registrationErr != nil {
		recordHarnessLaunch(cfg, sess, acc, invocation, "error", launchReasonCommitFailed, nativeReport)
		if launch.earlyExit != nil {
			return launch, fmt.Errorf("launching session %q: ending runtime session %s: %w", formattedTitle, id, registrationErr)
		}
		// An agent the registry does not know about could be launched again
		// by the next attempt, so a live launch that cannot be committed is undone.
		failure := fmt.Errorf("launching session %q: committing runtime session %s: %w", formattedTitle, id, registrationErr)
		if closeErr := rt.Tmux.Close(launched.Group); closeErr != nil {
			// The agent may still be running, so its record stays pending:
			// ending it would leave a running agent the registry calls
			// finished. The next launch abandons the interrupted
			// registration (AbandonInterrupted), and until then the pane
			// still deduplicates its key.
			return tmuxLaunch{}, errors.Join(failure,
				fmt.Errorf("closing uncommitted session %s: %w; %w", id, closeErr, ErrAgentMayBeRunning))
		}
		return tmuxLaunch{}, errors.Join(failure, end())
	}
	// Success is recorded by launchTmux once the agent has settled.
	return launch, nil
}

// Journal reasons for a launch that failed. A reason is a word from a fixed
// vocabulary, never an error's text: a backend error can carry the launch's
// argument list, which holds the project environment and the initial prompt.
const (
	launchReasonLaunchFailed = "launch_failed"
	launchReasonCommitFailed = "commit_failed"
	// launchReasonExitedAtLaunch: the agent exited with a failure before
	// the launch settled (ErrAgentExitedAtLaunch).
	launchReasonExitedAtLaunch = "exited_at_launch"
)

// tmuxLaunchFailureReason names a failed tmux launch by its failure class.
func tmuxLaunchFailureReason(err error) string {
	return launchReasonLaunchFailed + ":" + tmux.FailureClass(err)
}

func loginShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/zsh"
}

func activePaneLaunchIDs(panes []backend.Pane) map[string]struct{} {
	active := make(map[string]struct{})
	for _, pane := range panes {
		if id := pane.Vars["amx_launch_id"]; id != "" && pane.Exit == nil {
			active[id] = struct{}{}
		}
	}
	return active
}

// RunningSessionsFromPanes converts discovered tmux panes into running
// sessions. Only panes AgentMux launched (those carrying a profile)
// whose program is still running count; an exited pane holds no agent.
func RunningSessionsFromPanes(kind runtimesession.BackendKind, panes []backend.Pane, cfg *config.Config) []RunningSession {
	ctx := newProjectMatchContext(cfg)
	var sessions []RunningSession
	for _, pane := range panes {
		if pane.Exit != nil || len(pane.Vars) == 0 {
			continue
		}
		vars := pane.Vars
		profile := vars["amx_profile"]
		if profile == "" {
			profile = vars["cc_account"]
		}
		if profile == "" {
			continue
		}
		parts := palette.ParseTitleParts(pane.GroupTitle)
		project := vars["amx_project"]
		if project == "" {
			project = projectNameForProfile(parts.Base, profile)
		}
		directory := vars["amx_directory"]
		if directory == "" {
			directory = vars["cc_cwd"]
		}
		if directory == "" {
			directory = pane.CWD
		}
		args := vars["amx_args"]
		if args == "" {
			args = vars["cc_flags"]
		}
		harnessName := ""
		if vars["amx_harness"] != "" {
			harnessName = harness.Normalize(vars["amx_harness"])
		} else if vars["cc_account"] != "" {
			harnessName = harness.Claude
		}
		homeDir := vars["amx_home_dir"]
		if homeDir == "" {
			homeDir = vars["cc_config_dir"]
		}
		env := vars["amx_env"]
		if env == "" {
			env = vars["cc_env"]
		}
		groups := vars["amx_groups"]
		if groups == "" {
			groups = vars["cc_groups"]
		}
		_, explicitFlagsSet := vars["cc_explicit_flags"]
		rs := RunningSession{
			Key: SessionKey(profile, project), Title: pane.GroupTitle, Base: parts.Base, State: parts.State,
			Looping: parts.Looping, Starred: parts.Starred, Locked: vars["amx_locked"] == "true", Muted: parts.Muted || vars["cc_mute"] != "",
			Project: project, Profile: profile, Account: profile, Harness: harnessName, HomeDir: homeDir, Directory: directory,
			Args: args, Flags: args, ExplicitFlags: vars["cc_explicit_flags"], ExplicitFlagsSet: explicitFlagsSet,
			Env: env, Groups: decodeGroups(groups), LaunchID: vars["amx_launch_id"],
			NativeCoverage: vars["amx_native_coverage"], NativeLogPath: vars["amx_native_log_path"],
			NativeLogLevel: vars["amx_native_log_level"], NativeOverride: vars["amx_native_override"],
			HarnessSessionID: vars["amx_harness_session"], ASLRunID: vars["amx_asl_run_id"],
		}
		rs.Backend = kind
		rs.Group, rs.Pane = pane.Group, pane.Ref
		if id, err := runtimesession.ParseID(vars[RuntimeSessionVar]); err == nil {
			rs.RuntimeSessionID = id
		}
		rs.Color = vars[ColorVar]
		sessions = append(sessions, ctx.stampFamily(rs))
	}
	return sessions
}

// EndRuntimeSession marks a closed session's runtime session ended. A record
// already gone or no longer active needs nothing.
func EndRuntimeSession(rt Runtime, id runtimesession.ID) error {
	if id == "" {
		return nil
	}
	store, err := rt.registry()
	if err != nil {
		return err
	}
	return store.Update(func(registry *runtimesession.Registry) error {
		_, err := registry.End(id, time.Now())
		if errors.Is(err, runtimesession.ErrNotFound) || errors.Is(err, runtimesession.ErrInvalidState) {
			return nil
		}
		return err
	})
}

// ProcessFingerprint fingerprints a running process the way launches record
// it, so an observer can tell the registered agent from a reused PID.
func ProcessFingerprint(pid int) (runtimesession.ProcessFingerprint, error) {
	token, err := processStartToken(pid)
	if err != nil {
		return runtimesession.ProcessFingerprint{}, err
	}
	return runtimesession.ProcessFingerprint{PID: pid, StartToken: token}, nil
}
