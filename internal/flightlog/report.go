package flightlog

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// Build computes calendar periods in the supplied local timezone. Achievements
// always describe the whole log; dashboard filters never revoke an unlock.
func Build(snapshot Snapshot, filters Filters, now time.Time, configuredHarnesses []string) Report {
	if filters.Period == "" {
		filters.Period = "week"
	}
	events := uniqueEvents(snapshot.Events, now)
	r := Report{SchemaVersion: SchemaVersion, TrackingSince: snapshot.TrackingSince, GeneratedAt: now, Timezone: now.Location().String(),
		Settings: snapshot.Settings, Filters: filters, Days: []Day{}, Sessions: []Session{}, Recap: []string{}, Warnings: []string{}, Projects: []string{}, Harnesses: []string{}, Profiles: []string{}}
	if r.Timezone == "Local" {
		r.Timezone = now.Format("MST (-07:00)")
	}
	r.Since = periodStart(filters.Period, now)
	all := sessions(events)
	var selected []Session
	for _, s := range all {
		r.Projects = addUnique(r.Projects, s.Project)
		r.Harnesses = addUnique(r.Harnesses, s.Harness)
		r.Profiles = addUnique(r.Profiles, s.Profile)
		if filters.Project != "" && s.Project != filters.Project || filters.Harness != "" && s.Harness != filters.Harness || filters.Profile != "" && s.Profile != filters.Profile || filters.Session != "" && s.Key != filters.Session && s.RuntimeSessionID != filters.Session && s.LaunchID != filters.Session {
			continue
		}
		selected = append(selected, s)
		view := projectSession(s, r.Since, now)
		if len(view.Events) > 0 || len(view.Timeline) > 0 {
			r.Sessions = append(r.Sessions, view)
		}
	}
	slices.Sort(r.Projects)
	slices.Sort(r.Harnesses)
	slices.Sort(r.Profiles)
	r.Totals = aggregate(selected, r.Since, now)
	r.Lifetime = aggregate(all, time.Time{}, now)
	r.Achievements = achievements(events, configuredHarnesses)
	for i := range r.Achievements {
		a := &r.Achievements[i]
		if a.UnlockedAt != nil {
			a.CelebrationEligible = celebrationEligibility(snapshot.CelebrationHistory, *a.UnlockedAt)
		}
	}
	start := midnight(now.AddDate(-1, 0, 0))
	r.Days = calendarDays(selected, start, now)
	r.Recap = recap(selected, periodStart("week", now), now)
	missionReport(&r, events, now)
	if r.TrackingSince.IsZero() {
		r.Warnings = append(r.Warnings, "Tracking has not started. Start the daemon or launch a session.")
	}
	if !snapshot.Settings.Enabled {
		r.Warnings = append(r.Warnings, "Tracking is paused. Activity during this period is not recorded.")
	}
	if snapshot.CorruptLines > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d unreadable ledger records were skipped; totals are incomplete. The original data is preserved.", snapshot.CorruptLines))
	}
	partial, gap := false, false
	for _, e := range events {
		partial = partial || e.Partial
		gap = gap || e.Kind == "gap"
	}
	if partial {
		r.Warnings = append(r.Warnings, "Some history is partial or imported. Launches, identities, and observation times may be missing.")
	}
	if gap {
		r.Warnings = append(r.Warnings, "Tracking interruptions or recorder failures left gaps; activity during those gaps is not included.")
	}
	r.Warnings = append(r.Warnings, "Time totals sum observed session time, including overlapping agents. Gaps and time after the last observation are unknown.")
	return r
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, t.Location())
	// When a clock jumps forward at midnight, Date may normalize the
	// nonexistent time into the previous evening. The zone transition is
	// the first real instant of the requested day.
	if start.Year() != y || start.Month() != m || start.Day() != d {
		_, start = start.ZoneBounds()
	}
	return start
}

func calendarDay(t time.Time, offset int) time.Time {
	y, m, d := t.Date()
	// Move between dates at noon, then resolve each day's start afresh.
	// Adding a date to midnight can stay on the old date when midnight is
	// skipped, or carry a 01:00 start into every subsequent day.
	return midnight(time.Date(y, m, d+offset, 12, 0, 0, 0, t.Location()))
}
func periodStart(period string, now time.Time) time.Time {
	switch period {
	case "today":
		return midnight(now)
	case "week":
		return calendarDay(now, -(int(now.Weekday())+6)%7)
	default:
		return time.Time{}
	}
}

func uniqueEvents(events []Event, now time.Time) []Event {
	out := slices.Clone(events)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	seen := map[string]bool{}
	filtered := make([]Event, 0, len(out))
	for _, e := range out {
		if e.ID == "" || seen[e.ID] || e.At.After(now) {
			continue
		}
		seen[e.ID] = true
		filtered = append(filtered, e)
	}
	return filtered
}

