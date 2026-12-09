package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// lifecycleRecordsFor counts the in-flight dispatches holding one tab's lifecycle
// exclusion. It is the evidence a refusal actually refused: a second effect would
// have minted a second request against the same tab, whether or not its command
// was ever run.
func lifecycleRecordsFor(m Model, tabID int) int {
	held := 0
	for _, dispatch := range m.sessionActions.InFlight() {
		if sessionactions.Destructive(dispatch.Action) && dispatch.Target.TabID() == tabID {
			held++
		}
	}
	return held
}

// applyDashboardPressure accumulates more dispatches than the correlation record
// holds, without completing any of them: every other row's own lifecycle action,
// through both entry points in turn, and then a run of churn the guard does not
// read — Open session, which ends nothing, and Launch another, which is recorded
// like any dispatch but is deliberately outside the single-flight set.
//
// withCloses says whether the other rows may be CLOSED. The recovery stack has a
// bound of its own, and nineteen other closes would reach it; the cases that
// assert on the held close's recovery pass false so that the only bookkeeping
// under pressure is the controller's, which is what the finding is about.
func applyDashboardPressure(t *testing.T, m Model, rows []session.RunningSession, held session.RunningSession, withCloses bool) Model {
	t.Helper()
	lifecycle := []commands.ID{commands.RestartSession, commands.OverrideProfile}
	if withCloses {
		lifecycle = append(lifecycle, commands.CloseSession)
	}
	drove := 0
	for i, row := range rows {
		if row.WindowID == held.WindowID {
			continue
		}
		surface := singleFlightSurfaces[i%len(singleFlightSurfaces)]
		action := lifecycle[i%len(lifecycle)]
		m = selectRow(t, m, row)
		var cmd tea.Cmd
		m, cmd = beginLifecycleVia(t, m, surface, action, row)
		if cmd == nil {
			t.Fatalf("%s on tab %d via the %s dispatched nothing", action, row.TabID, surface)
		}
		if got := lifecycleRecordsFor(m, row.TabID); got != 1 {
			t.Fatalf("tab %d holds %d lifecycle records after its own %s, want 1", row.TabID, got, action)
		}
		drove++
	}
	// Churn on the held row itself. Neither action ends or replaces the process,
	// so neither is refused and neither holds the tab — but both take a place in
	// the record the held operation is correlated through.
	m = selectRow(t, m, held)
	for i := 0; i < maxDashboardChurn; i++ {
		churn := commands.FocusSession
		if i%4 == 3 {
			churn = commands.LaunchAnother
		}
		var cmd tea.Cmd
		m, cmd = beginLifecycleVia(t, m, singleFlightSurfaces[i%len(singleFlightSurfaces)], churn, held)
		if cmd == nil {
			t.Fatalf("%s #%d on the held row dispatched nothing", churn, i+1)
		}
		if got := warningToasts(m); len(got) != 0 {
			t.Fatalf("%s #%d on the held row was refused: %+v", churn, i+1, got)
		}
		drove++
	}
	if drove <= 16 {
		t.Fatalf("the pressure drove %d dispatches, want more than the controller's record holds", drove)
	}
	return m
}

// maxDashboardChurn is enough non-lifecycle work on the held row to fill the
// correlation record several times over on its own.
const maxDashboardChurn = 18

