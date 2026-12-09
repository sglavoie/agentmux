package daemon

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/events"
	"github.com/sglavoie/agentmux/internal/daemon/probes"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/state"
	"github.com/sglavoie/agentmux/internal/diagnostics"
)

// collectProcessLifecycleCandidates snapshots only ordinary, unacknowledged
// process groups for which the reducer's exit policy can currently mutate at
// least one fact. Protected pipe-mode attention/error-only groups and already
// terminal interactive groups with no live agents are left on acknowledgement
// or watchdog policy and are not polled forever.
func (h *Handler) collectProcessLifecycleCandidates() []processLifecycleCandidate {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()

	candidates := make([]processLifecycleCandidate, 0)
	for windowID, st := range h.store {
		if st == nil || st.Reducer == nil {
			continue
		}
		allFacts := st.Reducer.Facts()
		groups := make(map[protocol.HarnessProcessIdentity][]protocol.SourceFactSnapshot)
		for _, fact := range allFacts {
			if fact.Acked || !ordinaryLifecycleSource(fact.Kind) {
				continue
			}
			identity, ok := protocol.CanonicalHarnessProcessIdentity(protocol.HarnessProcessIdentity{
				Harness: fact.HarnessProcessHarness, PID: fact.HarnessProcessPID,
				StartToken: fact.HarnessProcessStartToken,
			})
			if !ok {
				continue
			}
			groups[identity] = append(groups[identity], fact)
		}
		for identity, facts := range groups {
			pipeMode, consistent := state.LifecycleGroupPipeMode(facts)
			if !consistent || !lifecycleGroupCanChange(st.PendingReset, identity, pipeMode, facts, allFacts) {
				continue
			}
			factReceipts := make([]processLifecycleFactReceipt, 0, len(facts))
			for _, fact := range facts {
				factReceipts = append(factReceipts, processLifecycleFactReceipt{
					source: fact.Source(), seq: fact.Seq, causalOrder: fact.CausalOrder, pipeMode: fact.PipeMode,
					originWindowID: fact.OriginWindowID, sessionID: fact.SessionID, terminated: fact.Terminated,
				})
			}
			sort.Slice(factReceipts, func(i, j int) bool {
				return protocol.SourceIDLess(factReceipts[i].source, factReceipts[j].source)
			})
			candidates = append(candidates, processLifecycleCandidate{
				windowID: windowID, receipt: st.ShadowSeq, identity: identity,
				pipeMode: pipeMode, facts: factReceipts,
			})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		left, right := candidates[i], candidates[j]
		if left.windowID != right.windowID {
			return left.windowID < right.windowID
		}
		if left.identity.Harness != right.identity.Harness {
			return left.identity.Harness < right.identity.Harness
		}
		if left.identity.PID != right.identity.PID {
			return left.identity.PID < right.identity.PID
		}
		return left.identity.StartToken < right.identity.StartToken
	})
	return candidates
}

