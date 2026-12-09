package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

func removeGitWorktree(ctx context.Context, result Result) error {
	if strings.TrimSpace(result.Path) == "" || strings.TrimSpace(result.SourceRoot) == "" {
		return errors.New("worktree: cleanup is missing checkout path or source root")
	}
	branch, branchRef, err := unusedBranchAtBase(ctx, result)
	if err != nil {
		return err
	}
	if err := revalidateUnusedCheckout(ctx, result, branch); err != nil {
		return err
	}
	// Keep the sidecar until every Git step succeeds. A failed removal or
	// branch deletion must remain discoverable and retryable by stable ID.
	removeArgs := []string{"worktree", "remove"}
	info, err := os.Lstat(result.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A failed creation can leave a Git registration after its checkout
		// disappeared. Git requires --force to unregister that missing path.
		removeArgs = append(removeArgs, "--force")
	case err != nil:
		return fmt.Errorf("worktree: inspecting unused checkout %s: %w", result.Path, err)
	case !info.IsDir():
		return fmt.Errorf("worktree: unused checkout %s is not a directory", result.Path)
	default:
		operation, err := checkoutOperation(ctx, runGit, result.Path)
		if err != nil {
			return err
		}
		if operation != "" {
			return fmt.Errorf("%w: finish or abort %s in %s first", ErrWorktreeBusy, operation, result.Path)
		}
		status, err := runGit(ctx, result.Path, gitProbeTimeout, statusArgs()...)
		if err != nil {
			return fmt.Errorf("%w: checking unused checkout status: %w", ErrGitUnavailable, err)
		}
		if len(status) != 0 {
			return ErrWorktreeDirty
		}
		if err := checkRemovalIndex(ctx, runGit, result.Path); err != nil {
			return err
		}
		ignored, err := hasIgnoredFiles(ctx, runGit, result.Path)
		if err != nil {
			return fmt.Errorf("worktree: checking ignored files before removing unused checkout %s: %w", result.Path, err)
		}
		if ignored {
			return fmt.Errorf("%w: unused checkout contains ignored files that Git would delete", ErrWorktreeDirty)
		}
	}
	removeArgs = append(removeArgs, result.Path)
	if _, err := runGit(ctx, result.SourceRoot, gitCommandTimeout, removeArgs...); err != nil {
		return fmt.Errorf("worktree: removing unused checkout %s: %w", result.Path, err)
	}
	if branchRef != "" {
		if err := deleteUnusedBranch(ctx, result.SourceRoot, branch, branchRef, result.BaseCommit); err != nil {
			return err
		}
	}
	metadataPath := strings.TrimSpace(result.MetadataPath)
	if metadataPath == "" {
		metadataPath = SidecarPath(result.Path)
	}
	if err := os.Remove(metadataPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("worktree: removing metadata %s: %w", metadataPath, err)
	}
	return nil
}

// Check before removing the checkout so a branch with new commits keeps its
// checkout too. The later conditional delete covers movement after this read.
func unusedBranchAtBase(ctx context.Context, result Result) (string, string, error) {
	if strings.TrimSpace(result.Branch) == "" {
		return "", "", nil
	}
	branch, ref, err := localBranch(result.Branch)
	if err != nil {
		return "", "", fmt.Errorf("worktree: invalid unused branch: %w", err)
	}
	if strings.TrimSpace(result.BaseCommit) == "" {
		return "", "", fmt.Errorf("worktree: cleanup is missing the creation commit for %s", branch)
	}
	current, err := gitLineWith(ctx, runGit, result.SourceRoot, gitProbeTimeout, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", "", fmt.Errorf("worktree: resolving unused branch %s: %w", branch, err)
	}
	if current != result.BaseCommit {
		return "", "", fmt.Errorf("%w: %s is at %s, expected %s", ErrUnusedBranchMoved, branch, current, result.BaseCommit)
	}
	return branch, ref, nil
}

func deleteUnusedBranch(ctx context.Context, sourceRoot, branch, ref, baseCommit string) error {
	porcelain, err := runGit(ctx, sourceRoot, gitProbeTimeout, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return fmt.Errorf("worktree: checking unused branch %s: %w", branch, err)
	}
	records, err := parseWorktreePorcelain(porcelain)
	if err != nil {
		return fmt.Errorf("worktree: checking unused branch %s: %w", branch, err)
	}
	for _, record := range records {
		if record.Branch == branch {
			return fmt.Errorf("worktree: keeping unused branch %s because it is checked out at %s", branch, record.Path)
		}
		operation, err := branchOperation(ctx, runGit, record.Path, ref)
		if err != nil {
			return err
		}
		if operation != "" {
			return fmt.Errorf("worktree: keeping unused branch %s because %s uses it at %s", branch, operation, record.Path)
		}
	}
	// Git compares the current tip with baseCommit under its ref lock. A
	// concurrent commit makes this fail while preserving the branch and sidecar.
	if _, err := runGit(ctx, sourceRoot, gitCommandTimeout, "update-ref", "-d", ref, baseCommit); err != nil {
		return fmt.Errorf("worktree: deleting unused branch %s only at its creation commit: %w", branch, err)
	}
	return nil
}
