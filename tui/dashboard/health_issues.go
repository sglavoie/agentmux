package dashboard

import (
	"fmt"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/tui/layout"
)

// ── per-source projections ───────────────────────────────────────────────────

func healthDaemonIssue(f HealthFacts) HealthIssue {
	issue := HealthIssue{
		ID:         HealthIssueDaemon,
		Title:      "Daemon",
		ObservedAt: f.DaemonCheckedAt,
	}
	issue.Observed = healthObservedText(f.DaemonCheckedAt, f.Now)
	switch {
	case f.DaemonCheckedAt.IsZero():
		issue.State = HealthUnknown
		issue.Summary = "not checked yet"
		issue.Compact = "daemon unchecked"
	case f.DaemonAlive:
		issue.State = HealthOK
		issue.Summary = "running"
		issue.Compact = "daemon ok"
	default:
		issue.State = HealthFailed
		issue.Summary = "not running"
		issue.Compact = "daemon down"
		issue.Hint = "daemon down: amx daemon start"
		issue.Remedy = "amx daemon start"
		issue.Details = []string{"tab titles, notifications, and window state stop updating while it is down"}
	}
	return issue
}

// healthHooksIssue reads the cached hooks scan.
//
// Two honesty rules shape it. The counts are the buckets' own lengths and the
// named profiles are the buckets' own contents — nothing here derives a profile
// from a count. And a scan error means some profiles were never classified at
// all: they appear in none of the three buckets, so the counts are a floor
// rather than a census, and the issue says so instead of letting three small
// numbers stand for a complete survey.
func healthHooksIssue(f HealthFacts) HealthIssue {
	issue := HealthIssue{
		ID:         HealthIssueHooks,
		Title:      "Hooks",
		ObservedAt: f.HooksCheckedAt,
	}
	issue.Observed = healthObservedText(f.HooksCheckedAt, f.Now)
	inSync, drifted, missing := len(f.HookInSync), len(f.HookDrifted), len(f.HookMissing)
	counts := fmt.Sprintf("counted %d in sync, %d drifted, %d missing", inSync, drifted, missing)

	switch {
	case f.HookErr != "":
		// An error is itself an observation, so it outranks the unchecked case
		// even when no scan has completed: something was attempted and failed.
		issue.State = HealthWarning
		issue.Summary = "check failed"
		issue.Compact = "hooks check failed"
		issue.Hint = "hooks check failed: " + f.HookErr
		issue.Remedy = "amx config hooks-status"
		issue.Details = []string{
			f.HookErr,
			counts,
			"a profile whose check failed is in none of those counts, so they are a floor rather than a census",
		}
	case f.HooksCheckedAt.IsZero():
		issue.State = HealthUnknown
		issue.Summary = "not checked yet"
		issue.Compact = "hooks unchecked"
	case drifted == 0 && missing == 0:
		issue.State = HealthOK
		issue.Summary = fmt.Sprintf("%d profile%s in sync", inSync, healthPlural(inSync))
		issue.Compact = "hooks ok"
	default:
		issue.State = HealthFailed
		issue.Summary = fmt.Sprintf("%d drifted, %d missing", drifted, missing)
		issue.Compact = "hooks drifted"
		issue.Hint = "hooks drifted: amx config hooks-sync"
		issue.Remedy = "amx config hooks-sync"
		issue.Details = []string{counts}
		if drifted > 0 {
			issue.Details = append(issue.Details, "drifted: "+strings.Join(f.HookDrifted, ", "))
		}
		if missing > 0 {
			issue.Details = append(issue.Details, "missing: "+strings.Join(f.HookMissing, ", "))
		}
	}
	return issue
}

