package state

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/conversation"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// amx_state schema versions. v1 payloads predate the discriminator entirely
// (decoded Schema stays 0). v2 introduced source facts; v3 added durable route
// origins and acknowledgement timestamps; v4 adds validated harness-process
// ownership to eligible facts.
const (
	statePayloadSchemaV2 = 2
	statePayloadSchemaV3 = 3
	statePayloadSchemaV4 = 4

	// harnessProcessTokenVersionUTC distinguishes process fingerprints written
	// after both ps producers began pinning TZ=UTC. Early schema-v4 payloads
	// omitted this marker and may contain tokens rendered in any timezone; their
	// underlying facts remain valid, but lifecycle ownership must fail open.
	harnessProcessTokenVersionUTC = 1
)

// legacyV1MigrationKey is the synthetic source key given to facts migrated
// from a schema-v1 payload, whose scalar action carries no source identity.
const legacyV1MigrationKey = "v1"

type windowStatePayload struct {
	Schema                     int                        `json:"v,omitempty"`
	Action                     string                     `json:"a,omitempty"`
	GuardAction                string                     `json:"g,omitempty"`
	GuardExpiresAt             int64                      `json:"gx,omitempty"`
	CopilotToolPermissionState CopilotToolPermissionState `json:"cp,omitempty"`
	SubagentCount              int                        `json:"sc,omitempty"`
	LastActiveEvent            string                     `json:"lae,omitempty"`
	Looping                    bool                       `json:"l,omitempty"`
	NotifiedStale              bool                       `json:"ns,omitempty"`
	ContextLimitNotified       bool                       `json:"cln,omitempty"`
	PendingReset               ResetFlowState             `json:"pr,omitempty"`
	PipeMode                   bool                       `json:"pm,omitempty"`
	Account                    string                     `json:"acct,omitempty"`
	Harness                    string                     `json:"h,omitempty"`
	LastEventAt                int64                      `json:"t,omitempty"`
	ProcessTokenVersion        int                        `json:"pv,omitempty"`
	// BusySince is the busy-stretch anchor. It was added inside schema v4
	// rather than bumping the schema: older readers ignore it, and a payload
	// written without it restores zero and self-heals on the next publish.
	BusySince int64 `json:"bs,omitempty"`
	// PresentationChangedAt is the dashboard-visible transition clock in unix
	// milliseconds. It is additive within schema v4: an older payload restores
	// zero, and older readers ignore this compact key.
	PresentationChangedAt int64  `json:"pc,omitempty"`
	ReviewEpoch           string `json:"re,omitempty"`
	ReviewTurn            string `json:"rt,omitempty"`
	// Unseen is the durable unseen bit, added inside schema v4 on the same terms
	// as BusySince above: older readers ignore it, and a payload written without
	// it restores zero. Because the polarity is inverted (zero means *seen*)
	// that absent key is the safe answer rather than a lossy one — a pre-field
	// payload restores the row as already read instead of re-raising a stop the
	// user cleared before the restart. omitempty is what makes the false case
	// indistinguishable from the pre-field case, which is intended.
	Unseen bool `json:"us,omitempty"`

	// Schema v2+: bounded source facts plus the shadow effective generation.
	Facts            []protocol.SourceFactSnapshot `json:"f,omitempty"`
	EffectiveIcon    string                        `json:"ei,omitempty"`
	EffectiveLooping bool                          `json:"el,omitempty"`
	EffectiveKind    string                        `json:"ek,omitempty"`
	EffectiveKey     string                        `json:"ey,omitempty"`
	EffectiveGen     uint64                        `json:"eg,omitempty"`
	ShadowSeq        uint64                        `json:"sq,omitempty"`
	// Conversation is a redundant, reader-friendly projection of Facts. It is
	// written for durable diagnostics but never trusted on restore; Facts remain
	// the authoritative source and prevent a stale projection from claiming a
	// reused pane.
	Conversation *conversation.Identity `json:"c,omitempty"`
}

