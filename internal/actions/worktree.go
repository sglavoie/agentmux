package actions

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sglavoie/agentmux/internal/worktree"
)

func lifecycleManager(deps Dependencies) WorktreeLifecycle {
	if deps.WorktreeManager != nil {
		return deps.WorktreeManager
	}
	return worktree.NewManager()
}

func worktreeOpenAvailability(deps Dependencies, request Request, requireProject bool) Availability {
	if request.Worktree == nil {
		return Availability{Available: true}
	}
	entry := *request.Worktree
	if !entry.Exists {
		return Availability{Reason: "worktree checkout is missing"}
	}
	if requireProject {
		if _, ok := configuredWorktreeProject(deps.Config, entry); !ok {
			return Availability{Reason: "worktree does not match a configured project"}
		}
	}
	return Availability{Available: true}
}

func worktreeRemoveAvailability(request Request) Availability {
	if request.Worktree == nil {
		return Availability{Available: true}
	}
	entry := *request.Worktree
	if entry.Usage.Live || entry.Usage.Looping {
		return Availability{Reason: "worktree is active"}
	}
	if entry.Locked {
		return Availability{Reason: "worktree is locked"}
	}
	if entry.Dirty {
		return Availability{Reason: "worktree is dirty"}
	}
	if entry.Ignored {
		return Availability{Reason: "worktree contains ignored files"}
	}
	if !entry.Exists {
		if parameterBool(request.Parameters, "delete_branch") && entry.Classification == worktree.ClassificationMissing {
			return Availability{Available: true}
		}
		return Availability{Reason: "worktree checkout is missing"}
	}
	if entry.Detached {
		return Availability{Reason: "worktree is detached; attach HEAD to a branch before removing it"}
	}
	if !entry.Actionable || !entry.GitAvailable || !entry.StatusAvailable {
		return Availability{Reason: "worktree Git safety facts are unavailable"}
	}
	return Availability{Available: true}
}

func worktreeForgetAvailability(request Request) Availability {
	if request.Worktree == nil {
		return Availability{Available: true}
	}
	entry := *request.Worktree
	if entry.Exists && entry.Classification != worktree.ClassificationMetadataInvalid {
		return Availability{Reason: "healthy metadata for a present checkout cannot be forgotten"}
	}
	return Availability{Available: true}
}

func listWorktrees(ctx context.Context, deps Dependencies) (Result, error) {
	entries, inventoryWarning := lifecycleManager(deps).List(ctx)
	if inventoryWarning != nil && len(entries) == 0 {
		return Result{}, &Error{Code: "git_unavailable", Action: WorktreeList, Message: inventoryWarning.Error()}
	}
	snapshot := probeWorktreeUsage(deps, entries)
	if inventoryWarning != nil {
		snapshot.warnings = append(snapshot.warnings, "inventory: "+inventoryWarning.Error())
	}
	for index := range entries {
		key := entryKey(entries[index])
		entries[index].Usage.Live = len(snapshot.live[key]) > 0
		entries[index].Usage.Looping = len(snapshot.loops[key]) > 0
	}
	worktree.SortEntries(entries)
	views := make([]WorktreeView, 0, len(entries))
	for _, entry := range entries {
		views = append(views, worktreeView(entry, snapshot))
	}
	return Result{Message: fmt.Sprintf("listed %d managed worktree(s)", len(views)), Data: map[string]any{
		"worktrees": views, "warnings": sortedStrings(snapshot.warnings),
	}}, nil
}

func showWorktree(ctx context.Context, deps Dependencies, request Request) (Result, error) {
	entry, err := resolveWorktree(ctx, deps, request, WorktreeShow)
	if err != nil {
		return Result{}, err
	}
	snapshot := probeWorktreeUsage(deps, []worktree.Entry{entry})
	return Result{Message: "showing managed worktree", Data: map[string]any{
		"worktree": worktreeView(entry, snapshot), "warnings": sortedStrings(snapshot.warnings),
	}}, nil
}

func openWorktree(ctx context.Context, deps Dependencies, request Request, editor bool) (Result, error) {
	action := WorktreeShell
	if editor {
		action = WorktreeEditor
	}
	entry, err := resolveWorktree(ctx, deps, request, action)
	if err != nil {
		return Result{}, err
	}
	if !entry.Exists {
		return Result{}, &Error{Code: "metadata_invalid", Action: action, Message: "worktree checkout is missing"}
	}
	return deps.openUtility(action, editor, entry.Path)
}

