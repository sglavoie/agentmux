package tmux

// Which tmux executable the private server runs. The desktop app ships a
// pinned runtime; a standalone amx uses a supported tmux it finds installed.
// Either way a running server is never handed a different executable: the one
// that started it is recorded beside its socket and used until it exits.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Environment variables that steer the resolution.
const (
	// BinaryEnv names a tmux executable to use instead of any other.
	BinaryEnv = "AMX_TMUX"
	// RuntimeEnv names the directory of a bundled runtime. Agent Mux.app sets
	// it to the runtime inside its bundle for every amx it runs.
	RuntimeEnv = "AMX_TMUX_RUNTIME"
)

// MinVersion is the oldest tmux release the private server's configuration
// works with: `extended-keys-format` arrived in 3.5.
const MinVersion = "3.5"

// RuntimeSource says where a tmux executable came from.
type RuntimeSource string

const (
	// SourceConfigured is `[defaults.tmux] path` in config.toml.
	SourceConfigured RuntimeSource = "config"
	// SourceEnvironment is AMX_TMUX.
	SourceEnvironment RuntimeSource = "environment"
	// SourceBundled is the runtime shipped with Agent Mux.app, verified
	// against its checksums and installed under the data directory.
	SourceBundled RuntimeSource = "bundled"
	// SourcePath is tmux on PATH.
	SourcePath RuntimeSource = "path"
	// SourceInstalled is a bundled runtime an earlier run installed, used
	// when this amx was started without the app and no tmux is on PATH.
	SourceInstalled RuntimeSource = "installed"
	// SourceServer is the executable the running server was started with.
	SourceServer RuntimeSource = "server"
)

// Runtime is a tmux executable the private server can run.
type Runtime struct {
	Binary  string        `json:"path"`
	Version string        `json:"version"`
	Source  RuntimeSource `json:"source"`
	// Verified reports that every file of a bundled runtime matched its
	// recorded checksum when it was resolved.
	Verified bool `json:"verified"`
}

// Candidate is one place the resolution looked.
type Candidate struct {
	Source  RuntimeSource `json:"source"`
	Path    string        `json:"path,omitempty"`
	Version string        `json:"version,omitempty"`
	// Problem is why this candidate cannot be used; empty for a usable one.
	Problem string `json:"problem,omitempty"`
}

// RuntimeOptions configures a resolution. Zero values read the process: its
// environment, its executable, and the default data directory.
type RuntimeOptions struct {
	// Configured is `[defaults.tmux] path`; empty when the operator set none.
	Configured string
	// Getenv reads the environment. Default: os.Getenv.
	Getenv func(string) string
	// Executable is this program's path, beside which a bundled runtime is
	// looked for. Default: os.Executable.
	Executable string
	// Root is where bundled runtimes are installed. Default:
	// DefaultRuntimeRoot().
	Root string
	// LookPath finds tmux on PATH. Default: exec.LookPath.
	LookPath func(string) (string, error)
	// Version reports a tmux executable's release. Default: runs `tmux -V`.
	Version func(binary string) (string, error)
}

// configured is `[defaults.tmux] path`, set once by the command line after it
// loads the configuration. Code that opens a server without a configuration
// at hand (the daemon reconciling a server a record names) reads it too.
var configured string

// SetConfiguredBinary records `[defaults.tmux] path` for every later
// resolution in this process.
func SetConfiguredBinary(path string) { configured = strings.TrimSpace(path) }

// DefaultRuntimeRoot is where bundled runtimes are installed, one directory
// per build. It is outside the app so that replacing or removing the app
// never touches the executable a running server was started from.
func DefaultRuntimeRoot() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "agent-mux", "runtime")
	}
	return filepath.Join(home, ".local", "share", "agent-mux", "runtime")
}

// NoRuntimeError reports that no usable tmux was found, with every place
// that was tried and what to do about it.
type NoRuntimeError struct {
	Candidates []Candidate
}

func (e *NoRuntimeError) Error() string {
	var b strings.Builder
	b.WriteString("no supported tmux found (need ")
	b.WriteString(MinVersion)
	b.WriteString(" or newer):")
	for _, c := range e.Candidates {
		b.WriteString("\n  ")
		b.WriteString(c.describe())
	}
	b.WriteString("\n")
	b.WriteString(RuntimeHint)
	return b.String()
}

// RuntimeHint is how an operator gets a usable tmux.
const RuntimeHint = "Install tmux " + MinVersion + " or newer (`brew install tmux`), set [defaults.tmux] path in config.toml, or run Agent Mux.app, which bundles one."