// MarshalStatePayload returns compact JSON for the runtime checkpoint. The
// event ring buffer is intentionally not persisted. It always writes schema
// v4: the reducer's facts and effective generation are the authoritative record
// of the visible icon and looping, and the legacy scalar fields ride alongside
// as compatibility metadata and divergence evidence (older readers and v1
// restore still parse them; they no longer write the visible state). The facts
// were already bounded by Compact on the shadow path, so only live/recent facts
// reach the payload.
func (s WindowState) MarshalStatePayload() (string, error) {
	uv := windowStatePayload{
		Schema:                     statePayloadSchemaV4,
		Action:                     s.LastAction,
		GuardAction:                s.GuardAction,
		CopilotToolPermissionState: s.CopilotToolPermissionState,
		SubagentCount:              s.SubagentCount,
		LastActiveEvent:            s.LastActiveEvent,
		Looping:                    s.Looping,
		NotifiedStale:              s.NotifiedStale,
		ContextLimitNotified:       s.ContextLimitNotified,
		PendingReset:               s.PendingReset,
		PipeMode:                   s.LastPipeMode,
		Account:                    s.LastAccount,
		Harness:                    s.LastHarness,
		Unseen:                     s.Unseen,
		ReviewEpoch:                s.ReviewEpoch,
		ReviewTurn:                 s.ReviewTurn,
	}
	if !s.GuardExpiresAt.IsZero() {
		uv.GuardExpiresAt = s.GuardExpiresAt.Unix()
	}
	if !s.Activity.IsZero() {
		uv.LastEventAt = s.Activity.Unix()
	}
	if !s.BusySince.IsZero() {
		uv.BusySince = s.BusySince.Unix()
	}
	if !s.PresentationChangedAt.IsZero() {
		uv.PresentationChangedAt = s.PresentationChangedAt.UnixMilli()
	}
	if s.Reducer != nil {
		uv.Facts = s.Reducer.Facts()
		for _, fact := range uv.Facts {
			if fact.HarnessProcessHarness != "" || fact.HarnessProcessPID != 0 ||
				fact.HarnessProcessStartToken != "" {
				uv.ProcessTokenVersion = harnessProcessTokenVersionUTC
				break
			}
		}
	}
	uv.EffectiveIcon = s.Effective.Icon
	uv.EffectiveLooping = s.Effective.Looping
	uv.EffectiveKind = string(s.Effective.Source.Kind)
	uv.EffectiveKey = s.Effective.Source.Key
	uv.EffectiveGen = s.EffectiveGen
	uv.ShadowSeq = s.ShadowSeq
	if identity, ok := s.CurrentConversation(time.Now().Unix()); ok {
		identityCopy := identity
		uv.Conversation = &identityCopy
	}
	data, err := json.Marshal(uv)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// UnmarshalStatePayload restores WindowState from a runtime checkpoint payload.
// The event ring buffer is intentionally left empty. All wire schemas are
// readable: v2/v3/v4 payloads restore the reducer's source facts (including
// acknowledgement cutoffs and ASL leases) and the effective generation, while
// a v1 payload — which predates the schema discriminator — migrates its
// scalar action and loop marker into synthetic legacy-source facts. The v2+
// conversation projection is intentionally re-derived from Facts rather than
// trusted directly. Writing always produces v4 (see MarshalStatePayload), so v1-v3
// exist only on the read side. Process ownership is admitted only from v4
// payloads whose token-version marker proves their ps lstart values were
// rendered under UTC. Older schemas and pre-marker v4 payloads keep their
// watchdog-only fallback even if process fields are present.
func (s *WindowState) UnmarshalStatePayload(value string) error {
	if strings.TrimSpace(value) == "" {
		*s = WindowState{}
		return nil
	}
	var uv windowStatePayload
	if err := json.Unmarshal([]byte(value), &uv); err != nil {
		return err
	}
	*s = WindowState{
		LastAction:                 uv.Action,
		GuardAction:                uv.GuardAction,
		CopilotToolPermissionState: uv.CopilotToolPermissionState,
		SubagentCount:              uv.SubagentCount,
		LastActiveEvent:            uv.LastActiveEvent,
		Looping:                    uv.Looping,
		NotifiedStale:              uv.NotifiedStale,
		ContextLimitNotified:       uv.ContextLimitNotified,
		PendingReset:               uv.PendingReset,
		LastPipeMode:               uv.PipeMode,
		LastAccount:                uv.Account,
		LastHarness:                uv.Harness,
		ReviewEpoch:                uv.ReviewEpoch,
		ReviewTurn:                 uv.ReviewTurn,
	}
	if uv.GuardExpiresAt != 0 {
		s.GuardExpiresAt = time.Unix(uv.GuardExpiresAt, 0)
	}
	if uv.LastEventAt != 0 {
		s.Activity = time.Unix(uv.LastEventAt, 0)
	}
	if uv.Schema >= statePayloadSchemaV4 && uv.PresentationChangedAt != 0 {
		s.PresentationChangedAt = time.UnixMilli(uv.PresentationChangedAt)
	}
	s.LoopingSet = true
	s.StateSet = true
	s.DesiredIcon = protocol.IconState(s.LastAction)
	if uv.Schema >= statePayloadSchemaV2 {
		s.restoreReducerV2(uv)
		// The reducer is authoritative for visible state, so a v2/v3/v4 restore with
		// facts resumes from the persisted effective state rather than the
		// legacy scalar (they only diverge for payloads written before the
		// cutover). A fact-less payload keeps the legacy-derived view.
		if s.Reducer != nil {
			s.DesiredIcon = s.Effective.Icon
			s.Looping = s.Effective.Looping
		}
	} else {
		s.migrateReducerV1(uv)
	}
	return nil
}

// restoreReducerV2 rebuilds the shadow reducer from a schema-v2/v3/v4 payload. The
// reducer is created with zero thresholds; the restore path re-binds the
// daemon's configured ReducerConfig afterward (restoreWindowPayloadLocked), since a
// deserializer has no access to the owning Handler.
// RekeyMigratedFacts moves the window's v1-migrated facts onto its live
// per-window key, including the effective state's own source when that is what
// the migration produced. Keeping the two in one call is what stops a restored
// window from publishing an effective source no fact still owns.
func (s *WindowState) RekeyMigratedFacts(windowID int) bool {
	if s.Reducer == nil || !s.Reducer.RekeyMigratedFacts(windowID) {
		return false
	}
	if s.Effective.Source.Key == legacyV1MigrationKey {
		s.Effective.Source.Key = protocol.WindowKey(windowID)
	}
	return true
}

func (s *WindowState) restoreReducerV2(uv windowStatePayload) {
	if len(uv.Facts) > 0 {
		facts := uv.Facts
		if uv.Schema < statePayloadSchemaV4 || uv.ProcessTokenVersion != harnessProcessTokenVersionUTC {
			facts = append([]protocol.SourceFactSnapshot(nil), facts...)
			for i := range facts {
				facts[i].ClearHarnessProcessIdentity()
			}
		}
		r := NewReducer(ReducerConfig{})
		r.Restore(facts)
		s.Reducer = r
	}
	s.Effective = EffectiveState{
		Icon:    uv.EffectiveIcon,
		Looping: uv.EffectiveLooping,
	}
	if s.Reducer != nil && s.Reducer.LoopStateKnown() {
		// Paused leases from older builds were normalized during Restore.
		// Correct the persisted scalar before compaction can discard old facts.
		s.Effective.Looping = s.Reducer.Reduce(uv.LastEventAt).Looping
	}
	if uv.EffectiveKind != "" {
		s.Effective.Source = protocol.SourceID{Kind: protocol.SourceKind(uv.EffectiveKind), Key: uv.EffectiveKey}
	}
	s.EffectiveGen = uv.EffectiveGen
	s.ShadowSeq = uv.ShadowSeq
	// The busy-stretch anchor is not a reducer fact, but it rides the same
	// schema gate: only v2+ payloads can carry one, and a v4 payload written
	// before the field existed leaves it zero for the restore path to re-stamp.
	if uv.BusySince != 0 {
		s.BusySince = time.Unix(uv.BusySince, 0)
	}
	// The unseen bit rides the same gate for the same reason. Restoring it only
	// from v2+ means a v1 payload cannot carry one at all, which is the correct
	// answer rather than a lossy one: absent means seen, so the row restores
	// quietly and the next publish re-raises it if the turn is still unread.
	s.Unseen = uv.Unseen
	// Never hand out a receipt sequence at or below a restored fact's: the
	// reducer would discard the next live event as reordered.
	if s.Reducer != nil {
		if maxSeq := s.Reducer.MaxSeq(); s.ShadowSeq < maxSeq {
			s.ShadowSeq = maxSeq
		}
	}
}

// migrateReducerV1 converts a schema-v1 payload into synthetic reducer facts.
// The scalar action carries no source identity, so it becomes a legacy-kind
// fact (guard-grace terminal suppression); a persisted loop marker becomes a
// between-turns ASL lease so the shadow loop marker survives the migration.
func (s *WindowState) migrateReducerV1(uv windowStatePayload) {
	var facts []protocol.SourceFactSnapshot
	if uv.Action != "" {
		fact := protocol.SourceFactSnapshot{
			Kind:   protocol.SourceLegacy,
			Key:    legacyV1MigrationKey,
			Action: uv.Action,
			Icon:   ActionIcon(uv.Action),
			Seq:    1,
			At:     uv.LastEventAt,
		}
		if protocol.IsTerminalAction(uv.Action) {
			fact.Terminated = true
			fact.TerminalAt = uv.LastEventAt
		}
		facts = append(facts, fact)
	}
	if uv.Looping {
		facts = append(facts, protocol.SourceFactSnapshot{
			Kind:      protocol.SourceASL,
			Key:       legacyV1MigrationKey,
			Action:    "idle",
			Seq:       1,
			At:        uv.LastEventAt,
			Phase:     ASLPhaseBetween,
			LeaseLive: true,
		})
	}
	if len(facts) == 0 {
		return
	}
	r := NewReducer(ReducerConfig{})
	r.Restore(facts)
	s.Reducer = r
	s.ShadowSeq = 1
	s.Effective = EffectiveState{Looping: uv.Looping}
	if icon := ActionIcon(uv.Action); icon != "" {
		s.Effective.Icon = icon
		s.Effective.Source = protocol.SourceID{Kind: protocol.SourceLegacy, Key: legacyV1MigrationKey}
	}
}

// EditRecord is one file a window's agent changed. At is the latest change;
// Notified marks a collision on it already announced, so one overlap raises
// one notification until the record ages out.
type EditRecord struct {
	At       time.Time
	Notified bool
}