// appendProcessLifecycleEventLocked publishes one schema-v10 process exit row
// and updates the durable intervention counters in the same critical section
// as reducer settlement. Callers hold stateMu.
func (h *Handler) appendProcessLifecycleEventLocked(
	windowID int,
	at time.Time,
	action string,
	observation probes.HarnessProcessInspection,
	identity protocol.HarnessProcessIdentity,
	pipeMode bool,
	terminalHookEvidence string,
	result state.HarnessProcessExitResult,
	sources []protocol.ProcessLifecycleSourceEvidence,
	primary protocol.ProcessLifecycleSourceEvidence,
	renderGeneration uint64,
) {
	before, after := events.EffectiveStateEvidence(result.Before), events.EffectiveStateEvidence(result.After)
	withdrawnFacts, clearedSubagents, synthesizedStop := result.WithdrawnFacts, result.ClearedSubagents, result.SynthesizedStop
	originWindowID := primary.OriginWindowID
	if originWindowID <= 0 {
		originWindowID = windowID
	}
	h.appendEventLocked(windowID, protocol.SessionEvent{
		At: at.Unix(), Event: protocol.EventHarnessProcessExited, Action: action,
		Source: identity.Harness, Reason: result.Reason, ResultIconState: result.After.Icon,
		SourceKind: primary.SourceKind, SourceKey: primary.SourceKey,
		OriginWindowID: originWindowID, TargetWindowID: windowID,
		ProducerHarness: identity.Harness, TargetHarness: identity.Harness,
		ReducerDecision: protocol.DecisionApplied, ReducerReason: result.Reason, DecisionReason: result.Reason,
		EffectiveBefore: &before, EffectiveAfter: &after, RenderGeneration: renderGeneration,
		ProcessHarness: identity.Harness, ProcessPID: identity.PID,
		ProcessStartToken: identity.StartToken, ProcessObservation: string(observation),
		ProcessMode: processLifecycleMode(pipeMode), ProcessSources: sources,
		WithdrawnFacts: &withdrawnFacts, ClearedSubagents: &clearedSubagents,
		SynthesizedStop: &synthesizedStop, TerminalHookEvidence: terminalHookEvidence,
	})
	meta := h.windowMetadata[windowID]
	meta.Watchdog.LastEvent = protocol.EventHarnessProcessExited
	meta.Watchdog.LastReason = result.Reason
	meta.Watchdog.LastAt = at.Unix()
	meta.Watchdog.ProcessExits++
	meta.Watchdog.LastProcessExitReason = result.Reason
	meta.Watchdog.LastProcessExitObservation = string(observation)
	meta.Watchdog.LastProcessExitAt = at.Unix()
	h.windowMetadata[windowID] = meta
}

func processLifecycleMode(pipeMode bool) string {
	if pipeMode {
		return "pipe"
	}
	return "interactive"
}

func processLifecycleSources(
	candidate processLifecycleCandidate,
	result state.HarnessProcessExitResult,
	facts []protocol.SourceFactSnapshot,
) ([]protocol.ProcessLifecycleSourceEvidence, protocol.ProcessLifecycleSourceEvidence, string) {
	factBySource := make(map[protocol.SourceID]protocol.SourceFactSnapshot, len(facts))
	for _, fact := range facts {
		factBySource[fact.Source()] = fact
	}
	affected := make(map[protocol.SourceID]bool)
	for _, source := range result.WithdrawnSources {
		affected[source] = true
	}
	for _, source := range result.ClearedSubagentSources {
		affected[source] = true
	}
	if result.SynthesizedStop {
		var newest *protocol.SourceFactSnapshot
		for _, receipt := range candidate.facts {
			fact, ok := factBySource[receipt.source]
			if !ok || fact.PipeMode || !lifecycleParentFact(fact) || fact.Acked {
				continue
			}
			if newest == nil || lifecycleFactMoreRecent(fact, *newest) {
				candidateFact := fact
				newest = &candidateFact
			}
		}
		if newest != nil {
			affected[newest.Source()] = true
		}
	}
	if len(affected) == 0 && len(candidate.facts) > 0 {
		affected[candidate.facts[0].source] = true
	}
	ids := make([]protocol.SourceID, 0, len(affected))
	for source := range affected {
		ids = append(ids, source)
	}
	protocol.SortSourceIDs(ids)
	sources := make([]protocol.ProcessLifecycleSourceEvidence, 0, len(ids))
	sessionID := ""
	for _, source := range ids {
		fact := factBySource[source]
		origin := fact.OriginWindowID
		if origin <= 0 {
			origin = candidate.windowID
		}
		if sessionID == "" {
			sessionID = fact.SessionID
		}
		sources = append(sources, protocol.ProcessLifecycleSourceEvidence{
			SourceKind: string(source.Kind), SourceKey: source.Key, OriginWindowID: origin,
		})
	}
	primary := protocol.ProcessLifecycleSourceEvidence{OriginWindowID: candidate.windowID}
	if len(sources) > 0 {
		primary = sources[0]
	}
	return sources, primary, sessionID
}

