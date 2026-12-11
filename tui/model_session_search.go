// This file is what the root model does about the Past Sessions browser: the
// query, cursor, and scroll it maintains, and the transcript refresh, search,
// and preview commands it issues to keep them answerable.

package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/transcript"
)

// sessionSearchDebounce is the wait between the user's last keystroke and
// when a content search actually fires. Coarse enough to coalesce rapid
// typing into a single search, fine enough to feel responsive.
const sessionSearchDebounce = 250 * time.Millisecond

// sessionsRefreshDoneMsg carries the result of an Index.Refresh dispatch.
// Always followed by an immediate search dispatch that populates
// sessionResults from the freshly refreshed index.
type sessionsRefreshDoneMsg struct {
	err error
	seq int // sessionSearchSeq snapshot at dispatch time
}

// sessionCacheLoadStartedMsg marks the startup cache read as in-flight. It is
// emitted before the load command so entry during startup joins that work.
type sessionCacheLoadStartedMsg struct{}

// sessionCacheLoadDoneMsg carries the recovering filesystem-cache snapshot
// and its immediate empty-query search. loadErr may be a non-fatal recovery
// warning when idx is non-nil.
type sessionCacheLoadDoneMsg struct {
	seq       int
	idx       *transcript.Index
	readers   map[string]transcript.Reader
	results   []transcript.Result
	loadErr   error
	searchErr error
}

// sessionWarmRefreshDoneMsg carries the background refresh/prune result that
// follows startup cache loading, plus a fresh result set for the query that was
// active when the refresh started.
type sessionWarmRefreshDoneMsg struct {
	seq        int
	results    []transcript.Result
	refreshErr error
	searchErr  error
}

// sessionSearchDebounceMsg fires after sessionSearchDebounce. The handler
// dispatches the actual search iff this message's seq still matches the
// current sessionSearchSeq — otherwise the user kept typing and a fresher
// dispatch is already inbound.
type sessionSearchDebounceMsg struct{ seq int }

// sessionSearchDoneMsg carries the result of a transcript.Search call. seq
// matches the dispatch's sessionSearchSeq snapshot so stale results from
// slow content scans never overwrite a fresher query's output.
type sessionSearchDoneMsg struct {
	seq     int
	results []transcript.Result
	err     error
}

// enterSessionSearch swaps to ModeSessionSearch and reuses any warmed
// sessionResults immediately. If startup cache loading has not produced an
// index yet, entry starts or joins that cache-load path instead of kicking a
// duplicate filesystem refresh.
func (m Model) enterSessionSearch() (tea.Model, tea.Cmd) {
	m.mode = ModeSessionSearch
	m.sessionCursor = 0
	m.sessionOffset = 0
	m.sessionSearchMode = false
	m.sessionRefreshErr = nil
	m.sessionSearchErr = nil

	if m.transcriptIndex != nil && m.transcriptReaders == nil {
		m.transcriptReaders = buildTranscriptReaders()
	}

	if m.transcriptIndex == nil {
		m.sessionLoading = len(m.sessionResults) == 0
		if m.sessionCacheLoadInFlight {
			return m, nil
		}
		m.sessionCacheLoadInFlight = true
		return m, startupSessionWarmupCmd(m.sessionSearchSeq)
	}

	if m.sessionCacheLoadInFlight {
		m.sessionLoading = len(m.sessionResults) == 0
		return m, nil
	}
	if m.sessionRefreshInFlight {
		m.sessionLoading = false
		return m, nil
	}

	m.sessionLoading = false
	m.sessionRefreshInFlight = true
	return m, m.runSessionWarmRefreshCmd(m.transcriptIndex, m.cfg, m.transcriptReaders, m.sessionSearchSeq, m.currentSessionQuery())
}

// enterAllSessionSearch opens history across all projects, newest first. A
// previous project search must not narrow this entry point or publish its
// pending results after the filters have been cleared.
func (m Model) enterAllSessionSearch() (tea.Model, tea.Cmd) {
	if sessionQueryIsEmpty(m.currentSessionQuery()) {
		return m.enterSessionSearch()
	}
	m.sessionQuery = ""
	m.filterHarness = nil
	m.filterProfile = nil
	m.filterProject = nil
	m.filterMessageSource = ""
	m.sessionResults = nil
	m.sessionSearchSeq++

	updated, cmd := m.enterSessionSearch()
	m = updated.(Model)
	if m.transcriptIndex == nil || m.sessionCacheLoadInFlight {
		return m, cmd
	}
	// Search the ready cache while the filesystem refresh runs. Advancing the
	// generation also makes any in-flight warm refresh search the latest query
	// again on completion, so a pre-refresh search cannot leave stale rows.
	searchCmd := m.dispatchSessionSearch()
	return m, tea.Batch(cmd, searchCmd)
}

// enterSessionSearchForProject resets Past Sessions to a single project chip
// and uses the normal entry/cache path before dispatching a filtered search
// when the transcript cache is already available.
func (m Model) enterSessionSearchForProject(project string) (tea.Model, tea.Cmd) {
	if project == "" {
		return m, nil
	}
	m.sessionQuery = ""
	m.filterHarness = nil
	m.filterProfile = nil
	m.filterProject = []string{project}
	m.filterMessageSource = ""

	updated, cmd := m.enterSessionSearch()
	m = updated.(Model)
	if m.transcriptIndex == nil || m.sessionCacheLoadInFlight {
		return m, cmd
	}
	searchCmd := m.dispatchSessionSearch()
	if cmd == nil {
		return m, searchCmd
	}
	refreshCmd := m.runSessionsRefreshCmd(m.transcriptIndex, m.cfg, m.transcriptReaders, m.sessionSearchSeq)
	return m, tea.Batch(searchCmd, refreshCmd)
}

// beginSessionQueryEdit opens the Past Sessions query prompt and remembers the
// query it opened on, which is what esc in the prompt restores.
func (m *Model) beginSessionQueryEdit() {
	m.sessionSearchMode = true
	m.resetPrompt()
	m.sessionQuerySaved = m.sessionQuery
}

// exitSessionSearch returns to ModeList and clears transient input state
// (the query and chip filters are preserved so re-entry feels stateful).
func (m *Model) exitSessionSearch() {
	m.mode = ModeList
	m.sessionSearchMode = false
}
