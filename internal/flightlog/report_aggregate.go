package flightlog

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

func changed(e Event) bool {
	return e.Kind == "state" && (e.BeforeIcon != e.Icon || e.BeforeLooping != e.Looping)
}
func aggregate(sessions []Session, since, until time.Time) Metrics {
	m := Metrics{}
	conversations := map[string]bool{}
	projects := map[string]bool{}
	launches := map[string]bool{}
	runs := map[string]bool{}
	type edge struct {
		at    time.Time
		delta int
	}
	var edges []edge
	for _, s := range sessions {
		active := false
		for _, e := range s.Events {
			if e.At.Before(since) || !e.At.Before(until) || e.Kind == "span" {
				continue
			}
			active = true
			if e.ConversationID != "" {
				conversations[e.ConversationID] = true
			}
			if e.Kind == "sample" {
				continue
			}
			if e.Kind == "launch" && !launches[e.LaunchID] {
				launches[e.LaunchID] = true
				m.Launches++
				switch e.Operation {
				case "resume":
					m.Resumes++
				case "fork":
					m.Forks++
				case "restart":
					m.Restarts++
				default:
					m.Fresh++
				}
			}
			if changed(e) {
				m.StateChanges++
				if e.BeforeIcon != e.Icon {
					switch e.Icon {
					case "stop":
						m.TurnsFinished++
					case "key":
						m.Permissions++
					case "question":
						m.Questions++
					case "error":
						m.Errors++
					}
				}
			}
			if e.Kind == "run" && e.Name == "AgentSessionLoopFinished" && e.RunID != "" && !runs[e.RunID] {
				runs[e.RunID] = true
				m.RunsFinished++
			}
		}
		for _, segment := range s.Timeline {
			from, to := maxTime(segment.From, since), minTime(segment.To, until)
			if !segment.Observed || !to.After(from) {
				continue
			}
			active = true
			if segment.ConversationID != "" {
				conversations[segment.ConversationID] = true
			}
			d := to.Sub(from).Seconds()
			m.ObservedSeconds += d
			if working(segment.Icon) {
				m.WorkingSeconds += d
				edges = append(edges, edge{from, 1}, edge{to, -1})
			}
			if waiting(segment.Icon) {
				m.WaitingSeconds += d
			}
		}
		if active {
			if s.Project != "" {
				projects[s.Project] = true
			}
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].at.Equal(edges[j].at) {
			return edges[i].delta < edges[j].delta
		}
		return edges[i].at.Before(edges[j].at)
	})
	current := 0
	for _, edge := range edges {
		current += edge.delta
		m.PeakWorking = max(m.PeakWorking, current)
	}
	m.Conversations = len(conversations)
	m.Projects = len(projects)
	return m
}

func achievements(events []Event, configured []string) []Achievement {
	defs := []Achievement{
		{ID: "first-flight", Title: "First Flight", Description: "Launch your first session", Target: 1},
		{ID: "frequent-flyer", Title: "Frequent Flyer", Description: "Reach 100 successful launches", Target: 100},
		{ID: "thousand-signals", Title: "A Thousand Signals", Description: "Observe 1,000 state changes", Target: 1000},
		{ID: "picking-up", Title: "Picking Up the Thread", Description: "Resume 25 conversations", Target: 25},
		{ID: "branching-out", Title: "Branching Out", Description: "Fork your first conversation", Target: 1},
		{ID: "across-fleet", Title: "Across the Fleet", Description: "Finish a turn with each configured harness", Target: max(1, len(uniqueStrings(configured)))},
		{ID: "loop-closed", Title: "Loop Closed", Description: "Finish your first ASL run", Target: 1},
	}
	launches := map[string]bool{}
	runs := map[string]bool{}
	harnesses := map[string]bool{}
	for _, e := range events {
		if len(e.Fleet) > 0 && defs[5].UnlockedAt == nil {
			configured = uniqueStrings(e.Fleet)
			defs[5].Target = max(1, len(configured))
		}
		launched := e.Kind == "launch" && !launches[e.LaunchID]
		if launched {
			launches[e.LaunchID] = true
		}
		finished := e.Kind == "run" && e.Name == "AgentSessionLoopFinished" && e.RunID != "" && !runs[e.RunID]
		if finished {
			runs[e.RunID] = true
		}
		if changed(e) && e.Icon == "stop" && e.BeforeIcon != e.Icon {
			harnesses[e.Harness] = true
		}
		for i := range defs {
			a := &defs[i]
			switch a.ID {
			case "first-flight", "frequent-flyer":
				if launched {
					a.Progress++
				}
			case "thousand-signals":
				if changed(e) {
					a.Progress++
				}
			case "picking-up":
				if launched && e.Operation == "resume" {
					a.Progress++
				}
			case "branching-out":
				if launched && e.Operation == "fork" {
					a.Progress++
				}
			case "across-fleet":
				if a.UnlockedAt == nil {
					a.Progress = 0
					for _, name := range configured {
						if harnesses[name] {
							a.Progress++
						}
					}
				}
			case "loop-closed":
				if finished {
					a.Progress++
				}
			}
			if a.UnlockedAt == nil && a.Progress >= a.Target {
				at := e.At
				a.UnlockedAt = &at
				a.SessionKey = e.Key
				if e.RuntimeSessionID != "" {
					a.SessionKey = e.RuntimeSessionID
				} else if e.LaunchID != "" {
					a.SessionKey = "launch:" + e.LaunchID
				}
			}
		}
	}
	return defs
}

