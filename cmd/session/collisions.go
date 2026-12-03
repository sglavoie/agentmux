package session

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sglavoie/agentmux/internal/cli"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

var sessionCollisionsJSON bool

var sessionCollisionsCmd = &cobra.Command{
	Use:   "collisions",
	Short: "List files that two or more live sessions' agents changed",
	Long: `Lists the collision radar: each file that the agents of two or more live
sessions changed within the collision window (defaults.collision_window,
two hours unless set), with the sessions involved, newest first.

The daemon learns which files an agent changed from its completed file-writing
tool calls: Claude Edit, Write, MultiEdit and NotebookEdit, Codex apply_patch,
and Copilot's edit and create tools. Shell commands are not counted, because a
command line does not say which files it writes. Sessions in separate
worktrees work on separate files and never collide.

The radar lives in the running daemon and is not kept across a restart. With
--json it reports {collisions: [{path, at, sessions: [{runtime_session_id,
title, at}]}]}, times in unix seconds.`,
	Example: `  amx session collisions
  amx session collisions --json`,
	Args: cobra.NoArgs,
	RunE: runSessionCollisions,
}

func init() {
	cli.AddJSONFlag(sessionCollisionsCmd, &sessionCollisionsJSON)
	sessionCmd.AddCommand(sessionCollisionsCmd)
}

// collisionReport is the `session collisions --json` data.
type collisionReport struct {
	Collisions []collisionEntry `json:"collisions"`
}

// collisionEntry is one file and every live session that changed it.
type collisionEntry struct {
	Path     string             `json:"path"`
	At       int64              `json:"at"`
	Sessions []collisionSession `json:"sessions"`
}

// collisionSession is one session in a collision. RuntimeSessionID is empty
// for a window no runtime session holds.
type collisionSession struct {
	RuntimeSessionID string `json:"runtime_session_id,omitempty"`
	Title            string `json:"title,omitempty"`
	At               int64  `json:"at"`
	windowID         int
}

func runSessionCollisions(cmd *cobra.Command, _ []string) error {
	response, err := sessionCommandsDaemon(protocol.Request{Type: protocol.TypeStateQuery})
	if err == nil && !response.OK {
		err = errors.New(response.Error)
	}
	if err != nil {
		return cli.CommandFailure(cmd, sessionCollisionsJSON, "daemon_unavailable",
			fmt.Errorf("the daemon did not answer, and the collision radar lives in it; `amx doctor` says why: %w", err))
	}
	report := buildCollisionReport(response.States)
	if sessionCollisionsJSON {
		return cli.WriteJSON(cmd, report)
	}
	return writeCollisionReport(cmd, report, time.Now())
}

// buildCollisionReport regroups the daemon's per-window collisions by file.
// A window's own collision list omits the window itself, but every window in a
// collision is a peer in another's list, so the union of peers is everyone.
func buildCollisionReport(states map[int]protocol.WindowStateSnapshot) collisionReport {
	byPath := map[string]map[int]collisionSession{}
	latest := map[string]int64{}
	for _, state := range states {
		for _, c := range state.Collisions {
			members := byPath[c.Path]
			if members == nil {
				members = map[int]collisionSession{}
				byPath[c.Path] = members
			}
			latest[c.Path] = max(latest[c.Path], c.At)
			for _, peer := range c.Peers {
				members[peer.WindowID] = collisionSession{
					RuntimeSessionID: peer.RuntimeSessionID, Title: peer.Title, At: peer.At, windowID: peer.WindowID,
				}
			}
		}
	}
	report := collisionReport{Collisions: []collisionEntry{}}
	for path, members := range byPath {
		entry := collisionEntry{Path: path, At: latest[path]}
		for _, member := range members {
			entry.Sessions = append(entry.Sessions, member)
		}
		slices.SortFunc(entry.Sessions, func(a, b collisionSession) int {
			if a.At != b.At {
				return int(b.At - a.At)
			}
			return a.windowID - b.windowID
		})
		report.Collisions = append(report.Collisions, entry)
	}
	slices.SortFunc(report.Collisions, func(a, b collisionEntry) int {
		if a.At != b.At {
			return int(b.At - a.At)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return report
}

func writeCollisionReport(cmd *cobra.Command, report collisionReport, now time.Time) error {
	var out strings.Builder
	if len(report.Collisions) == 0 {
		out.WriteString("No collisions: no file was changed by more than one live session.\n")
	}
	for i, entry := range report.Collisions {
		if i > 0 {
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "⚠ %s\n", entry.Path)
		for _, s := range entry.Sessions {
			name := s.Title
			if name == "" {
				name = "untitled session"
			}
			id := ""
			if s.RuntimeSessionID != "" {
				id = "  " + s.RuntimeSessionID
			}
			fmt.Fprintf(&out, "  %s  %s%s\n", name, collisionAge(now, s.At), id)
		}
	}
	if len(report.Collisions) > 0 {
		out.WriteString("\nTo keep agents apart, give one its own checkout: amx session fork-worktree.\n")
	}
	_, err := fmt.Fprint(cmd.OutOrStdout(), out.String())
	return err
}

// collisionAge says how long ago a change was, coarsely.
func collisionAge(now time.Time, at int64) string {
	age := now.Sub(time.Unix(at, 0))
	switch {
	case age < time.Minute:
		return "just now"
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", int(age/time.Minute))
	default:
		return fmt.Sprintf("%dh%02dm ago", int(age/time.Hour), int(age%time.Hour/time.Minute))
	}
}