// TestReviewLifecycleGuardSurvivesCorrelationPressure is the dashboard's half of
// the bound's contract: twenty rows' worth of accumulated, uncompleted work must
// not release the exclusion the operator's own restart holds, and must not lose
// the correlation its completion arrives under.
//
// The controller's record used to drop its oldest entry at sixteen whatever that
// entry was. On this surface that meant a second restart RAN — leaving two
// replacements for one row, since a restart launches before it closes — and the
// first one's result arrived as a completion nobody claimed, so the close it may
// have been never offered its undo.
func TestReviewLifecycleGuardSurvivesCorrelationPressure(t *testing.T) {
	t.Parallel()

	lifecycle := []commands.ID{commands.CloseSession, commands.RestartSession, commands.OverrideProfile}

	// Every lifecycle action held against every lifecycle retry, reached through
	// both entry points, under both confirmation settings.
	for _, confirms := range []bool{false, true} {
		for _, held := range lifecycle {
			for _, retry := range lifecycle {
				for _, surface := range singleFlightSurfaces {
					name := string(held) + "-then-" + string(retry) + "-via-" + surface
					if confirms {
						name += "-confirming"
					}
					t.Run(name, func(t *testing.T) {
						rows := pressureRows()
						m := sessionActionModel(confirms, rows...)
						row := rows[0]

						m = selectRow(t, m, row)
						m, cmd := beginLifecycleVia(t, m, "menu", held, row)
						if cmd == nil {
							t.Fatalf("the held %s dispatched nothing", held)
						}
						m = applyDashboardPressure(t, m, rows, row, held != commands.CloseSession)

						if got := lifecycleRecordsFor(m, row.TabID); got != 1 {
							t.Fatalf("the held row holds %d lifecycle records after the pressure, want the one %s", got, held)
						}
						for attempt := 0; attempt < 3; attempt++ {
							m = selectRow(t, m, row)
							m, _ = beginLifecycleVia(t, m, surface, retry, row)
							if got := lifecycleRecordsFor(m, row.TabID); got != 1 {
								t.Fatalf("retry #%d minted a second lifecycle record: %d held for tab %d", attempt+1, got, row.TabID)
							}
							warnings := warningToasts(m)
							if len(warnings) == 0 || !strings.Contains(warnings[len(warnings)-1].Text, sessionactions.ReasonLifecycleInFlight) {
								t.Fatalf("retry #%d: toasts = %+v, want a warning naming the in-flight operation", attempt+1, m.toasts)
							}
							if m.mode != ModeList {
								t.Fatalf("retry #%d left mode %v, want %v: a refusal opens no surface", attempt+1, m.mode, ModeList)
							}
						}
					})
				}
			}
		}
	}

	// The correlation is the other half of what eviction took, and the close's
	// recovery is where its loss would be visible to an operator: a completion
	// the record can no longer name is discarded, so the undo for a close that
	// really happened would never be offered.
	t.Run("the held close keeps its recovery", func(t *testing.T) {
		rows := pressureRows()
		m := sessionActionModel(false, rows...)
		row := rows[0]

		m = selectRow(t, m, row)
		m, cmd := beginLifecycleVia(t, m, "menu", commands.CloseSession, row)
		if cmd == nil {
			t.Fatal("the held close dispatched nothing")
		}
		inflight := m.sessionActions.InFlight()
		if len(inflight) != 1 {
			t.Fatalf("in flight = %+v, want the close", inflight)
		}
		request := inflight[0].Request

		m = applyDashboardPressure(t, m, rows, row, false)

		updated, _ := m.Update(commands.ActionDoneMsg{Request: uint64(request)})
		m = updated.(Model)
		entries := m.activeUndoEntries()
		if len(entries) != 1 {
			t.Fatalf("undo entries = %d, want exactly one recovery for the one closed session", len(entries))
		}
		if got := lifecycleRecordsFor(m, row.TabID); got != 0 {
			t.Fatalf("the completed close left %d lifecycle records on tab %d, want none", got, row.TabID)
		}
		// And the row is usable again, which is the same fact seen from the
		// operator's side.
		m = selectRow(t, m, row)
		m, retry := beginLifecycleVia(t, m, "palette", commands.RestartSession, row)
		if retry == nil {
			t.Fatal("the retry after the completed close dispatched nothing")
		}
		if got := lifecycleRecordsFor(m, row.TabID); got != 1 {
			t.Fatalf("the retry left %d lifecycle records on tab %d, want one", got, row.TabID)
		}
	})

	// A second close refused under pressure must not reserve a second recovery:
	// the duplicate undo is what the duplicate dispatch costs, and an operator
	// pressing u twice would relaunch one session twice.
	t.Run("no duplicate close recovery under pressure", func(t *testing.T) {
		rows := pressureRows()
		m := sessionActionModel(false, rows...)
		row := rows[0]

		m = selectRow(t, m, row)
		m, _ = beginLifecycleVia(t, m, "menu", commands.CloseSession, row)
		m = applyDashboardPressure(t, m, rows, row, false)
		m = selectRow(t, m, row)
		m, _ = beginLifecycleVia(t, m, "palette", commands.CloseSession, row)

		for _, dispatch := range m.sessionActions.InFlight() {
			if dispatch.Action != commands.CloseSession {
				continue
			}
			updated, _ := m.Update(commands.ActionDoneMsg{Request: uint64(dispatch.Request)})
			m = updated.(Model)
		}
		if got := m.activeUndoEntries(); len(got) != 1 {
			t.Fatalf("undo entries = %d, want exactly one recovery for one closed session", len(got))
		}
	})

	// Release is by completion under pressure exactly as it is without it, for
	// every outcome the host reports. A failed restart that could not be retried
	// would be a worse answer than the duplicate the guard refuses.
	t.Run("a reported completion frees the row", func(t *testing.T) {
		for name, done := range map[string]commands.ActionDoneMsg{
			"succeeded":   {},
			"failed":      {Err: errors.New("tmux refused")},
			"unconfirmed": {Unconfirmed: true},
		} {
			t.Run(name, func(t *testing.T) {
				rows := pressureRows()
				m := sessionActionModel(false, rows...)
				row := rows[0]

				m = selectRow(t, m, row)
				m, _ = beginLifecycleVia(t, m, "menu", commands.RestartSession, row)
				inflight := m.sessionActions.InFlight()
				if len(inflight) != 1 {
					t.Fatalf("in flight = %+v, want the restart", inflight)
				}
				done.Request = uint64(inflight[0].Request)

				m = applyDashboardPressure(t, m, rows, row, true)

				updated, _ := m.Update(done)
				m = updated.(Model)
				if got := lifecycleRecordsFor(m, row.TabID); got != 0 {
					t.Fatalf("a %s completion left %d lifecycle records on tab %d, want none", name, got, row.TabID)
				}
				m = selectRow(t, m, row)
				m, cmd := beginLifecycleVia(t, m, "palette", commands.CloseSession, row)
				if cmd == nil {
					t.Fatalf("the retry after a %s restart dispatched nothing", name)
				}
				if got := lifecycleRecordsFor(m, row.TabID); got != 1 {
					t.Fatalf("the retry after a %s restart left %d lifecycle records, want one", name, got)
				}
			})
		}
	})

	// Control: the pressure is nineteen other rows' work and it stays theirs.
	// Every one of them holds exactly its own exclusion, and completing one frees
	// that row alone.
	t.Run("independent rows stay usable", func(t *testing.T) {
		rows := pressureRows()
		m := sessionActionModel(false, rows...)
		held := rows[0]

		m = selectRow(t, m, held)
		m, _ = beginLifecycleVia(t, m, "menu", commands.RestartSession, held)
		m = applyDashboardPressure(t, m, rows, held, true)

		for _, row := range rows {
			if got := lifecycleRecordsFor(m, row.TabID); got != 1 {
				t.Fatalf("tab %d holds %d lifecycle records, want exactly its own", row.TabID, got)
			}
		}

		other := rows[len(rows)-1]
		var request uint64
		for _, dispatch := range m.sessionActions.InFlight() {
			if sessionactions.Destructive(dispatch.Action) && dispatch.Target.TabID() == other.TabID {
				request = uint64(dispatch.Request)
			}
		}
		if request == 0 {
			t.Fatalf("tab %d holds no lifecycle record to complete", other.TabID)
		}
		updated, _ := m.Update(commands.ActionDoneMsg{Request: request})
		m = updated.(Model)

		m = selectRow(t, m, other)
		m, cmd := beginLifecycleVia(t, m, "menu", commands.RestartSession, other)
		if cmd == nil {
			t.Fatalf("tab %d dispatched nothing after its own completion", other.TabID)
		}
		if got := lifecycleRecordsFor(m, held.TabID); got != 1 {
			t.Fatalf("the held row holds %d lifecycle records, want the one restart it started with", got)
		}
	})
}
