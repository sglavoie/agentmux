package runtimesession

import (
	"fmt"
	"strings"
	"time"
)

// Observation is what a backend currently reports at a registered target.
type Observation struct {
	// Instance is the backend server now answering at the target's address,
	// including its current generation.
	Instance BackendInstance
	// Present reports whether the target reference still exists there.
	Present bool
	// Process is the fingerprint of the agent process at the target, when
	// one was found.
	Process *ProcessFingerprint
	// Exited reports that the target is still there but the agent in it has
	// ended: a pane its backend retains after its program exits. ExitDetail
	// says how ("status 1", "signal term") when the backend knows.
	Exited     bool
	ExitDetail string
}

// StaleReasonExited starts the stale reason of a session whose agent ended
// where it ran, as opposed to one whose target could no longer be found.
const StaleReasonExited = "agent exited"

// Outcome says how a runtime session that is no longer live came to be so.
type Outcome string

const (
	// OutcomeExited: the agent's own process ended and its backend saw it.
	OutcomeExited Outcome = "exited"
	// OutcomeLost: the place the agent ran is gone or holds something else
	// (the backend restarted, the target vanished), so what became of the
	// agent was not observed.
	OutcomeLost Outcome = "lost"
	// OutcomeEnded: the session was ended on purpose, or never started.
	OutcomeEnded Outcome = "ended"
)

// Outcome classifies a record that is not live; it is empty for a pending or
// live one. A session is never both: exited is something that was seen, lost
// is the absence of anything to see.
func (r Record) Outcome() Outcome {
	switch r.State {
	case StateStale:
		if strings.HasPrefix(r.StaleReason, StaleReasonExited) {
			return OutcomeExited
		}
		return OutcomeLost
	case StateEnded, StateAbandoned:
		return OutcomeEnded
	}
	return ""
}

// Validate compares a live session's registration with a fresh backend
// observation. Any disagreement marks the session stale and returns
// ErrStaleTarget, so a restarted server reusing pane IDs or a reused PID can
// never revive it. An observation of a different server is a caller error and
// changes nothing.
func (r *Registry) Validate(id ID, observed Observation, now time.Time) (Record, error) {
	record, ok := r.sessions[id]
	if !ok {
		return Record{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if record.State != StateLive {
		return cloneRecord(record), fmt.Errorf("%w: validate %s while %s", ErrInvalidState, id, record.State)
	}
	if !record.Target.Instance.SameServer(observed.Instance) {
		return cloneRecord(record), fmt.Errorf("%w: %s", ErrWrongInstance, id)
	}
	reason := ""
	switch {
	case observed.Instance.Generation != record.Target.Instance.Generation:
		reason = "backend generation changed"
	case !observed.Present:
		reason = "target is gone"
	case observed.Exited:
		reason = StaleReasonExited
		if detail := strings.TrimSpace(observed.ExitDetail); detail != "" {
			reason += " (" + detail + ")"
		}
	case observed.Process == nil:
		reason = "no process at target"
	case *observed.Process != *record.Process:
		reason = "different process at target"
	}
	if reason == "" {
		return cloneRecord(record), nil
	}
	record.State = StateStale
	record.StaleReason = reason
	record.Attachment = nil
	record.UpdatedAt = laterOf(record.UpdatedAt, now)
	r.sessions[id] = record
	return cloneRecord(record), fmt.Errorf("%w: %s: %s", ErrStaleTarget, id, reason)
}

// Resolve finds the live session registered at exactly target with exactly
// process. A matching pane ID from another server generation, or a matching
// PID with another start token, does not resolve.
func (r *Registry) Resolve(target Target, process ProcessFingerprint) (Record, bool) {
	for _, record := range r.sessions {
		if record.State == StateLive && *record.Target == target && *record.Process == process {
			return cloneRecord(record), true
		}
	}
	return Record{}, false
}

// Attach gives attachment interactive ownership of a live session. An
// attachment elsewhere replaces the previous owner; it never relaunches.
func (r *Registry) Attach(id ID, attachment Attachment, now time.Time) (Record, error) {
	record, ok := r.sessions[id]
	if !ok {
		return Record{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if record.State != StateLive {
		return Record{}, fmt.Errorf("%w: attach %s while %s", ErrInvalidState, id, record.State)
	}
	if err := attachment.Validate(); err != nil {
		return Record{}, err
	}
	record.Attachment = &attachment
	record.UpdatedAt = laterOf(record.UpdatedAt, now)
	r.sessions[id] = record
	return cloneRecord(record), nil
}

// Detach releases interactive ownership, but only for the attachment that
// holds it: a late detach from a view that already lost ownership must not
// release the current owner.
func (r *Registry) Detach(id ID, attachmentID string, now time.Time) (Record, error) {
	record, ok := r.sessions[id]
	if !ok {
		return Record{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if record.Attachment == nil || record.Attachment.ID != attachmentID {
		return Record{}, fmt.Errorf("%w: %s", ErrAttachmentMismatch, id)
	}
	record.Attachment = nil
	record.UpdatedAt = laterOf(record.UpdatedAt, now)
	r.sessions[id] = record
	return cloneRecord(record), nil
}

// End marks a pending or live session ended, releasing its launch,
// conversation, target, and process for later sessions.
func (r *Registry) End(id ID, now time.Time) (Record, error) {
	record, ok := r.sessions[id]
	if !ok {
		return Record{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if !record.State.active() {
		return Record{}, fmt.Errorf("%w: end %s while %s", ErrInvalidState, id, record.State)
	}
	record.State = StateEnded
	record.Attachment = nil
	record.UpdatedAt = laterOf(record.UpdatedAt, now)
	r.sessions[id] = record
	return cloneRecord(record), nil
}

// AbandonInterrupted marks pending registrations created before cutoff as
// abandoned and returns their IDs. A pending record that old belongs to a
// launcher that crashed or gave up between Begin and Commit.
func (r *Registry) AbandonInterrupted(cutoff, now time.Time) []ID {
	var abandoned []ID
	for _, record := range r.sortedRecords() {
		if record.State != StatePending || !record.CreatedAt.Before(cutoff) {
			continue
		}
		record.State = StateAbandoned
		record.UpdatedAt = laterOf(record.UpdatedAt, now)
		r.sessions[record.ID] = record
		abandoned = append(abandoned, record.ID)
	}
	return abandoned
}

// laterOf keeps UpdatedAt monotonic when a caller's clock steps backwards.
func laterOf(previous, now time.Time) time.Time {
	now = now.UTC()
	if now.Before(previous) {
		return previous
	}
	return now
}

func cloneRecord(record Record) Record {
	if record.Conversation != nil {
		value := *record.Conversation
		record.Conversation = &value
	}
	if record.Target != nil {
		value := *record.Target
		record.Target = &value
	}
	if record.Process != nil {
		value := *record.Process
		record.Process = &value
	}
	if record.Attachment != nil {
		value := *record.Attachment
		record.Attachment = &value
	}
	return record
}
