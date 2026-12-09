package tmux

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChecksumsMayNotLeaveTheRuntime(t *testing.T) {
	t.Parallel()

	sum := strings.Repeat("a", 64)
	for _, data := range []string{
		sum + "  ../bin/tmux\n" + sum + "  bin/tmux\n",
		sum + "  /bin/tmux\n" + sum + "  bin/tmux\n",
		sum + "  licenses/tmux\n",
		"short  bin/tmux\n",
		sum + " bin/tmux\n",
	} {
		if _, err := parseChecksums([]byte(data)); err == nil {
			t.Errorf("parseChecksums accepted %q", data)
		}
	}
}

func TestPathTmuxServesAStandaloneCommandLine(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	installed := fakeExecutable(t)
	opts.LookPath = func(string) (string, error) { return installed, nil }

	rt, _, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatalf("ResolveRuntime: %v", err)
	}
	if rt.Binary != installed || rt.Source != SourcePath || rt.Verified {
		t.Fatalf("runtime = %+v, want the unverified tmux on PATH", rt)
	}
}

func TestOldPathTmuxIsRefusedWithWhatToDo(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	installed := fakeExecutable(t)
	opts.LookPath = func(string) (string, error) { return installed, nil }
	opts.Version = func(string) (string, error) { return "3.3a", nil }

	_, _, err := ResolveRuntime(opts)
	if !IsNoRuntime(err) {
		t.Fatalf("ResolveRuntime = %v, want a NoRuntimeError", err)
	}
	for _, want := range []string{"tmux 3.3a is older than 3.5", "bundled runtime: not present", "brew install tmux", "[defaults.tmux] path", "Agent Mux.app"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not say %q:\n%v", want, err)
		}
	}
}

