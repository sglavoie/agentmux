package tmux

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTmuxUnexpectedServerExitIsReportedAsAbsent(t *testing.T) {
	t.Parallel()

	err := &CommandError{Stderr: "server exited unexpectedly"}
	if !errors.Is(err, ErrServerNotRunning) {
		t.Fatalf("tmux exited while accepting a client: %v, want ErrServerNotRunning", err)
	}
}

// fakeBundle writes a bundled runtime: an executable, its VERSION, and
// checksums over both the executable and a license file.
func fakeBundle(t *testing.T, version, body string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tmux")
	write := func(rel, content string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("bin/tmux", body, 0o755)
	write("licenses/tmux", "ISC", 0o644)
	write("VERSION", "tmux="+version+"\nlibevent=2.1.13-stable\n", 0o644)
	sum := func(content string) string {
		digest := sha256.Sum256([]byte(content))
		return hex.EncodeToString(digest[:])
	}
	write("SHA256SUMS", sum(body)+"  bin/tmux\n"+sum("ISC")+"  licenses/tmux\n", 0o644)
	return dir
}

func fakeExecutable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// isolated is a resolution that reads nothing of the machine running the
// test: no environment, no PATH, no executable-relative bundle.
func isolated(t *testing.T) RuntimeOptions {
	t.Helper()
	return RuntimeOptions{
		Getenv:     func(string) string { return "" },
		Executable: filepath.Join(t.TempDir(), "bin", "amx"),
		Root:       filepath.Join(t.TempDir(), "runtime"),
		LookPath:   func(string) (string, error) { return "", errors.New("not found") },
		Version:    func(string) (string, error) { return "3.7c", nil },
	}
}

func candidate(t *testing.T, candidates []Candidate, source RuntimeSource) Candidate {
	t.Helper()
	for _, c := range candidates {
		if c.Source == source {
			return c
		}
	}
	t.Fatalf("no %s candidate in %+v", source, candidates)
	return Candidate{}
}

func TestSupportedVersion(t *testing.T) {
	t.Parallel()

	for version, want := range map[string]bool{
		"3.5": true, "3.5a": true, "3.7c": true, "4.0": true, "next-3.8": true, "3.10": true,
		"3.4": false, "3.3a": false, "2.9": false, "": false, "master": false, "openbsd-7.6": false, "3": false,
	} {
		if got := SupportedVersion(version); got != want {
			t.Errorf("SupportedVersion(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestBundledRuntimeIsVerifiedAndInstalledOutsideTheBundle(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	bundle := fakeBundle(t, "3.7c", "pinned tmux")
	opts.Getenv = func(key string) string {
		if key == RuntimeEnv {
			return bundle
		}
		return ""
	}

	rt, _, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatalf("ResolveRuntime: %v", err)
	}
	if rt.Source != SourceBundled || !rt.Verified || rt.Version != "3.7c" {
		t.Fatalf("runtime = %+v, want the verified bundled 3.7c", rt)
	}
	if strings.HasPrefix(rt.Binary, bundle) || !strings.HasPrefix(rt.Binary, opts.Root+string(filepath.Separator)) {
		t.Fatalf("the runtime runs from %s; it must be the copy under %s, not the bundle, so replacing the app never touches a running server's executable", rt.Binary, opts.Root)
	}
	if body, err := os.ReadFile(rt.Binary); err != nil || string(body) != "pinned tmux" {
		t.Fatalf("installed executable = %q, %v", body, err)
	}
	if info, err := os.Stat(rt.Binary); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("installed executable is not executable: %v, %v", info, err)
	}

	// Removing the whole bundle, as an uninstall or an update does, leaves
	// the installed copy usable by an amx started without the app.
	if err := os.RemoveAll(bundle); err != nil {
		t.Fatal(err)
	}
	opts.Getenv = func(string) string { return "" }
	again, candidates, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatalf("ResolveRuntime without the bundle: %v\n%+v", err, candidates)
	}
	if again.Binary != rt.Binary || again.Source != SourceInstalled || !again.Verified {
		t.Fatalf("runtime without the bundle = %+v, want the installed copy %s", again, rt.Binary)
	}
}

func TestBundledRuntimeBesideTheExecutableNeedsNoEnvironment(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	bundle := fakeBundle(t, "3.7c", "pinned tmux")
	resources := filepath.Dir(bundle)
	if err := os.MkdirAll(filepath.Join(resources, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts.Executable = filepath.Join(resources, "bin", "amx")

	rt, _, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatalf("ResolveRuntime: %v", err)
	}
	if rt.Source != SourceBundled {
		t.Fatalf("runtime = %+v, want the bundle beside the executable", rt)
	}
}

// The app's bundles list VERSION among the checksums; it is installed once.
func TestABundleThatChecksumsItsVersionInstalls(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	bundle := fakeBundle(t, "3.7c", "pinned tmux")
	version, err := os.ReadFile(filepath.Join(bundle, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(version)
	sums, err := os.OpenFile(filepath.Join(bundle, "SHA256SUMS"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sums.WriteString(hex.EncodeToString(digest[:]) + "  VERSION\n"); err != nil {
		t.Fatal(err)
	}
	_ = sums.Close()
	opts.Getenv = func(key string) string {
		if key == RuntimeEnv {
			return bundle
		}
		return ""
	}

	rt, candidates, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatalf("ResolveRuntime: %v\n%+v", err, candidates)
	}
	if got, _ := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(rt.Binary)), "VERSION")); string(got) != string(version) {
		t.Fatalf("installed VERSION = %q", got)
	}

	// A VERSION altered after signing no longer names what was verified.
	if err := os.WriteFile(filepath.Join(bundle, "VERSION"), []byte("tmux=9.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts.Root = filepath.Join(t.TempDir(), "runtime")
	if _, _, err := ResolveRuntime(opts); !IsNoRuntime(err) {
		t.Fatalf("a bundle with an altered VERSION resolved: %v", err)
	}
}

func TestTamperedBundleIsRefused(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	bundle := fakeBundle(t, "3.7c", "pinned tmux")
	if err := os.WriteFile(filepath.Join(bundle, "bin", "tmux"), []byte("something else"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts.Getenv = func(key string) string {
		if key == RuntimeEnv {
			return bundle
		}
		return ""
	}

	_, candidates, err := ResolveRuntime(opts)
	if !IsNoRuntime(err) {
		t.Fatalf("ResolveRuntime = %v, want a NoRuntimeError", err)
	}
	if problem := candidate(t, candidates, SourceBundled).Problem; !strings.Contains(problem, "bin/tmux does not match its checksum") {
		t.Fatalf("bundled candidate problem = %q", problem)
	}
	if entries, _ := os.ReadDir(opts.Root); len(entries) != 0 {
		t.Fatalf("a refused bundle left files under the runtime root: %v", entries)
	}
}

func TestTamperedInstalledCopyIsReplacedFromTheBundle(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	bundle := fakeBundle(t, "3.7c", "pinned tmux")
	opts.Getenv = func(key string) string {
		if key == RuntimeEnv {
			return bundle
		}
		return ""
	}
	rt, _, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rt.Binary, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rt.Binary, []byte("tampered"), 0o700); err != nil {
		t.Fatal(err)
	}

	healed, _, err := ResolveRuntime(opts)
	if err != nil {
		t.Fatalf("ResolveRuntime over a tampered copy: %v", err)
	}
	if body, _ := os.ReadFile(healed.Binary); string(body) != "pinned tmux" || !healed.Verified {
		t.Fatalf("the tampered copy was used as it was: %q, %+v", body, healed)
	}
	// The altered directory was renamed aside rather than written over, and
	// removed once the healed copy was in place.
	retired, _ := filepath.Glob(filepath.Dir(filepath.Dir(healed.Binary)) + ".retired-*")
	if len(retired) != 0 {
		t.Fatalf("retired copies = %v, want none left behind", retired)
	}
}

func TestARetiredCopyLeftByAnEarlierInstallIsRemoved(t *testing.T) {
	t.Parallel()

	opts := isolated(t)
	bundle := fakeBundle(t, "3.7c", "pinned tmux")
	opts.Getenv = func(key string) string {
		if key == RuntimeEnv {
			return bundle
		}
		return ""
	}
	leftover := filepath.Join(opts.Root, "tmux-3.7b-0123456789abcdef.retired-abc", "bin")
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(opts.Root, "notes.retired-keep")
	if err := os.WriteFile(unrelated, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := ResolveRuntime(opts); err != nil {
		t.Fatal(err)
	}
	if retired, _ := filepath.Glob(filepath.Join(opts.Root, "tmux-*.retired-*")); len(retired) != 0 {
		t.Fatalf("retired copies = %v, want none left behind", retired)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("a file that is not a retired runtime was removed: %v", err)
	}
}