func sessions(events []Event) []Session {
	var gaps []time.Time
	for _, event := range events {
		if event.Kind == "gap" {
			gaps = append(gaps, event.At)
		}
	}
	// Launch metadata can arrive after an early hook. Resolve aliases in a
	// separate pass, without merging two launches of the same conversation.
	aliases := map[string]string{}
	for _, e := range events {
		if e.RuntimeSessionID != "" && e.LaunchID != "" {
			aliases["launch:"+e.LaunchID] = e.RuntimeSessionID
		}
	}
	byKey := map[string]*Session{}
	for _, e := range events {
		key := e.Key
		if e.RuntimeSessionID != "" {
			key = e.RuntimeSessionID
		} else if e.LaunchID != "" {
			key = "launch:" + e.LaunchID
		}
		if a := aliases[key]; a != "" {
			key = a
		}
		if key == "" {
			continue
		}
		e.Key = key
		s := byKey[key]
		if s == nil {
			firstAt := e.At
			if e.From != nil && e.From.Before(firstAt) {
				firstAt = *e.From
			}
			s = &Session{Key: key, FirstAt: firstAt, Events: []Event{}, Timeline: []Segment{}, StateCounts: map[string]int{}}
			byKey[key] = s
		}
		if e.From != nil && e.From.Before(s.FirstAt) {
			s.FirstAt = *e.From
		}
		if e.RuntimeSessionID != "" {
			s.RuntimeSessionID = e.RuntimeSessionID
		}
		if e.LaunchID != "" {
			s.LaunchID = e.LaunchID
		}
		if e.ConversationID != "" && e.Kind != "span" {
			s.ConversationID = e.ConversationID
		}
		if e.Harness != "" {
			s.Harness = e.Harness
		}
		if e.Profile != "" {
			s.Profile = e.Profile
		}
		if e.Project != "" {
			s.Project = e.Project
		}
		if e.Operation != "" {
			s.Operation = e.Operation
		}
		s.LastAt = e.At
		s.Partial = s.Partial || e.Partial
		s.Events = append(s.Events, e)
	}
	out := make([]Session, 0, len(byKey))
	for _, s := range byKey {
		// Each pair of fresh observations brackets an interval. Intervening
		// transitions split it; an epoch change or missed sample makes it unknown.
		var previous *Event
		for i := range s.Events {
			e := &s.Events[i]
			if e.Kind == "span" && e.From != nil && e.At.After(*e.From) {
				s.Timeline = append(s.Timeline, Segment{From: *e.From, To: e.At, Icon: e.Icon, Looping: e.Looping, Observed: e.Observed, ConversationID: e.ConversationID})
			}
		}
		cutoff := time.Time{}
		for _, segment := range s.Timeline {
			cutoff = maxTime(cutoff, segment.To)
		}
		for i := range s.Events {
			e := &s.Events[i]
			if e.At.Before(cutoff) {
				continue
			}
			if e.Kind != "sample" && e.Kind != "state" && e.Kind != "exit" {
				continue
			}
			if previous != nil && e.At.After(previous.At) {
				observed := e.Epoch != "" && e.Epoch == previous.Epoch && e.At.Sub(previous.At) <= ObservationLimit && !e.Partial && !previous.Partial
				if observed {
					i := sort.Search(len(gaps), func(i int) bool { return !gaps[i].Before(previous.At) })
					if i < len(gaps) && !gaps[i].After(e.At) {
						observed = false
					}
				}
				s.Timeline = append(s.Timeline, Segment{From: previous.At, To: e.At, Icon: previous.Icon, Looping: previous.Looping, Observed: observed, ConversationID: previous.ConversationID})
			}
			previous = e
			if e.Kind == "exit" {
				previous = nil
			}
		}
		sort.SliceStable(s.Timeline, func(i, j int) bool { return s.Timeline[i].From.Before(s.Timeline[j].From) })
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastAt.Equal(out[j].LastAt) {
			return out[i].Key < out[j].Key
		}
		return out[i].LastAt.After(out[j].LastAt)
	})
	return out
}

func projectSession(s Session, since, until time.Time) Session {
	view := s
	view.Events = []Event{}
	view.Timeline = []Segment{}
	view.StateCounts = map[string]int{}
	for _, e := range s.Events {
		if e.At.Before(since) || !e.At.Before(until) {
			continue
		}
		if e.Kind != "sample" && e.Kind != "span" {
			view.Events = append(view.Events, e)
		}
		if changed(e) {
			view.StateCounts[iconName(e.Icon)]++
		}
	}
	for _, segment := range s.Timeline {
		segment.From = maxTime(segment.From, since)
		segment.To = minTime(segment.To, until)
		if segment.To.After(segment.From) {
			view.Timeline = append(view.Timeline, segment)
		}
	}
	view.Metrics = aggregate([]Session{s}, since, until)
	return view
}
