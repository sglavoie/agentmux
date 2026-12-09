package worktree

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/cli"
	"github.com/sglavoie/agentmux/internal/worktree"
	"github.com/spf13/cobra"
)

// worktreeListHint ends an error about a selector that named nothing, so
// the operator learns where the selectable worktrees are listed.
const worktreeListHint = "`amx worktree list` shows every managed worktree"

func worktreeCommandError(cmd *cobra.Command, jsonOutput bool, result actions.Result, err error) error {
	var partial *actions.PartialResultError
	if errors.As(err, &partial) {
		data := worktreeActionData{Action: result.Action, Changed: result.Changed, Message: result.Message, Data: result.Data}
		if jsonOutput {
			return cli.WriteJSONPartial(cmd, data, partial)
		}
		if result.Message != "" {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), result.Message)
		}
		return partial
	}
	var actionErr *actions.Error
	if errors.As(err, &actionErr) {
		// Both output modes carry the hint: a JSON caller relaying the
		// message to a person needs the next step as much as a terminal does.
		var selectorErr *worktree.SelectorError
		if errors.As(actionErr, &selectorErr) && errors.Is(selectorErr, worktree.ErrSelectorNotFound) {
			hinted := *actionErr
			hinted.Message += "; " + worktreeListHint
			actionErr = &hinted
		}
		if !jsonOutput {
			return cli.ActionErrorText(actionErr)
		}
		candidates := make([]cli.Candidate, 0, len(actionErr.Candidates))
		for _, candidate := range actionErr.Candidates {
			candidates = append(candidates, cli.Candidate{ID: candidate.ID, DisplayName: candidate.DisplayName, CanonicalPath: candidate.CanonicalPath})
		}
		parameters := make([]cli.ParameterHelp, 0, len(actionErr.MissingParameters))
		for _, parameter := range actionErr.MissingParameters {
			parameters = append(parameters, cli.ParameterHelp{Name: parameter.Name, Description: parameter.Description, Required: parameter.Required})
		}
		return cli.WriteJSONError(cmd, cli.JSONError{Code: actionErr.Code, Message: actionErr.Message, Candidates: candidates, Parameters: parameters})
	}
	return cli.CommandFailure(cmd, jsonOutput, "action_failed", err)
}

// worktreeReopenLiveSession is the live session --live-session, or its
// deprecated alias --session, names; the canonical flag wins when both are
// given.
func worktreeReopenLiveSession(cmd *cobra.Command) string {
	if value, _ := cmd.Flags().GetString("live-session"); strings.TrimSpace(value) != "" {
		return value
	}
	value, _ := cmd.Flags().GetString("session")
	return strings.TrimSpace(value)
}

func worktreeSelectorFromArgs(cmd *cobra.Command, jsonOutput bool, name string, args []string) (string, error) {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return "", cli.MissingParameter(cmd, jsonOutput, "selector", "stable ID, unique ID prefix, branch, or canonical path (see `amx worktree list`)")
	}
	if len(args) != 1 {
		return "", cli.CommandFailure(cmd, jsonOutput, "invalid_arguments", fmt.Errorf("worktree %s accepts exactly one selector", name))
	}
	return args[0], nil
}

type worktreeListData struct {
	Worktrees []actions.WorktreeView `json:"worktrees"`
	Warnings  []string               `json:"warnings"`
}

type worktreeShowData struct {
	Worktree actions.WorktreeView `json:"worktree"`
	Warnings []string             `json:"warnings"`
}

type worktreeActionData struct {
	Action  actions.ID     `json:"action"`
	Changed bool           `json:"changed"`
	Message string         `json:"message,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

func printWorktree(cmd *cobra.Command, view actions.WorktreeView) {
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "id: %s\n", view.ID)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "project: %s\n", displayWorktreeProject(view))
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "path: %s\n", view.Path)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "branch: %s\n", view.Branch)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "classification: %s\n", view.Classification)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "dirty: %t\n", view.Dirty)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "ignored_files: %t\n", view.Ignored)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "locked: %t\n", view.Locked)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "live_sessions: %d\n", len(view.LiveSessions))
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "active_loops: %d\n", view.LoopCount)
	writeWorktreeWarnings(cmd, view.Warnings)
}

func writeWorktreeWarnings(cmd *cobra.Command, warnings []string) {
	for _, warning := range warnings {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "warning: %s\n", warning)
	}
}

func displayWorktreeProject(view actions.WorktreeView) string {
	if view.ProjectLabel != "" {
		return view.ProjectLabel
	}
	return "-"
}

func worktreeState(view actions.WorktreeView) string {
	switch {
	case len(view.LiveSessions) > 0 || view.LoopCount > 0:
		return "active"
	case view.Dirty:
		return "dirty"
	case view.Ignored:
		return "ignored files"
	case !view.GitAvailable:
		return "unavailable"
	default:
		return "clean"
	}
}

// worktreeCompletionTimeout bounds the inventory a <Tab> waits for. Listing
// probes each worktree with git, and a shell prompt that hangs is worse than
// one that suggests nothing.
const worktreeCompletionTimeout = 2 * time.Second

// completeWorktreeSelectors suggests managed worktree IDs for the selector
// argument, each described by its branch and project, and nothing after it.
// It reads the inventory alone — no configuration or transcript
// index — and degrades to no suggestions on any failure.
func completeWorktreeSelectors(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	ctx, cancel := context.WithTimeout(context.Background(), worktreeCompletionTimeout)
	defer cancel()
	entries, _ := worktreeCommandsNewManager().List(ctx)
	var selectors []string
	for _, entry := range entries {
		if entry.ID == "" || !strings.HasPrefix(entry.ID, toComplete) {
			continue
		}
		description := strings.TrimSpace(strings.Join([]string{entry.Branch, entry.ProjectLabel}, " "))
		if description == "" {
			selectors = append(selectors, entry.ID)
			continue
		}
		selectors = append(selectors, entry.ID+"\t"+description)
	}
	return selectors, cobra.ShellCompDirectiveNoFileComp
}

func nonNilWorktreeViews(values []actions.WorktreeView) []actions.WorktreeView {
	if values == nil {
		return []actions.WorktreeView{}
	}
	return values
}

// joinProblems is the probe failures as one warning line, or nil when there
// are none.
func joinProblems(problems []error) error {
	if len(problems) == 0 {
		return nil
	}
	messages := make([]string, 0, len(problems))
	for _, problem := range problems {
		messages = append(messages, problem.Error())
	}
	return errors.New(strings.Join(messages, "; "))
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
