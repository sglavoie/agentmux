package projectresolve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (p realGitMetadataProvider) GitMetadata(dir string) (gitMetadata, error) {
	meta, err := p.gitMetadata(dir)
	if err != nil {
		slog.Debug("projectresolve: git metadata skipped", "dir", dir, "err", err)
		return gitMetadata{}, err
	}
	return meta, nil
}

func (p realGitMetadataProvider) gitMetadata(dir string) (gitMetadata, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return gitMetadata{}, fmt.Errorf("stat project dir: %w", err)
	}
	if !info.IsDir() {
		return gitMetadata{}, errors.New("project path is not a directory")
	}

	// The common directory rides along on the existing rev-parse rather than
	// costing a third command: this probe already runs once per configured
	// project under a worker cap, and family identity must not add a cycle.
	revParse, err := p.gitOutput(dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	if err != nil {
		return gitMetadata{}, err
	}
	root, commonDir, err := parseGitRevParseRoots(revParse)
	if err != nil {
		return gitMetadata{}, err
	}

	worktreeList, err := p.gitOutput(dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return gitMetadata{}, err
	}
	worktreeRoots, err := parseGitWorktreeListPorcelainZ(worktreeList)
	if err != nil {
		return gitMetadata{}, err
	}

	return gitMetadata{
		worktreeRoot:  root,
		worktreeRoots: worktreeRoots,
		commonDir:     commonDir,
	}, nil
}

func (p realGitMetadataProvider) gitOutput(dir string, args ...string) ([]byte, error) {
	timeout := p.timeout
	if timeout <= 0 {
		timeout = gitMetadataCommandTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	gitArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	// The "not a git repository" answer is read back out of stderr, so the
	// message must not be translated out from under the check.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("git %s timed out after %s", args[0], timeout)
		}
		stderrText := strings.TrimSpace(stderr.String())
		if isNotARepositoryStderr(stderrText) {
			return nil, fmt.Errorf("git %s: %w: %s", args[0], errNotARepository, stderrText)
		}
		if stderrText == "" {
			return nil, fmt.Errorf("git %s failed: %w", args[0], err)
		}
		return nil, fmt.Errorf("git %s failed: %w: %s", args[0], err, stderrText)
	}
	return stdout.Bytes(), nil
}

// isNotARepositoryStderr recognizes only the two refusals that mean "there is
// no repository here". Everything else Git can fail with — dubious ownership,
// a broken worktree link, a missing binary, a timeout — stays an unresolved
// identity, because those failures can occur *inside* a repository and reading
// them as "no repository" is the direction that grants access.
func isNotARepositoryStderr(stderrText string) bool {
	lowered := strings.ToLower(stderrText)
	return strings.Contains(lowered, "not a git repository") ||
		strings.Contains(lowered, "not a working tree")
}

// parseGitRevParseRoots reads the `--show-toplevel --git-common-dir` pair. Both
// paths are required: a run that answered only one of them is malformed output
// rather than a repository with half an identity, and degrading to no Git
// metadata is the fail-closed direction.
func parseGitRevParseRoots(out []byte) (root, commonDir string, err error) {
	text := strings.TrimRight(string(out), "\n")
	lines := strings.Split(text, "\n")
	if len(lines) != 2 {
		return "", "", fmt.Errorf("malformed git rev-parse output: got %d lines", len(lines))
	}
	for i, line := range lines {
		path := strings.TrimSuffix(line, "\r")
		if path == "" {
			return "", "", errors.New("malformed git rev-parse output: empty path")
		}
		lines[i] = filepath.Clean(path)
	}
	return lines[0], lines[1], nil
}

func parseGitWorktreeListPorcelainZ(out []byte) ([]string, error) {
	fields := strings.Split(string(out), "\x00")
	roots := make([]string, 0, len(fields))
	expectWorktree := true
	for _, field := range fields {
		if field == "" {
			expectWorktree = true
			continue
		}
		if expectWorktree {
			if !strings.HasPrefix(field, "worktree ") {
				return nil, fmt.Errorf("malformed git worktree output: expected worktree record, got %q", field)
			}
			root := strings.TrimPrefix(field, "worktree ")
			if root == "" {
				return nil, errors.New("malformed git worktree output: empty worktree path")
			}
			roots = append(roots, filepath.Clean(root))
			expectWorktree = false
			continue
		}
		if strings.HasPrefix(field, "worktree ") {
			return nil, fmt.Errorf("malformed git worktree output: missing entry separator before %q", field)
		}
	}
	if len(roots) == 0 {
		return nil, errors.New("malformed git worktree output: no worktree records")
	}
	return roots, nil
}