func recap(sessions []Session, since, now time.Time) []string {
	m := aggregate(sessions, since, now)
	out := []string{fmt.Sprintf("This week: %d launches, %d resumed conversations, and %d turns finished.", m.Launches, m.Resumes, m.TurnsFinished)}
	counts := map[string]int{}
	for _, s := range sessions {
		for _, e := range s.Events {
			if !e.At.Before(since) && e.At.Before(now) && changed(e) && e.Icon == "key" && s.Project != "" {
				counts[s.Project]++
			}
		}
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	top := ""
	for _, k := range keys {
		if top == "" || counts[k] > counts[top] {
			top = k
		}
	}
	if top != "" {
		out = append(out, fmt.Sprintf("%s had the most permission requests (%d).", top, counts[top]))
	}
	if m.PeakWorking > 0 {
		out = append(out, fmt.Sprintf("Your busiest observed overlap was %d working sessions.", m.PeakWorking))
	}
	if m.RunsFinished > 0 {
		out = append(out, fmt.Sprintf("%d ASL runs finished this week.", m.RunsFinished))
	}
	return out
}

func uniqueStrings(values []string) []string {
	out := []string{}
	for _, v := range values {
		out = addUnique(out, v)
	}
	return out
}
func addUnique(values []string, value string) []string {
	if value != "" && !slices.Contains(values, value) {
		return append(values, value)
	}
	return values
}
func maxTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}
func minTime(a, b time.Time) time.Time {
	if a.After(b) {
		return b
	}
	return a
}
func iconName(icon string) string {
	if icon == "" {
		return "idle"
	}
	return icon
}

// Label is shared by terminal scorecards and exports.
func Label(icon string) string {
	switch icon {
	case "", "idle":
		return "Idle"
	case "bolt":
		return "Working"
	case "subagent":
		return "Subagent working"
	case "compact":
		return "Compacting context"
	case "stop":
		return "Turn finished"
	case "key":
		return "Permission requested"
	case "question":
		return "Question"
	case "error":
		return "Error"
	case "warning":
		return "Warning"
	default:
		return strings.ReplaceAll(icon, "_", " ")
	}
}

// History is authoritative only when complete and ordered. Validate all of it,
// even records after the unlock, rather than inferring evidence from settings.
func celebrationEligibility(history []CelebrationSetting, at time.Time) *bool {
	for i, record := range history {
		if record.EffectiveAt.IsZero() || record.Enabled == nil || record.Celebrations == nil ||
			(i > 0 && record.EffectiveAt.Before(history[i-1].EffectiveAt)) {
			return nil
		}
	}
	var eligible *bool
	boundaryDisabled := false
	for _, record := range history {
		if record.EffectiveAt.After(at) {
			break
		}
		value := *record.Enabled && *record.Celebrations
		// All changes at exactly the unlock instant participate; a disabled
		// setting at that boundary vetoes a subsequent same-time enable.
		if record.EffectiveAt.Equal(at) {
			boundaryDisabled = boundaryDisabled || !value
			value = value && !boundaryDisabled
		}
		eligible = &value
	}
	return eligible
}