func (c Candidate) describe() string {
	where := map[RuntimeSource]string{
		SourceConfigured:  "[defaults.tmux] path",
		SourceEnvironment: BinaryEnv,
		SourceBundled:     "bundled runtime",
		SourcePath:        "PATH",
		SourceInstalled:   "installed runtime",
		SourceServer:      "running server",
	}[c.Source]
	if c.Path != "" {
		where += " (" + c.Path + ")"
	}
	if c.Problem == "" {
		return where + ": tmux " + c.Version
	}
	return where + ": " + c.Problem
}

// ResolveRuntime picks the tmux executable a new private server would run.
// An explicit choice (the configuration, then AMX_TMUX) is final: when it
// cannot be used nothing else is tried, so a typo never silently runs another
// tmux. Otherwise the first usable of the bundled runtime, tmux on PATH, and
// a previously installed runtime wins. The candidates are returned either
// way, for diagnostics.
func ResolveRuntime(opts RuntimeOptions) (Runtime, []Candidate, error) {
	opts = opts.withDefaults()
	var candidates []Candidate
	explicit := func(source RuntimeSource, path string) (Runtime, []Candidate, error) {
		rt, c := opts.inspect(source, path)
		candidates = append(candidates, c)
		if c.Problem != "" {
			return Runtime{}, candidates, &NoRuntimeError{Candidates: candidates}
		}
		return rt, candidates, nil
	}
	if path := strings.TrimSpace(opts.Configured); path != "" {
		return explicit(SourceConfigured, path)
	}
	if path := strings.TrimSpace(opts.Getenv(BinaryEnv)); path != "" {
		return explicit(SourceEnvironment, path)
	}

	var chosen *Runtime
	consider := func(rt Runtime, c Candidate) {
		candidates = append(candidates, c)
		if c.Problem == "" && chosen == nil {
			chosen = &rt
		}
	}
	if dir := opts.bundleDir(); dir != "" {
		consider(opts.installBundle(dir))
	} else {
		candidates = append(candidates, Candidate{Source: SourceBundled, Problem: "not present (this amx was not started by Agent Mux.app)"})
	}
	if path, err := opts.LookPath("tmux"); err != nil {
		candidates = append(candidates, Candidate{Source: SourcePath, Problem: "tmux not found"})
	} else {
		consider(opts.inspect(SourcePath, path))
	}
	if chosen == nil {
		if dir := opts.currentInstall(); dir != "" {
			consider(opts.verifyInstalled(SourceInstalled, dir))
		}
	}
	if chosen == nil {
		return Runtime{}, candidates, &NoRuntimeError{Candidates: candidates}
	}
	return *chosen, candidates, nil
}

func (o RuntimeOptions) withDefaults() RuntimeOptions {
	if o.Configured == "" {
		o.Configured = configured
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Executable == "" {
		if exe, err := os.Executable(); err == nil {
			o.Executable = exe
		}
	}
	if o.Root == "" {
		o.Root = DefaultRuntimeRoot()
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Version == nil {
		o.Version = binaryVersion
		if binaryVersionForTest != nil {
			o.Version = binaryVersionForTest
		}
	}
	return o
}

// inspect judges one tmux executable by the release it reports.
func (o RuntimeOptions) inspect(source RuntimeSource, path string) (Runtime, Candidate) {
	c := Candidate{Source: source, Path: path}
	if !filepath.IsAbs(path) {
		c.Problem = "not an absolute path"
		return Runtime{}, c
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		c.Problem = "not an executable file"
		return Runtime{}, c
	}
	version, err := o.Version(path)
	if err != nil {
		c.Problem = err.Error()
		return Runtime{}, c
	}
	c.Version = version
	if !SupportedVersion(version) {
		c.Problem = "tmux " + version + " is older than " + MinVersion
		return Runtime{}, c
	}
	return Runtime{Binary: path, Version: version, Source: source}, c
}

// bundleDir is the bundled runtime this process was given: the directory
// AMX_TMUX_RUNTIME names, else `tmux` beside the directory holding this
// executable, which is where Agent Mux.app keeps it next to its amx
// (Contents/Resources/bin/amx and Contents/Resources/tmux).
func (o RuntimeOptions) bundleDir() string {
	if dir := strings.TrimSpace(o.Getenv(RuntimeEnv)); dir != "" {
		return dir
	}
	if o.Executable == "" {
		return ""
	}
	exe := o.Executable
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(exe)), "tmux")
	if _, err := os.Stat(filepath.Join(dir, checksumsName)); err != nil {
		return ""
	}
	return dir
}