// recordProcessInspectionFailures emits one bounded degraded record per minute
// while any candidate remains unknown. Successful alive/missing/replaced polls
// are intentionally silent.
func (h *Handler) recordProcessInspectionFailures(
	observedAt time.Time,
	identities []protocol.HarnessProcessIdentity,
	inspections map[protocol.HarnessProcessIdentity]probes.HarnessProcessInspection,
) {
	if h == nil || h.decisionJournal == nil {
		return
	}
	unknown := 0
	for _, identity := range identities {
		if inspections[identity] == probes.HarnessProcessUnknown || inspections[identity] == "" {
			unknown++
		}
	}
	if unknown == 0 {
		return
	}
	h.processDiagnosticsMu.Lock()
	if !h.lastProcessInspectionFailureAt.IsZero() {
		elapsed := observedAt.Sub(h.lastProcessInspectionFailureAt)
		if elapsed >= 0 && elapsed < processInspectionFailureJournalInterval {
			h.processDiagnosticsMu.Unlock()
			return
		}
	}
	h.lastProcessInspectionFailureAt = observedAt
	h.processDiagnosticsMu.Unlock()

	envelope := diagnostics.NewEnvelope(processLifecycleJournalStage)
	envelope.ObservedAt = observedAt
	envelope.Outcome = "degraded"
	envelope.Reason = "inspection_unknown"
	envelope.Evidence = map[string]string{
		"attempted_processes": fmt.Sprint(len(identities)),
		"unknown_processes":   fmt.Sprint(unknown),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	h.decisionJournal.TryAppend(ctx, envelope)
}

func (h *Handler) recordProcessLifecycleSettlement(at time.Time, record processLifecycleDiagnostic) {
	if h == nil || h.decisionJournal == nil {
		return
	}
	primary := protocol.ProcessLifecycleSourceEvidence{}
	if len(record.sources) > 0 {
		primary = record.sources[0]
	}
	envelope := diagnostics.NewEnvelope(processLifecycleJournalStage)
	envelope.Harness = record.identity.Harness
	envelope.WindowID = record.windowID
	envelope.SessionID = record.sessionID
	envelope.ObservedAt = at
	envelope.Outcome = "settled"
	envelope.Reason = record.result.Reason
	envelope.Evidence = map[string]string{
		"event":                  protocol.EventHarnessProcessExited,
		"process_harness":        record.identity.Harness,
		"process_pid":            fmt.Sprint(record.identity.PID),
		"process_start_token":    record.identity.StartToken,
		"process_observation":    string(record.observation),
		"process_mode":           record.mode,
		"source_kind":            primary.SourceKind,
		"source_key":             primary.SourceKey,
		"origin_window_id":       fmt.Sprint(primary.OriginWindowID),
		"before_icon":            record.result.Before.Icon,
		"before_looping":         fmt.Sprint(record.result.Before.Looping),
		"before_source_kind":     string(record.result.Before.Source.Kind),
		"before_source_key":      record.result.Before.Source.Key,
		"after_icon":             record.result.After.Icon,
		"after_looping":          fmt.Sprint(record.result.After.Looping),
		"after_source_kind":      string(record.result.After.Source.Kind),
		"after_source_key":       record.result.After.Source.Key,
		"withdrawn_facts":        fmt.Sprint(record.result.WithdrawnFacts),
		"cleared_subagents":      fmt.Sprint(record.result.ClearedSubagents),
		"synthesized_stop":       fmt.Sprint(record.result.SynthesizedStop),
		"terminal_hook_evidence": record.terminalHookEvidence,
		"render_generation":      fmt.Sprint(record.renderGeneration),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	h.decisionJournal.TryAppend(ctx, envelope)
}
