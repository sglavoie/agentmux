// Package projectresolve maps working directories back to configured projects.
//
// The resolver understands plain ancestor matches and linked Git worktrees so
// callers can consistently group sessions launched from a repository's main
// checkout or any registered worktree.
package projectresolve

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
)

const (
	maxConcurrentGitProjectMetadataProbes = 4
	gitMetadataCommandTimeout             = 2 * time.Second
)

// Match is a configured project matched to a working directory.
type Match struct {
	Title     string
	Profile   string
	Directory string
	Project   config.Session
}

// Resolver holds normalized configured projects and their optional Git
// worktree metadata.
type Resolver struct {
	projects []resolvedProject
}

type resolvedProject struct {
	title   string
	profile string
	dir     string
	project config.Session
	git     resolvedGitProject
}

type resolvedGitProject struct {
	worktreeRoot  string
	worktreeRoots []string
	relativeDir   string
	// commonDir is the canonical absolute Git common directory shared by the
	// main checkout and every linked worktree. It is the repository-family
	// identity; an empty value means the probe could not establish one and the
	// project must not be treated as part of a Git family.
	commonDir string
	// primaryRoot is the canonical absolute main-checkout root of the same
	// repository, which is where the family's display label is looked up.
	primaryRoot string
}

type gitMetadataProvider interface {
	GitMetadata(dir string) (gitMetadata, error)
}

type gitMetadata struct {
	worktreeRoot  string
	worktreeRoots []string
	commonDir     string
}

// New returns a resolver that only considers configured directory paths.
func New(projects []config.Session) Resolver {
	return newWithGitProvider(projects, nil)
}

// NewWithGit returns a resolver that also maps configured projects into every
// registered linked worktree for their repository.
func NewWithGit(projects []config.Session) Resolver {
	return newWithGitProvider(projects, realGitMetadataProvider{timeout: gitMetadataCommandTimeout})
}

func newWithGitProvider(projects []config.Session, gitProvider gitMetadataProvider) Resolver {
	resolver := Resolver{
		projects: make([]resolvedProject, 0, len(projects)),
	}
	for _, p := range projects {
		if p.Directory == "" {
			continue
		}
		dir := AbsPath(p.Directory)
		if dir == "" {
			continue
		}
		resolver.projects = append(resolver.projects, resolvedProject{
			title:   p.Title,
			profile: p.EffectiveProfile(),
			dir:     dir,
			project: p,
		})
	}
	resolveGitProjects(resolver.projects, gitProvider)
	return resolver
}

func resolveGitProjects(projects []resolvedProject, provider gitMetadataProvider) {
	if provider == nil || len(projects) == 0 {
		return
	}

	workerCount := maxConcurrentGitProjectMetadataProbes
	if len(projects) < workerCount {
		workerCount = len(projects)
	}

	jobs := make(chan int)
	var wg sync.WaitGroup
	wg.Add(workerCount)
	for worker := 0; worker < workerCount; worker++ {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if gitProject, ok := resolveGitProject(projects[idx].dir, provider); ok {
					projects[idx].git = gitProject
				}
			}
		}()
	}
	for idx := range projects {
		jobs <- idx
	}
	close(jobs)
	wg.Wait()
}

func resolveGitProject(dir string, provider gitMetadataProvider) (resolvedGitProject, bool) {
	meta, err := provider.GitMetadata(dir)
	if err != nil {
		return resolvedGitProject{}, false
	}
	root := AbsPath(meta.worktreeRoot)
	if root == "" {
		return resolvedGitProject{}, false
	}
	relative, ok := relativePathWithin(dir, root)
	if !ok {
		return resolvedGitProject{}, false
	}
	return resolvedGitProject{
		worktreeRoot:  root,
		worktreeRoots: normalizeWorktreeRoots(root, meta.worktreeRoots),
		relativeDir:   relative,
		commonDir:     AbsPath(meta.commonDir),
		primaryRoot:   primaryWorktreeRoot(meta.worktreeRoots, root),
	}, true
}

// primaryWorktreeRoot returns the main checkout of the repository. Git
// documents that `worktree list` reports the main worktree first and the linked
// worktrees after it, so the first readable entry is the primary root. A
// provider that reported no worktrees at all degrades to the checkout the probe
// ran in, which is the only root this resolver can prove exists.
func primaryWorktreeRoot(roots []string, fallback string) string {
	for _, candidate := range roots {
		if abs := AbsPath(candidate); abs != "" {
			return abs
		}
	}
	return fallback
}