// healthTopologyIssue reads the window tree the dashboard is currently drawing.
//
// The cold arm and the warm arm answer two different questions. Cold, there is
// no tree at all and the only thing that matters is why; warm, there is one and
// the only thing that matters is how old it has become. A refresh error is
// reported in both, but it is the headline in the first and a footnote in the
// second, because a fresh tree with a failed retry behind it is still a fresh
// tree.
func healthTopologyIssue(f HealthFacts) HealthIssue {
	issue := HealthIssue{
		ID:    HealthIssueTopology,
		Title: "Sessions",
	}
	if !f.TopologyWarm {
		issue.Observed = "no session list has been rendered yet"
		if f.TopologyErr != "" {
			issue.State = HealthFailed
			issue.Summary = "no session list: " + f.TopologyErr
			issue.Compact = "sessions unavailable"
			issue.Remedy = "amx doctor --strict"
			issue.Details = []string{"the dashboard has never rendered a session list, so there is nothing cached to fall back on"}
			return issue
		}
		issue.State = HealthUnknown
		issue.Summary = "waiting for the first session list"
		issue.Compact = "sessions loading"
		return issue
	}

	age := f.TopologyAge
	if age < 0 {
		age = 0
	}
	issue.ObservedAt = f.Now.Add(-age)
	issue.Observed = "tree on screen is " + layout.AgeUnits(age) + " old"
	issue.Details = healthTopologyDetails(f)
	if f.TopologyStaleAfter > 0 && age >= f.TopologyStaleAfter {
		issue.State = HealthWarning
		issue.Summary = fmt.Sprintf("showing cached sessions (%ds old)", int(age/time.Second))
		issue.Compact = "sessions " + layout.AgeUnits(age) + " stale"
		if f.TopologyErr != "" {
			issue.Remedy = "amx doctor --strict"
		}
		return issue
	}
	if f.PortableErr != "" {
		// The tree is fresh and the tmux rows in it are not: they are the
		// last ones listed, kept because emptying the list would hide an
		// outage as an absence of sessions.
		issue.State = HealthWarning
		issue.Summary = f.PortableErr
		issue.Compact = "tmux sessions stale"
		issue.Remedy = "amx doctor --strict"
		return issue
	}
	issue.State = HealthOK
	issue.Summary = "refreshed " + layout.AgeUnits(age) + " ago"
	issue.Compact = "sessions ok"
	return issue
}

// healthTopologyDetails names the provenance of the warm tree. The daemon's own
// Stale verdict is reported alongside the derived age rather than instead of it:
// the flag describes one snapshot at the moment it answered, and the age
// describes what is on screen now, so a reading that showed only one of them
// would hide exactly the case where a refresh stopped arriving.
func healthTopologyDetails(f HealthFacts) []string {
	var details []string
	switch f.TopologySource {
	case "daemon":
		detail := "source: daemon snapshot"
		if f.TopologyGeneration > 0 {
			detail += fmt.Sprintf(" (generation %d)", f.TopologyGeneration)
		}
		details = append(details, detail)
	case "direct":
		details = append(details, "source: direct tmux listing")
	}
	if f.TopologyStale {
		details = append(details, "the daemon has marked this snapshot stale")
	}
	if f.TopologyErr != "" {
		details = append(details, "last refresh failed: "+f.TopologyErr)
	}
	return details
}

// healthConfigIssue reads the deprecated configuration keys captured at startup.
// It is the one dismissible issue, and the dismissal is recorded on it rather
// than applied by removing it: the notice is silenced, not resolved, and the
// details overlay is where the difference is still visible.
func healthConfigIssue(f HealthFacts) HealthIssue {
	issue := HealthIssue{
		ID:       HealthIssueConfig,
		Title:    "Configuration",
		Observed: "read from the configuration file at startup",
	}
	if len(f.Deprecations) == 0 {
		issue.State = HealthOK
		issue.Summary = "no deprecated keys"
		issue.Compact = "config ok"
		return issue
	}
	issue.State = HealthWarning
	issue.Summary = fmt.Sprintf("%d deprecated key%s", len(f.Deprecations), healthPlural(len(f.Deprecations)))
	issue.Compact = "config deprecated keys"
	issue.Remedy = "amx config edit"
	issue.Dismissible = true
	issue.Dismissed = f.DeprecationsDismissed
	for _, d := range f.Deprecations {
		issue.Details = append(issue.Details, d.Key+" → "+d.Replacement)
	}
	return issue
}

func healthObservedText(at, now time.Time) string {
	if at.IsZero() {
		return "never checked"
	}
	return "checked " + layout.AgeUnits(now.Sub(at)) + " ago"
}

func healthPlural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
