package tmux

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/atomicfile"
)

// The files of a bundled runtime.
const (
	checksumsName = "SHA256SUMS"
	versionName   = "VERSION"
	currentName   = "current"
	bundledBinary = "bin/tmux"
)

// installBundle verifies the bundled runtime in dir against its checksums and
// copies it under the runtime root, in a directory named after its version
// and checksums. A build already installed is verified in place and reused.
// The copy is what runs: a server started from it keeps its executable
// whatever happens to the app bundle afterwards.
func (o RuntimeOptions) installBundle(dir string) (Runtime, Candidate) {
	c := Candidate{Source: SourceBundled, Path: dir}
	fail := func(format string, args ...any) (Runtime, Candidate) {
		c.Problem = fmt.Sprintf(format, args...)
		return Runtime{}, c
	}
	if !filepath.IsAbs(dir) {
		return fail("not an absolute path")
	}
	sums, err := os.ReadFile(filepath.Join(dir, checksumsName))
	if err != nil {
		return fail("no checksums: %v", err)
	}
	files, err := parseChecksums(sums)
	if err != nil {
		return fail("%v", err)
	}
	version, err := bundleVersion(dir)
	if err != nil {
		return fail("%v", err)
	}
	c.Version = version
	if !SupportedVersion(version) {
		return fail("tmux %s is older than %s", version, MinVersion)
	}
	digest := sha256.Sum256(sums)
	target := filepath.Join(o.Root, "tmux-"+version+"-"+hex.EncodeToString(digest[:8]))

	// A copy that is missing, partial, or altered is installed again from the
	// bundle; the directory it replaces is renamed aside, never written over.
	installed, err := os.ReadFile(filepath.Join(target, checksumsName))
	if err != nil || !bytes.Equal(installed, sums) || verifyFiles(target, files) != nil {
		if err := verifyFiles(dir, files); err != nil {
			return fail("%v", err)
		}
		if err := copyRuntime(dir, target, files, sums); err != nil {
			return fail("installing into %s: %v", target, err)
		}
		if err := verifyFiles(target, files); err != nil {
			return fail("installed copy %s: %v", target, err)
		}
	}
	// Remembered for an amx that is later started without the app.
	if err := atomicfile.Write(filepath.Join(o.Root, currentName), []byte(filepath.Base(target)+"\n"), 0o600); err != nil {
		return fail("recording %s: %v", target, err)
	}
	removeRetired(o.Root)
	c.Path = filepath.Join(target, bundledBinary)
	return Runtime{Binary: c.Path, Version: version, Source: SourceBundled, Verified: true}, c
}

// currentInstall is the runtime directory the last installBundle recorded,
// or empty.
func (o RuntimeOptions) currentInstall() string {
	name, err := os.ReadFile(filepath.Join(o.Root, currentName))
	if err != nil {
		return ""
	}
	base := strings.TrimSpace(string(name))
	if base == "" || base != filepath.Base(base) || !strings.HasPrefix(base, "tmux-") {
		return ""
	}
	return filepath.Join(o.Root, base)
}

// verifyInstalled checks a runtime directory under the root against the
// checksums installed with it.
func (o RuntimeOptions) verifyInstalled(source RuntimeSource, dir string) (Runtime, Candidate) {
	c := Candidate{Source: source, Path: filepath.Join(dir, bundledBinary)}
	sums, err := os.ReadFile(filepath.Join(dir, checksumsName))
	if err == nil {
		var files []checksum
		if files, err = parseChecksums(sums); err == nil {
			err = verifyFiles(dir, files)
		}
	}
	var version string
	if err == nil {
		version, err = bundleVersion(dir)
	}
	if err != nil {
		c.Problem = err.Error()
		return Runtime{}, c
	}
	c.Version = version
	return Runtime{Binary: c.Path, Version: version, Source: source, Verified: true}, c
}

type checksum struct {
	sum  string
	path string
}

