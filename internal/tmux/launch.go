package tmux

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sglavoie/agentmux/internal/backend"
)

// running.
var ErrPartialLaunchRemains = errors.New("tmux: the failed launch's session may still be running")

// Launched is what one launch created.
type Launched = backend.Launched

// Launch starts spec in a new session.
func (b *Backend) Launch(spec backend.LaunchSpec) error {
	_, err := b.LaunchTarget(spec)
	return err
}

// LaunchTarget starts spec in a new session holding one pane and reports the
// exact target, so a runtime session can be committed without searching for
// it. The session, its title, and its metadata are created by one client
// invocation, which the server runs without interleaving another client, so
// the pane is never discoverable without its metadata. If that invocation
// fails or times out after the server created the session, the session is
// killed before the error is returned: a failed launch leaves nothing behind.
// When that kill fails too, the error wraps ErrPartialLaunchRemains.
func (b *Backend) LaunchTarget(spec backend.LaunchSpec) (Launched, error) {
	if err := validateLaunch(spec); err != nil {
		return Launched{}, err
	}
	name, err := newSessionName()
	if err != nil {
		return Launched{}, fmt.Errorf("tmux: naming session: %w", err)
	}
	newSession := []string{"new-session", "-d", "-s", name, "-P", "-F",
		strings.Join([]string{"#{session_id}", "#{pane_id}", "#{pane_pid}", "#{pid}", "#{start_time}"}, fieldSep)}
	if spec.Directory != "" {
		// tmux expands -c as a format: an unescaped '#' would make
		// `C#Tools` a title expansion and start the agent somewhere else.
		newSession = append(newSession, "-c", strings.ReplaceAll(spec.Directory, "#", "##"))
	}
	for _, k := range slices.Sorted(maps.Keys(spec.Env)) {
		newSession = append(newSession, "-e", k+"="+spec.Env[k])
	}
	newSession = append(newSession, "--")
	newSession = append(newSession, paneArgv(spec.Argv)...)
	target := "=" + name + ":"
	cmds := [][]string{
		newSession,
		{"set-option", "-t", target, titleOption, encodeString(spec.Title)},
	}
	if vars := encodeVars(spec.Vars); vars != "" {
		cmds = append(cmds, []string{"set-option", "-p", "-t", target, varsOption, vars})
	}
	var out string
	err = b.server.starting(func() error {
		var err error
		out, err = b.server.runChain(cmds)
		return err
	})
	var l Launched
	if err == nil {
		l, err = b.parseLaunched(out)
	}
	if err != nil {
		if cleanupErr := b.abandon(name); cleanupErr != nil {
			return Launched{}, fmt.Errorf("tmux: launch failed: %w; removing partial session %s also failed: %w; %w", err, name, cleanupErr, ErrPartialLaunchRemains)
		}
		return Launched{}, fmt.Errorf("tmux: launch failed (partial session %s removed): %w", name, err)
	}
	return l, nil
}

func (b *Backend) parseLaunched(out string) (Launched, error) {
	line, _, _ := strings.Cut(out, "\n")
	f := strings.Split(line, fieldSep)
	if len(f) != 5 {
		return Launched{}, fmt.Errorf("tmux: unexpected launch output %q", out)
	}
	group, pane := backend.GroupID(f[0]), backend.PaneID(f[1])
	pid, err := strconv.Atoi(f[2])
	if err != nil || groupID(group) != nil || paneOnly(pane) != nil {
		return Launched{}, fmt.Errorf("tmux: unexpected launch output %q", out)
	}
	return Launched{Group: group, Pane: pane, PID: pid, Instance: b.server.instance(f[3], f[4])}, nil
}

// abandon kills a session a failed launch may have created. A session that
// does not exist, or a server that is gone, is already clean.
func (b *Backend) abandon(name string) error {
	_, err := b.server.run([]string{"kill-session", "-t", "=" + name})
	if err == nil || errors.Is(err, ErrServerNotRunning) {
		return nil
	}
	var cmdErr *CommandError
	if errors.As(err, &cmdErr) && strings.Contains(cmdErr.Stderr, "can't find session") {
		return nil
	}
	return err
}

// paneArgv makes tmux execute argv directly. tmux runs a single argument
// through the shell as a command string, so a lone program is wrapped in
// `sh -c 'exec "$0"'`, which execs it unchanged.
func paneArgv(argv []string) []string {
	if len(argv) == 1 {
		return []string{"/bin/sh", "-c", `exec "$0"`, argv[0]}
	}
	return argv
}

func validateLaunch(spec backend.LaunchSpec) error {
	if len(spec.Argv) == 0 || spec.Argv[0] == "" {
		return errors.New("tmux: launch needs a program")
	}
	switch spec.Placement {
	case backend.PlacementDefault, backend.PlacementFirst, backend.PlacementBefore, backend.PlacementAfter:
	default:
		return fmt.Errorf("tmux: unknown placement %q", spec.Placement)
	}
	if spec.Directory != "" {
		// tmux silently falls back to another directory, so check first.
		if !filepath.IsAbs(spec.Directory) {
			return fmt.Errorf("tmux: launch directory %q must be absolute", spec.Directory)
		}
		info, err := os.Stat(spec.Directory)
		if err != nil {
			return fmt.Errorf("tmux: launch directory: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("tmux: launch directory %s is not a directory", spec.Directory)
		}
	}
	for k, v := range spec.Env {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return fmt.Errorf("tmux: invalid environment variable %q", k)
		}
	}
	for _, a := range spec.Argv {
		if strings.ContainsRune(a, 0) {
			return errors.New("tmux: argument contains NUL")
		}
	}
	return nil
}
