// This file is the dashboard's health vocabulary: the one issue model every
// health fact the app holds is projected into, and the scrollable details view
// drawn from it.
//
// Three properties are the model rather than incidental to it.
//
// An UNOBSERVED check is not a healthy one. Every source carries its own
// observation time and answers HealthUnknown until it has one, because "the
// daemon is not alive" and "we have never asked" are the same zero bit read two
// ways, and a reading that resolved the second into the first would report a
// clean bill of health for a check that has never run.
//
// A COLD failure is not a DEGRADED one. A window tree that has never been
// rendered leaves nothing on screen, so a refresh failure is the whole truth and
// the issue is a failure. Once one has been rendered, the same outage only makes
// what is already shown older, which is a different state with a different
// remedy — and the age it is judged by is the caller's, resolved from the tree
// on screen rather than recomputed here from a capture time that says nothing
// about a refresh which never reached a daemon at all.
//
// A DISMISSAL is scoped to the notice it was aimed at. The configuration notice
// is the only dismissible issue; dismissing it drops it from what the reading
// calls ATTENTION and from nothing else. It stays in the list, it keeps its
// state, and no other issue's state moves with it — an operator who silenced a
// deprecated key last week must still be told the daemon is down today.

package dashboard

import (
	"fmt"
	"sort"
	"time"
)

// HealthState is what is currently known about one health source.
//
// HealthUnknown is deliberately its own state rather than a flavour of OK or of
// failure: a check that has not run yet has produced no evidence in either
// direction, and the only honest thing to say about it is that nobody has
// looked.
type HealthState int

const (
	// HealthUnknown means the check has never been observed.
	HealthUnknown HealthState = iota
	// HealthOK means the check was observed and found nothing wrong.
	HealthOK
	// HealthWarning means the check was observed and something is degraded or
	// could not be fully evaluated.
	HealthWarning
	// HealthFailed means the check was observed and the thing it checks is down.
	HealthFailed
)