func normalizeWorktreeRoots(root string, roots []string) []string {
	normalized := make([]string, 0, len(roots)+1)
	seen := map[string]bool{}
	for _, candidate := range append([]string{root}, roots...) {
		candidate = AbsPath(candidate)
		if candidate == "" || seen[candidate] {
			continue
		}
		seen[candidate] = true
		normalized = append(normalized, candidate)
	}
	return normalized
}

// Resolve returns the most specific configured project match for cwd.
func (r Resolver) Resolve(cwd string) (Match, bool) {
	matches := r.Matches(cwd)
	if len(matches) == 0 {
		return Match{}, false
	}
	return matches[0], true
}

// ResolveOrFallback returns the most specific configured project match for
// cwd, or a fallback pseudo-project using the cwd basename when none matches.
func (r Resolver) ResolveOrFallback(cwd string) Match {
	if match, ok := r.Resolve(cwd); ok {
		return match
	}
	abs := AbsPath(cwd)
	if abs == "" {
		return Match{}
	}
	return Match{Title: filepath.Base(abs)}
}

// Matches returns every configured project tied for the most specific match.
// Callers that need ambiguity detection should use this instead of Resolve.
func (r Resolver) Matches(cwd string) []Match {
	abs := AbsPath(cwd)
	if abs == "" {
		return nil
	}
	matched := r.matchedProjects(abs)
	if len(matched) == 0 {
		return nil
	}
	matches := make([]Match, 0, len(matched))
	for _, p := range matched {
		matches = append(matches, p.match())
	}
	return matches
}

// matchedProjects is Matches without the projection to the exported Match, so
// family resolution can read the Git metadata behind a match instead of
// re-probing for it.
func (r Resolver) matchedProjects(abs string) []resolvedProject {
	if matched := r.physicalMatches(abs); len(matched) > 0 {
		return matched
	}
	return r.gitEquivalentMatches(abs)
}

func (r Resolver) physicalMatches(abs string) []resolvedProject {
	bestLen := -1
	var matches []resolvedProject
	for _, p := range r.projects {
		if !pathMatchesOrHasAncestor(abs, p.dir) {
			continue
		}
		if len(p.dir) > bestLen {
			bestLen = len(p.dir)
			matches = matches[:0]
		}
		if len(p.dir) == bestLen {
			matches = append(matches, p)
		}
	}
	return matches
}

func (r Resolver) gitEquivalentMatches(abs string) []resolvedProject {
	bestLen := -1
	var matches []resolvedProject
	for _, p := range r.projects {
		if p.git.relativeDir == "" {
			continue
		}
		for _, root := range p.git.worktreeRoots {
			mapped := mappedWorktreeProjectDir(root, p.git.relativeDir)
			if mapped == "" || !pathMatchesOrHasAncestor(abs, mapped) {
				continue
			}
			if len(mapped) > bestLen {
				bestLen = len(mapped)
				matches = matches[:0]
			}
			if len(mapped) == bestLen {
				matches = append(matches, p)
			}
		}
	}
	return matches
}

func (p resolvedProject) match() Match {
	return Match{
		Title:     p.title,
		Profile:   p.profile,
		Directory: p.dir,
		Project:   p.project,
	}
}

func mappedWorktreeProjectDir(root, relative string) string {
	if root == "" || relative == "" {
		return ""
	}
	if relative == "." {
		return root
	}
	return filepath.Clean(filepath.Join(root, relative))
}

func relativePathWithin(path, root string) (string, bool) {
	if path == root {
		return ".", true
	}
	if !pathHasAncestor(path, root) {
		return "", false
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return "", false
	}
	relative = filepath.Clean(relative)
	if relative == "." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) || relative == ".." {
		return "", false
	}
	return relative, true
}

func pathMatchesOrHasAncestor(path, ancestor string) bool {
	return path == ancestor || pathHasAncestor(path, ancestor)
}

func pathHasAncestor(path, ancestor string) bool {
	if ancestor == "" || path == "" {
		return false
	}
	sep := string(os.PathSeparator)
	prefix := ancestor
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	return strings.HasPrefix(path, prefix)
}

// AbsPath expands `~` and converts to an absolute, symlink-evaluated path.
// All steps are best-effort so callers always get a comparable path.
func AbsPath(p string) string {
	if p == "" {
		return ""
	}
	p = config.ExpandTilde(p)
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return filepath.Clean(p)
}

// errNotARepository is Git positively answering "this is not a repository",
// which is a fact about the directory rather than a failure to establish one.
// Display resolution treats every probe error alike, but authorization must
// tell the two apart: a plain directory is allowed to be a plain directory,
// while a probe that merely failed could be hiding a linked worktree of an
// excluded repository.
var errNotARepository = errors.New("not a git repository")

type realGitMetadataProvider struct {
	timeout time.Duration
}