// parseChecksums reads `shasum -a 256` output: one "<hex>  <path>" per line,
// paths relative to the runtime directory. The executable must be listed.
func parseChecksums(data []byte) ([]checksum, error) {
	var files []checksum
	seen := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		sum, path, ok := strings.Cut(line, "  ")
		if !ok || len(sum) != sha256.Size*2 {
			return nil, fmt.Errorf("malformed checksum line %q", line)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("malformed checksum line %q", line)
		}
		clean := filepath.Clean(path)
		if path == "" || filepath.IsAbs(path) || clean != path || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, fmt.Errorf("checksum names a path outside the runtime: %q", path)
		}
		seen = seen || path == bundledBinary
		files = append(files, checksum{sum: strings.ToLower(sum), path: path})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !seen {
		return nil, fmt.Errorf("checksums do not list %s", bundledBinary)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files, nil
}

func verifyFiles(dir string, files []checksum) error {
	for _, f := range files {
		got, err := fileSHA256(filepath.Join(dir, f.path))
		if err != nil {
			return fmt.Errorf("%s: %w", f.path, err)
		}
		if got != f.sum {
			return fmt.Errorf("%s does not match its checksum (got %s, recorded %s)", f.path, got, f.sum)
		}
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- a file of a runtime directory this process resolved.
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// bundleVersion reads the tmux release from a runtime directory's VERSION.
func bundleVersion(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, versionName))
	if err != nil {
		return "", fmt.Errorf("no %s: %w", versionName, err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok && key == "tmux" {
			value = strings.TrimSpace(value)
			if value == "" || strings.ContainsAny(value, "/ \t") {
				break
			}
			return value, nil
		}
	}
	return "", fmt.Errorf("%s names no tmux release", versionName)
}

// copyRuntime copies the checked files into a fresh directory beside target
// and renames it into place, so a reader never sees a partial runtime. A
// target left by an interrupted or tampered install is replaced only when no
// file in it is in use as it stands, which a rename of the directory
// guarantees: a server running the old copy keeps its open executable.
func copyRuntime(from, target string, files []checksum, sums []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(filepath.Dir(target), ".staging-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	listed := false
	for _, f := range files {
		listed = listed || f.path == versionName
		if err := copyFile(filepath.Join(from, f.path), filepath.Join(staging, f.path)); err != nil {
			return err
		}
	}
	// VERSION names the release the directory is for; a bundle that does not
	// list it among its checksums still carries it.
	if !listed {
		if err := copyFile(filepath.Join(from, versionName), filepath.Join(staging, versionName)); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(staging, checksumsName), sums, 0o600); err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		retired := target + ".retired-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		// Another process may have retired it first.
		if err := os.Rename(target, retired); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if beforeRuntimeRenameForTest != nil {
		beforeRuntimeRenameForTest()
	}
	err = os.Rename(staging, target)
	if errors.Is(err, os.ErrExist) {
		// Another process installed the same build in the meantime. Its copy
		// is as good as this one if it verifies; it may already be running.
		if installed, readErr := os.ReadFile(filepath.Join(target, checksumsName)); readErr == nil &&
			bytes.Equal(installed, sums) && verifyFiles(target, files) == nil {
			return nil
		}
	}
	return err
}

// removeRetired deletes the copies copyRuntime renamed aside once a verified
// runtime is in place. The rename was what kept a server running an old copy
// safe: its executable stays open by inode after the name is gone, and nothing
// starts from a retired directory, since a server's record names the target.
// A copy that cannot be removed now is left for the next resolve.
func removeRetired(root string) {
	retired, _ := filepath.Glob(filepath.Join(root, "tmux-*.retired-*"))
	for _, dir := range retired {
		_ = os.RemoveAll(dir)
	}
}

// beforeRuntimeRenameForTest runs just before copyRuntime renames its staging
// directory into place, so a test can install a competing copy there.
var beforeRuntimeRenameForTest func()

func copyFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	in, err := os.Open(from) // #nosec G304 -- a checksummed file of the bundled runtime.
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if info.Mode().Perm()&0o111 != 0 {
		mode = 0o700
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // #nosec G304 -- inside a staging directory this process created.
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// binaryVersionForTest stands in for running `tmux -V` in this package's tests.
var binaryVersionForTest func(string) (string, error)

// binaryVersion asks a tmux executable for its release: `tmux -V` prints
// "tmux 3.7c".
func binaryVersion(binary string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "-V").Output() // #nosec G204 -- a resolved tmux executable, fixed argument.
	if err != nil {
		return "", fmt.Errorf("`tmux -V` failed: %w", err)
	}
	name, version, ok := strings.Cut(strings.TrimSpace(string(out)), " ")
	if !ok || name != "tmux" || version == "" {
		return "", fmt.Errorf("`tmux -V` printed %q", strings.TrimSpace(string(out)))
	}
	return version, nil
}

// SupportedVersion reports whether a tmux release is MinVersion or newer.
// Releases are "3.5", "3.7c", or "next-3.8" for a development build; anything
// else cannot be judged and is refused.
func SupportedVersion(version string) bool {
	major, minor, ok := parseVersion(version)
	if !ok {
		return false
	}
	wantMajor, wantMinor, _ := parseVersion(MinVersion)
	return major > wantMajor || (major == wantMajor && minor >= wantMinor)
}

func parseVersion(version string) (major, minor int, ok bool) {
	version = strings.TrimPrefix(version, "next-")
	head, tail, found := strings.Cut(version, ".")
	if !found {
		return 0, 0, false
	}
	major, err := strconv.Atoi(head)
	if err != nil {
		return 0, 0, false
	}
	digits := 0
	for digits < len(tail) && tail[digits] >= '0' && tail[digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return 0, 0, false
	}
	minor, err = strconv.Atoi(tail[:digits])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// --- The executable of a running server -----------------------------------------

// pinName is the file beside the socket naming the executable the server was
// started with.
const pinName = "tmux.binary"

// Listening reports whether a server accepts connections on socket. It needs
// no tmux executable, so it can be asked before one is chosen.
func Listening(socket string) bool {
	conn, err := net.DialTimeout("unix", socket, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// PinnedBinary is the executable recorded for the server in dir, or empty
// when none is recorded or the record no longer names an executable file.
func PinnedBinary(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, pinName))
	if err != nil {
		return ""
	}
	path := strings.TrimSpace(string(data))
	if !filepath.IsAbs(path) {
		return ""
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return ""
	}
	return path
}

// serverBinary chooses the executable for the server in dir. A server that is
// running keeps the one it was started with, whatever would be resolved now:
// an app update that ships another tmux must not put a different client, let
// alone a different server, under live sessions. Otherwise the resolution is
// asked. Choosing records nothing: the record is written by the launch that
// starts a server (Server.starting), so it never names a tmux no server ran,
// and a running server with no record stays unrecorded, which status reports
// as unknown, rather than being credited with whatever resolves now.
func serverBinary(dir, socket string) (string, error) {
	if Listening(socket) {
		if pinned := PinnedBinary(dir); pinned != "" {
			return pinned, nil
		}
	}
	rt, _, err := ResolveRuntime(RuntimeOptions{})
	if err != nil {
		return "", err
	}
	return rt.Binary, nil
}

// recordBinary records binary as the executable of the server in dir.
func recordBinary(dir, binary string) error {
	if PinnedBinary(dir) == binary {
		return nil
	}
	if err := atomicfile.Write(filepath.Join(dir, pinName), []byte(binary+"\n"), 0o600); err != nil {
		return fmt.Errorf("tmux: recording the server executable: %w", err)
	}
	return nil
}

// IsNoRuntime reports whether err says that no usable tmux was found.
func IsNoRuntime(err error) bool {
	var none *NoRuntimeError
	return errors.As(err, &none)
}