func removeWorktree(ctx context.Context, deps Dependencies, request Request) (Result, error) {
	entry, err := resolveWorktree(ctx, deps, request, WorktreeRemove)
	if err != nil {
		return Result{}, err
	}
	snapshot := probeWorktreeUsage(deps, []worktree.Entry{entry})
	if len(snapshot.warnings) > 0 {
		return Result{}, &Error{Code: "probe_unavailable", Action: WorktreeRemove, Message: strings.Join(sortedStrings(snapshot.warnings), "; ")}
	}
	key := entryKey(entry)
	if len(snapshot.live[key]) > 0 || len(snapshot.loops[key]) > 0 {
		candidates := append(liveSessionCandidates(snapshot.live[key]), loopCandidates(snapshot.loops[key])...)
		return Result{}, &Error{Code: "worktree_active", Action: WorktreeRemove, Message: "worktree has a live session or active loop", Candidates: candidates}
	}
	selector := mutationSelector(request, entry)
	mutation, err := lifecycleManager(deps).Remove(ctx, selector, worktree.RemoveOptions{
		DeleteBranch:  parameterBool(request.Parameters, "delete_branch"),
		RequireMerged: parameterBool(request.Parameters, "require_merged"),
	})
	result := mutationActionResult(WorktreeRemove, "removed managed worktree", mutation)
	if err != nil {
		var partial *worktree.PartialMutationError
		if errors.As(err, &partial) {
			mapped := mapLifecycleError(WorktreeRemove, err)
			return result, &PartialResultError{ActionError: mapped}
		}
		return Result{}, mapLifecycleError(WorktreeRemove, err)
	}
	return result, nil
}

func forgetWorktree(ctx context.Context, deps Dependencies, request Request) (Result, error) {
	entry, err := resolveWorktree(ctx, deps, request, WorktreeForget)
	if err != nil {
		return Result{}, err
	}
	mutation, err := lifecycleManager(deps).Forget(ctx, mutationSelector(request, entry))
	result := mutationActionResult(WorktreeForget, "forgot worktree metadata", mutation)
	if err != nil {
		return Result{}, mapLifecycleError(WorktreeForget, err)
	}
	return result, nil
}

func resolveWorktree(ctx context.Context, deps Dependencies, request Request, action ID) (worktree.Entry, error) {
	if request.Worktree != nil {
		return *request.Worktree, nil
	}
	entry, err := lifecycleManager(deps).Resolve(ctx, request.Selector)
	if err != nil {
		return worktree.Entry{}, mapLifecycleError(action, err)
	}
	return entry, nil
}

func mapLifecycleError(action ID, err error) *Error {
	var selectorErr *worktree.SelectorError
	if errors.As(err, &selectorErr) {
		code := "not_found"
		if errors.Is(err, worktree.ErrSelectorAmbiguous) {
			code = "ambiguous_selector"
		}
		candidates := make([]Candidate, 0, len(selectorErr.Candidates))
		for _, entry := range selectorErr.Candidates {
			candidates = append(candidates, Candidate{ID: entry.ID, DisplayName: worktreeTitle(entry), CanonicalPath: entry.Path})
		}
		return &Error{Code: code, Action: action, Message: err.Error(), Candidates: candidates, Cause: err}
	}
	code := "git_unavailable"
	switch {
	case (action == WorktreeDiff || action == WorktreeLand) && errors.Is(err, worktree.ErrSourceBranchMissing):
		// Neither a review nor a landing found a branch unmerged, so the
		// cleanup code for this would mislead.
		code = "source_branch_missing"
	case errors.Is(err, worktree.ErrNothingToLand):
		code = "nothing_to_land"
	case errors.Is(err, worktree.ErrLandDiverged):
		code = "branch_diverged"
	case errors.Is(err, worktree.ErrSourceDirty):
		code = "source_dirty"
	case errors.Is(err, worktree.ErrSourceBusy):
		code = "source_busy"
	case errors.Is(err, worktree.ErrWorktreeDetached):
		code = "worktree_detached"
	case errors.Is(err, worktree.ErrWorktreeDirty):
		code = "worktree_dirty"
	case errors.Is(err, worktree.ErrWorktreeBusy):
		code = "worktree_busy"
	case errors.Is(err, worktree.ErrWorktreeLocked):
		code = "worktree_locked"
	case errors.Is(err, worktree.ErrBranchUnmerged), errors.Is(err, worktree.ErrSourceBranchMissing):
		code = "branch_unmerged"
	case errors.Is(err, worktree.ErrMetadataInvalid), errors.Is(err, worktree.ErrMetadataMissing), errors.Is(err, worktree.ErrForgetRefused), errors.Is(err, worktree.ErrWorktreeMissing):
		code = "metadata_invalid"
	case errors.Is(err, worktree.ErrGitUnavailable), errors.Is(err, worktree.ErrBranchMissing):
		code = "git_unavailable"
	}
	return &Error{Code: code, Action: action, Message: err.Error()}
}

func mutationSelector(request Request, entry worktree.Entry) string {
	if selector := strings.TrimSpace(request.Selector); selector != "" {
		return selector
	}
	return entry.ID
}

func mutationActionResult(action ID, message string, mutation worktree.MutationResult) Result {
	return Result{Action: action, Changed: mutation.CheckoutRemoved || mutation.BranchDeleted || mutation.MetadataForgotten, Message: message, Data: map[string]any{"mutation": mutation}}
}

func worktreeTitle(entry worktree.Entry) string {
	if entry.ProjectLabel != "" {
		return entry.ProjectLabel + " worktree"
	}
	if entry.Branch != "" {
		return entry.Branch
	}
	return entry.ID
}

func warningStrings(values ...error) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value != nil {
			out = append(out, value.Error())
		}
	}
	return sortedStrings(out)
}

func sortedStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}