func TestMissingTmuxNamesEveryPlaceTried(t *testing.T) {
	t.Parallel()

	_, candidates, err := ResolveRuntime(isolated(t))
	if !IsNoRuntime(err) {
		t.Fatalf("ResolveRuntime = %v, want a NoRuntimeError", err)
	}
	if len(candidates) != 2 || candidates[0].Source != SourceBundled || candidates[1].Source != SourcePath {
		t.Fatalf("candidates = %+v", candidates)
	}
	if !strings.Contains(err.Error(), "PATH: tmux not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestAnExplicitChoiceIsNeverSilentlyReplaced(t *testing.T) {
	t.Parallel()

	onPath := fakeExecutable(t)
	for name, configure := range map[string]func(*RuntimeOptions){
		"configuration": func(o *RuntimeOptions) { o.Configured = "/nonexistent/tmux" },
		"environment": func(o *RuntimeOptions) {
			o.Getenv = func(key string) string {
				if key == BinaryEnv {
					return "/nonexistent/tmux"
				}
				return ""
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			opts := isolated(t)
			opts.LookPath = func(string) (string, error) { return onPath, nil }
			configure(&opts)
			_, candidates, err := ResolveRuntime(opts)
			if !IsNoRuntime(err) {
				t.Fatalf("ResolveRuntime = %v: a mistyped explicit tmux must fail, not run the one on PATH", err)
			}
			if len(candidates) != 1 || candidates[0].Problem != "not an executable file" {
				t.Fatalf("candidates = %+v", candidates)
			}
		})
	}
}

func TestConfiguredTmuxWinsOverTheBundle(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	bundle := fakeBundle(t, "3.7c", "pinned tmux")
	opts.Getenv = func(key string) string {
		if key == RuntimeEnv {
			return bundle
		}
		return ""
	}
	opts.Configured = fakeExecutable(t)

	rt, _, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Source != SourceConfigured || rt.Binary != opts.Configured {
		t.Fatalf("runtime = %+v, want the configured one", rt)
	}
}

// shortDir is a private directory with a path short enough for a socket.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "amx-rt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestARunningServerKeepsTheTmuxItWasStartedWith(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "tmux.sock")
	started := fakeExecutable(t)
	if err := os.WriteFile(filepath.Join(dir, pinName), []byte(started+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// What a fresh resolution would pick now: another tmux, as after an app
	// update that ships a new runtime.
	updated := fakeExecutable(t)
	t.Setenv(BinaryEnv, updated)
	t.Cleanup(func() { binaryVersionForTest = nil })
	binaryVersionForTest = func(string) (string, error) { return "3.7c", nil }

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	got, err := serverBinary(dir, socket)
	if err != nil {
		t.Fatalf("serverBinary: %v", err)
	}
	if got != started {
		t.Fatalf("a live server was handed %s; it must keep %s", got, started)
	}
	if PinnedBinary(dir) != started {
		t.Fatalf("the record of a live server was rewritten to %s", PinnedBinary(dir))
	}

	// Once the server is gone the next one starts with the current runtime,
	// but choosing it records nothing: only a launch that starts a server
	// with it does.
	_ = listener.Close()
	_ = os.Remove(socket)
	got, err = serverBinary(dir, socket)
	if err != nil {
		t.Fatalf("serverBinary after the server ended: %v", err)
	}
	if got != updated {
		t.Fatalf("after the server ended: binary %s, want %s", got, updated)
	}
	if PinnedBinary(dir) != started {
		t.Fatalf("choosing a binary rewrote the record to %s before any server ran it", PinnedBinary(dir))
	}
}

// A running server nobody recorded is reached with what resolves now, but is
// not credited with it: the record stays absent, which status reports as an
// unknown tmux.
func TestAnUnrecordedRunningServerStaysUnrecorded(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "tmux.sock")
	resolved := fakeExecutable(t)
	t.Setenv(BinaryEnv, resolved)
	t.Cleanup(func() { binaryVersionForTest = nil })
	binaryVersionForTest = func(string) (string, error) { return "3.7c", nil }

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	got, err := serverBinary(dir, socket)
	if err != nil {
		t.Fatalf("serverBinary: %v", err)
	}
	if got != resolved {
		t.Fatalf("serverBinary = %s, want the resolved %s", got, resolved)
	}
	if _, err := os.Stat(filepath.Join(dir, pinName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a server nobody recorded was recorded as running %s (stat err %v)", PinnedBinary(dir), err)
	}
}

// Two processes installing the same bundled build race to rename their copy
// into place; the one that loses finds a verified copy there and uses it.
func TestARuntimeInstalledConcurrentlyIsAccepted(t *testing.T) {
	bundle := fakeBundle(t, "3.7c", "#!/bin/sh\necho tmux 3.7c\n")
	sums, err := os.ReadFile(filepath.Join(bundle, checksumsName))
	if err != nil {
		t.Fatal(err)
	}
	files, err := parseChecksums(sums)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "runtime", "tmux-3.7c-x")
	t.Cleanup(func() { beforeRuntimeRenameForTest = nil })
	install := func(tamper bool) error {
		beforeRuntimeRenameForTest = func() {
			beforeRuntimeRenameForTest = nil
			if err := copyRuntime(bundle, target, files, sums); err != nil {
				t.Fatalf("competing install: %v", err)
			}
			if tamper {
				if err := os.WriteFile(filepath.Join(target, bundledBinary), []byte("altered"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
		}
		return copyRuntime(bundle, target, files, sums)
	}

	if err := install(false); err != nil {
		t.Fatalf("losing the race to an identical copy failed the install: %v", err)
	}
	if err := verifyFiles(target, files); err != nil {
		t.Fatalf("installed copy: %v", err)
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	if err := install(true); err == nil {
		t.Fatal("a competing copy that does not verify was accepted")
	}
}

func TestAStaleSocketIsNotARunningServer(t *testing.T) {
	t.Parallel()

	dir := shortDir(t)
	socket := filepath.Join(dir, "tmux.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	if !Listening(socket) {
		t.Fatal("a listening socket is not reported as running")
	}
	// Closing a Go listener removes the socket file; a killed tmux leaves it.
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = listener.Close()
	if _, err := os.Stat(socket); err != nil {
		t.Fatalf("the stale socket is gone: %v", err)
	}
	if Listening(socket) {
		t.Fatal("a stale socket is reported as a running server")
	}
}

func TestARecordThatNamesNothingIsIgnored(t *testing.T) {
	t.Parallel()

	dir := shortDir(t)
	for _, content := range []string{"", "tmux\n", "/nonexistent/tmux\n", dir + "\n"} {
		if err := os.WriteFile(filepath.Join(dir, pinName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := PinnedBinary(dir); got != "" {
			t.Errorf("PinnedBinary with record %q = %q, want empty", content, got)
		}
	}
}
