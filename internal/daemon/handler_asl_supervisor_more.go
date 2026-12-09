package daemon

import (
	"time"

	"github.com/sglavoie/agentmux/internal/agentloop"
	"github.com/sglavoie/agentmux/internal/daemon/asl"
	"github.com/sglavoie/agentmux/internal/daemon/notification"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/state"
)

// applyASLSupervisorQuestionEvidenceLocked owns the common reducer projection
// used by both the immediate outbox handoff and the clean-Stop lease fallback.
func (h *Handler) applyASLSupervisorQuestionEvidenceLocked(
	now time.Time,
	target asl.SupervisorTarget,
	projection agentloop.SupervisorQuestionProjection,
	sourceEventID string,
	harnessName string,
	sessionID string,
	bypassCooldown bool,
	reason string,
) *aslSupervisorNotification {
	st, ok := h.windowStateLocked(target.WindowID)
	if !ok || st.Reducer == nil || projection.UnansweredQuestions <= 0 {
		return nil
	}

	before := st.Reducer.Reduce(now.Unix())
	source := asl.QuestionSource(target.Candidate.RunID)
	decision := st.Reducer.Apply(protocol.ReducerEvent{
		Source:         source,
		Action:         "elicitation",
		Seq:            projection.ProjectionSeq,
		At:             now.Unix(),
		OriginWindowID: target.OriginWindowID,
		RunID:          target.Candidate.RunID,
	})
	if decision != protocol.DecisionApplied {
		return nil
	}
	// A supervisor question is real evidence: it retires the operator's forced
	// ⚡ so answering it does not fall back to the mark.
	st.Reducer.RetireUserActive(now.Unix())
	st.ShadowSeq++
	effective := st.Reducer.Reduce(now.Unix())
	h.publishEffectiveLocked(target.WindowID, st, effective)
	h.syncRendererMetadataLocked(target.WindowID)
	if effective != before {
		h.markWindowDirtyLocked(target.WindowID)
	} else {
		h.markWindowActivityDirtyLocked(target.WindowID)
	}
	h.appendWatchdogEventLocked(
		target.WindowID,
		target.OriginWindowID,
		now,
		eventASLSupervisorQuestion,
		"elicitation",
		string(source.Kind)+":"+source.Key,
		reason,
	)

	if effective.Icon != "question" ||
		!st.MarkSourceEventNotified(sourceEventID) {
		return nil
	}
	return &aslSupervisorNotification{
		windowID:       target.WindowID,
		sessionTitle:   st.LastSessionTitle,
		account:        st.LastAccount,
		harness:        firstNonEmpty(harnessName, st.LastHarness),
		sessionID:      sessionID,
		runID:          target.Candidate.RunID,
		sourceEventID:  sourceEventID,
		bypassCooldown: bypassCooldown,
	}
}

func latestInteractiveSupervisorFact(r *state.Reducer, now int64) (protocol.SourceFactSnapshot, bool) {
	return r.LatestLiveFact(now, func(fact protocol.SourceFactSnapshot) bool {
		identifiedHarness := fact.Kind == protocol.SourceHarness &&
			fact.SessionID != "" &&
			state.HarnessFromSourceKey(fact.Key, fact.SessionID) != ""
		authoritativeStopProbe := fact.Kind == protocol.SourceProbe &&
			fact.Terminated &&
			fact.Action == "stop" &&
			isAuthoritativeSupervisorStopProbe(fact.Key)
		return (identifiedHarness || authoritativeStopProbe) && !fact.PipeMode
	})
}

func isAuthoritativeSupervisorStopProbe(key string) bool {
	switch key {
	case screenPromptProbeSource, claudeScreenStopProbeSource, copilotTranscriptStopProbeSource:
		return true
	default:
		return false
	}
}

func (h *Handler) dispatchASLSupervisorNotification(pending *aslSupervisorNotification) {
	if pending == nil {
		return
	}
	if pending.bypassCooldown && h.notifier != nil {
		h.notifier.ResetActionCooldown(pending.windowID, "elicitation")
	}
	h.maybeNotifyTraced(
		pending.windowID,
		pending.sessionTitle,
		pending.account,
		"elicitation",
		false,
		notification.NotificationTrace{
			SourceEventID: pending.sourceEventID,
			Harness:       pending.harness,
			Profile:       pending.account,
			SessionID:     pending.sessionID,
			RunID:         pending.runID,
		},
	)
}

// clearASLSupervisorQuestionLocked retracts this run's probe and removes its
// cached projection. It preserves the source's sequence cutoff, so polling an
// unchanged lease or restoring acknowledged state cannot resurrect the icon.
func (h *Handler) clearASLSupervisorQuestionLocked(
	windowID int,
	runID string,
	seq uint64,
	now time.Time,
	reason string,
) {
	h.companionDirty()
	h.aslSupervisors.ClearProjection(asl.LeaseRef{WindowID: windowID, Key: runID})
	st, ok := h.windowStateLocked(windowID)
	if !ok || st.Reducer == nil {
		return
	}
	source := asl.QuestionSource(runID)
	if !st.Reducer.CanRetract(source) {
		return
	}
	before := st.Reducer.Reduce(now.Unix())
	if !st.Reducer.Retract(source, seq, now.Unix()) {
		return
	}
	st.ShadowSeq++
	effective := st.Reducer.Reduce(now.Unix())
	h.publishEffectiveLocked(windowID, st, effective)
	h.syncRendererMetadataLocked(windowID)
	if effective != before {
		h.markWindowDirtyLocked(windowID)
	} else {
		h.markWindowActivityDirtyLocked(windowID)
	}
	h.appendWatchdogEventLocked(
		windowID,
		windowID,
		now,
		eventASLSupervisorQuestion,
		"idle",
		string(source.Kind)+":"+source.Key,
		reason,
	)
}

func (h *Handler) finishASLSupervisorQuestion(windowID int, runID string, now time.Time) {
	h.companionDirty()
	if windowID <= 0 || runID == "" {
		return
	}
	h.stateMu.Lock()
	h.aslSupervisors.Retire(asl.LeaseRef{WindowID: windowID, Key: runID})
	seq := uint64(0)
	if st, ok := h.windowStateLocked(windowID); ok && st.Reducer != nil {
		if fact, known := st.Reducer.Fact(asl.QuestionSource(runID)); known {
			seq = fact.Seq + 1
		}
	}
	h.clearASLSupervisorQuestionLocked(
		windowID,
		runID,
		seq,
		now,
		"ASL run finished; supervisor question projection retired",
	)
	h.stateMu.Unlock()
}
