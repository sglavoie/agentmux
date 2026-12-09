package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func runGit(ctx context.Context, directory string, timeout time.Duration, args ...string) ([]byte, error) {
	return runGitInput(ctx, directory, timeout, "", args...)
}

func runGitInput(ctx context.Context, directory string, timeout time.Duration, input string, args ...string) ([]byte, error) {
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(commandCtx, "git", append([]string{"-C", directory}, args...)...)
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		name := gitSubcommand(args)
		if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("git %s timed out after %s: %w", name, timeout, context.DeadlineExceeded)
		}
		// What Git printed before failing is returned with the error: for a
		// command whose exit status is an answer (merge-tree's 1 for a
		// conflict), the output is the rest of that answer.
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return stdout.Bytes(), fmt.Errorf("git %s failed: %w: %s", name, err, text)
		}
		return stdout.Bytes(), fmt.Errorf("git %s failed: %w", name, err)
	}
	return stdout.Bytes(), nil
}

// gitSubcommand names a failed command by its subcommand, past any global
// option such as --no-optional-locks or -c and its setting.
func gitSubcommand(args []string) string {
	for index := 0; index < len(args); index++ {
		switch {
		case args[index] == "-c":
			index++
		case !strings.HasPrefix(args[index], "-"):
			return args[index]
		}
	}
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func gitLine(ctx context.Context, directory string, timeout time.Duration, args ...string) (string, error) {
	out, err := runGit(ctx, directory, timeout, args...)
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(out))
	if line == "" || strings.Contains(line, "\n") {
		return "", errors.New("unexpected Git output")
	}
	return line, nil
}

func pathOccupied(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("worktree: inspecting destination %s: %w", path, err)
	}
	return true, nil
}

func canonicalDirectory(path string) (string, error) {
	canonical, err := canonicalPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", canonical)
	}
	return canonical, nil
}

func canonicalPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("empty path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return filepath.Clean(abs), nil
}

func shortSlug(value string) string {
	value = slug(value, "session")
	if len(value) > 12 {
		return value[:12]
	}
	return value
}

func slug(value, fallback string) string {
	var out []rune
	previousDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			out = append(out, r)
			previousDash = false
			continue
		}
		if !previousDash {
			out = append(out, '-')
			previousDash = true
		}
	}
	result := strings.Trim(string(out), "-.")
	if result == "" {
		return fallback
	}
	return result
}