// Label is the stable lower-case word for a state, used in machine-facing
// output and in tests.
func (s HealthState) Label() string {
	switch s {
	case HealthOK:
		return "ok"
	case HealthWarning:
		return "warning"
	case HealthFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// Glyph is the one-cell mark drawn beside an issue. Unknown gets a hollow pip
// rather than a colored one, because the strip is read at a glance and a filled
// pip in any color claims an observation was made.
func (s HealthState) Glyph() string {
	switch s {
	case HealthOK:
		return "●"
	case HealthWarning:
		return "▲"
	case HealthFailed:
		return "✖"
	default:
		return "○"
	}
}

// attentionWeight orders the states by how much they want to be looked at. It
// is not the numeric order of the constants: HealthUnknown sits above HealthOK
// because an unrun check is a smaller claim than a clean one, and below the two
// states that carry actual evidence of a problem.
func (s HealthState) attentionWeight() int {
	switch s {
	case HealthFailed:
		return 3
	case HealthWarning:
		return 2
	case HealthUnknown:
		return 1
	default:
		return 0
	}
}

// Stable issue identifiers. They are the vocabulary the header entry point, the
// status bar, and the details overlay all name the same condition by, so a
// consumer can single one out without matching on its title.
const (
	HealthIssueDaemon   = "daemon"
	HealthIssueHooks    = "hooks"
	HealthIssueTopology = "topology"
	HealthIssueConfig   = "config"
)

// healthIssueOrder is the canonical order issues are built and tie-broken in.
var healthIssueOrder = []string{HealthIssueDaemon, HealthIssueHooks, HealthIssueTopology, HealthIssueConfig}

// HealthIssue is one health source, projected into the single shape every
// health surface presents.
//
// Summary, Compact, and Hint are three lengths of the same sentence rather than
// three facts: Summary is the details overlay's line, Compact is what a header
// with a dozen columns can afford, and Hint is the existing under-header wording
// this issue already had. An issue with no established one-line surface carries
// an empty Hint rather than inventing copy for a strip it does not appear in.
type HealthIssue struct {
	// ID is the stable identifier above.
	ID string
	// Title is the operator-facing name of the source.
	Title string
	// State is what the cached evidence says.
	State HealthState
	// Summary is the one-line reading, drawn beside the title.
	Summary string
	// Compact is the short phrase a header entry point spends on this issue when
	// it is the only one wanting attention.
	Compact string
	// Hint is the existing right-aligned header hint for this issue, or "" when
	// the issue has no such surface. It exists so the hint strip and the details
	// overlay cannot drift into two different accounts of the same condition.
	Hint string
	// Details are the diagnostic lines available under the summary: error text,
	// affected names, provenance. They are facts read out of the cached payload,
	// never inferred from it.
	Details []string
	// Remedy is the documented command that addresses the issue, or "" when the
	// state needs none.
	Remedy string
	// ObservedAt is when this source was last read, zero when it never was.
	ObservedAt time.Time
	// Observed is the rendered phrase for ObservedAt, resolved against the same
	// clock the rest of the projection used.
	Observed string
	// Dismissible reports that this issue may be silenced by an explicit
	// operator action. Only the configuration notice is.
	Dismissible bool
	// Dismissed reports that the operator has silenced it for this session. A
	// dismissed issue keeps its State and stays in the list; it is only dropped
	// from the attention set.
	Dismissed bool
}

// WantsAttention reports whether this issue should still be counted against the
// operator: anything the evidence does not call OK, minus an explicit dismissal.
func (i HealthIssue) WantsAttention() bool {
	return i.State != HealthOK && !i.Dismissed
}

// HealthDeprecation is one deprecated configuration key and the key that
// replaces it.
type HealthDeprecation struct {
	Key         string
	Replacement string
}

// HealthFacts is the complete cached evidence the issue model is built from.
//
// It is deliberately a value of plain scalars rather than the model's own types:
// projecting once, at the seam, is what keeps every derivation — which clock an
// age is measured from, which threshold separates fresh from stale — in the one
// place that owns it, and leaves this package with nothing to look up.
type HealthFacts struct {
	// Now is the clock ages are measured against, passed in so a projection is
	// reproducible.
	Now time.Time

	// DaemonCheckedAt is zero until the first daemon ping lands.
	DaemonCheckedAt time.Time
	DaemonAlive     bool

	// HooksCheckedAt is zero until the first hooks scan lands. The three slices
	// are the scan's own buckets of profile names; HookErr is the joined failure
	// for the profiles it could not read, which appear in NO bucket.
	HooksCheckedAt time.Time
	HookInSync     []string
	HookDrifted    []string
	HookMissing    []string
	HookErr        string

	// TopologyWarm reports that a window tree has been rendered at least once,
	// which is the whole of the cold/degraded distinction. TopologyAge is the
	// effective age of the tree currently on screen, already resolved by the
	// caller that owns that rule.
	TopologyWarm       bool
	TopologyAge        time.Duration
	TopologyStaleAfter time.Duration
	TopologySource     string
	TopologyStale      bool
	TopologyGeneration uint64
	TopologyErr        string
	// PortableErr is set while the tmux rows on screen are kept from an
	// earlier listing: the backend failed to answer, or its server is gone.
	PortableErr string

	Deprecations          []HealthDeprecation
	DeprecationsDismissed bool
}

// BuildHealthIssues projects the cached facts into the issue list, ordered by
// how much each wants attention and tie-broken by the canonical source order.
//
// Every source produces exactly one issue at every reading, including the ones
// with nothing to report. A list that omitted its healthy entries could not be
// told apart from one whose checks had not run.
func BuildHealthIssues(f HealthFacts) []HealthIssue {
	issues := []HealthIssue{
		healthDaemonIssue(f),
		healthHooksIssue(f),
		healthTopologyIssue(f),
		healthConfigIssue(f),
	}
	rank := make(map[string]int, len(healthIssueOrder))
	for i, id := range healthIssueOrder {
		rank[id] = i
	}
	sort.SliceStable(issues, func(a, b int) bool {
		wa, wb := healthAttentionWeight(issues[a]), healthAttentionWeight(issues[b])
		if wa != wb {
			return wa > wb
		}
		return rank[issues[a].ID] < rank[issues[b].ID]
	})
	return issues
}

// healthAttentionWeight sorts a dismissed issue as though it were clean. The
// operator has said they do not want to be led to it, and leading with it is
// exactly what a severity sort would otherwise do.
func healthAttentionWeight(i HealthIssue) int {
	if i.Dismissed {
		return 0
	}
	return i.State.attentionWeight()
}

// HealthAttention returns the issues still wanting the operator: every issue the
// evidence does not call OK, minus explicit dismissals.
func HealthAttention(issues []HealthIssue) []HealthIssue {
	var out []HealthIssue
	for _, issue := range issues {
		if issue.WantsAttention() {
			out = append(out, issue)
		}
	}
	return out
}

// HealthOverall is the worst state across the issues that still want attention,
// and HealthOK when none do. A dismissed warning does not raise it, which is
// what makes the dismissal worth pressing; a failure that nothing dismissed
// still does, which is what keeps the dismissal honest.
func HealthOverall(issues []HealthIssue) HealthState {
	worst := HealthOK
	for _, issue := range HealthAttention(issues) {
		if issue.State.attentionWeight() > worst.attentionWeight() {
			worst = issue.State
		}
	}
	return worst
}

// HealthCompactLabel is the reading a header entry point draws: the single
// issue's own phrase when exactly one is at the worst state, a count when
// several are, and the clean word when none want attention.
//
// It counts the WORST band rather than the whole attention set, and that is the
// load-bearing choice. The set mixes severities by construction — three sources
// are polled and one is read once at startup — so a straight count reports "two
// issues" for a deprecated config key sitting beside a window tree that simply
// has not rendered yet, and sends the operator into the overlay to find out
// which of the two is the news. Naming the worst band is the same information
// the severity sort already puts at the top of that overlay, so the one line the
// header can afford agrees with the first line the overlay opens on. Nothing is
// hidden: every issue, at every state, is in the list this label was computed
// from, and HealthOverall still paints the line the worst band's color.
//
// Several UNOBSERVED checks are spelled rather than counted, because "3 issues"
// is a claim that three things are wrong and a cold start is a claim that
// nothing has been looked at yet. A single unobserved check keeps its own
// phrase, which is more specific than either.
//
// It returns "" for an empty issue list, which is the "nothing has been built
// yet" case rather than a claim of health.
func HealthCompactLabel(issues []HealthIssue) string {
	if len(issues) == 0 {
		return ""
	}
	state := HealthOverall(issues)
	if state == HealthOK {
		return "all checks ok"
	}
	var worst []HealthIssue
	for _, issue := range HealthAttention(issues) {
		if issue.State == state {
			worst = append(worst, issue)
		}
	}
	if len(worst) == 1 {
		return worst[0].Compact
	}
	if state == HealthUnknown {
		return "checking health"
	}
	return fmt.Sprintf("%d issues", len(worst))
}

// HealthHints returns the established one-line header hints, in issue order.
// It is the single source the header strip draws from, so the hint an operator
// reads above the list and the entry they open in the details overlay are two
// renderings of one issue rather than two descriptions of one condition.
func HealthHints(issues []HealthIssue) []string {
	var out []string
	for _, issue := range issues {
		if issue.Hint != "" && issue.WantsAttention() {
			out = append(out, issue.Hint)
		}
	}
	return out
}

// FindHealthIssue returns the issue with the given ID, and false when the list
// carries none.
func FindHealthIssue(issues []HealthIssue, id string) (HealthIssue, bool) {
	for _, issue := range issues {
		if issue.ID == id {
			return issue, true
		}
	}
	return HealthIssue{}, false
}
