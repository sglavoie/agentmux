package daemon

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/aslbridge"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/daemon/asl"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/internal/testutil"
)

// TestInstalledBridgeRoutesRunsByRuntimeSession runs a real ASL run in a
// tmux runtime session and checks its lease, question, notification, and reply
// across a daemon restart with no viewer attached.
func TestInstalledBridgeRoutesRunsByRuntimeSession(t *testing.T) {
	w := newASLWorld(t)
	tmuxPlan := w.newPlan("plan-tmux")

	// The tmux session's pane runs the real `asl run`, isolated to the world.
	// The launch hands the pane its runtime session; everything else in its
	// environment is the world's.
	paneShell := filepath.Join(w.root, "bin", "pane-shell")
	paneScript := "#!/bin/sh\nexec env -i " + shellWords(w.env) +
		" " + runtimesession.EnvVar + "=\"$" + runtimesession.EnvVar + "\" " +
		shellWords(w.runArgv(tmuxPlan)) + " > " + shellQuote(filepath.Join(w.logs, "run-plan-tmux.out")) + " 2>&1\n"
	if err := os.WriteFile(paneShell, []byte(paneScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", paneShell)

	// --- Daemon lifetime A: no desktop workspace, no companion, no attached tmux client.
	first := w.startDaemon()

	project := config.Session{Title: "api", Directory: tmuxPlan.repo, Profile: "work"}
	cfg := &config.Config{
		Accounts: []config.Account{{Name: "work", Harness: harness.Claude, Color: "blue"}},
		Sessions: []config.Session{project},
	}
	launched, err := session.LaunchOn(session.Runtime{Tmux: w.tmux.Backend, Registry: w.tmux.Registry}, project, cfg.Accounts[0], cfg)
	if err != nil {
		t.Fatalf("launch the tmux session: %v", err)
	}
	onTmux := launched.RuntimeSessionID
	if onTmux == "" {
		t.Fatal("the tmux launch registered no runtime session")
	}
	panes, err := w.tmux.Backend.Discover()
	if err != nil || len(panes) != 1 {
		t.Fatalf("tmux panes = %+v, err %v; want the one session pane", panes, err)
	}

	var tmuxSlot int
	testutil.Eventually(t, "the tmux run's lifecycle hooks to bind its runtime session", func() bool {
		slot, ok := first.boundSlot(onTmux)
		tmuxSlot = slot
		return ok && len(liveLeases(first.h, slot)) == 1
	}, testutil.Within(60*time.Second), testutil.Every(50*time.Millisecond))
	if !isRuntimeSyntheticSlot(tmuxSlot) {
		t.Fatalf("the tmux run landed on window-range slot %d", tmuxSlot)
	}
	tmuxRun := liveLeases(first.h, tmuxSlot)[0]
	t.Logf("OBSERVED tmux-asl: run %s delivered lifecycle hooks as runtime session %s; lease live on runtime slot (base+%d), daemon uses tmux only",
		tmuxRun, onTmux, tmuxSlot-runtimeSlotBase)

	// What a dashboard outside the desktop workspace binds the run on: the state query names
	// the runtime session holding the slot and the run leasing it, so the row
	// discovered from tmux and the bridge's run row meet without a window ID.
	query := first.h.Handle(protocol.Request{Type: protocol.TypeStateQuery})
	slotOwner := query.RuntimeSlots[tmuxSlot]
	if !query.OK || slotOwner.RuntimeSessionID != string(onTmux) || slotOwner.Backend != "tmux" {
		t.Fatalf("state query runtime_slots[%d] = %+v (ok %v), want runtime %s on tmux", tmuxSlot, slotOwner, query.OK, onTmux)
	}
	if runs := query.States[tmuxSlot].ASLRunIDs; len(runs) != 1 || runs[0] != tmuxRun {
		t.Fatalf("state query asl_run_ids for the tmux slot = %v, want [%s]", runs, tmuxRun)
	}
	t.Logf("OBSERVED dashboard-binding: state query ties slot base+%d to runtime session %s (backend %s) and to run %s, phases %v — the keys a dashboard with no desktop workspace binds a tmux row and its ASL run on",
		tmuxSlot-runtimeSlotBase, slotOwner.RuntimeSessionID, slotOwner.Backend, tmuxRun, query.States[tmuxSlot].ASLPhases)

	// The worker asks; the supervisor in the same session surfaces it.
	tmuxQuestion := w.surfaceQuestion(onTmux, tmuxPlan)
	testutil.Eventually(t, "the tmux session to show the supervisor question", func() bool {
		_, icon, _ := slotState(first.h, tmuxSlot)
		return icon == "question" && len(first.notificationsFor(tmuxSlot)) >= 1
	}, testutil.Within(30*time.Second), testutil.Every(50*time.Millisecond))
	if clients := w.tmuxClients(); clients != "" {
		t.Fatalf("the private tmux server has attached clients:\n%s", clients)
	}
	target := first.h.notificationTarget(tmuxSlot, "")
	if !target.Navigable || target.RuntimeSessionID != string(onTmux) || target.Backend != "tmux" {
		t.Fatalf("tmux notification target = %+v", target)
	}
	t.Logf("OBSERVED viewer-absent: question %s raised the question icon and %d notification on the tmux slot with no desktop workspace, no companion app, and zero clients attached to the private tmux server (list-clients empty); target runtime_session=%s backend=%s navigable=%v",
		tmuxQuestion, len(first.notificationsFor(tmuxSlot)), target.RuntimeSessionID, target.Backend, target.Navigable)

	// Surfacing the same open set again, and maintenance polling the run's
	// real lease projection, are the same question: still one notification.
	if again := w.surfaceQuestion(onTmux, tmuxPlan); again != tmuxQuestion {
		t.Fatalf("resurfaced question = %s; want %s", again, tmuxQuestion)
	}
	now := time.Now()
	for i := range 3 {
		first.h.maintenanceTick(now.Add(time.Duration(i+1) * 11 * time.Second))
	}
	time.Sleep(500 * time.Millisecond)
	if got := first.notificationsFor(tmuxSlot); len(got) != 1 {
		t.Fatalf("notifications for the tmux slot after a resurfaced question and three maintenance sweeps = %+v; want exactly 1", got)
	}
	if got := len(first.calls.snapshot()); got != 1 {
		t.Fatalf("daemon A dispatched %d notifications in total; want 1", got)
	}
	first.h.stateMu.Lock()
	_, supervised := first.h.aslSupervisors.Target(asl.LeaseRef{WindowID: tmuxSlot, Key: tmuxRun})
	first.h.stateMu.Unlock()
	if !supervised || len(liveLeases(first.h, tmuxSlot)) != 1 {
		t.Fatalf("after real discovery sweeps: supervised %v, leases %v", supervised, liveLeases(first.h, tmuxSlot))
	}
	t.Logf("OBSERVED notification-deduplication (same daemon): question resurfaced by a second `asl outbox wait` plus three reconcile/refresh sweeps over the real state root left exactly 1 notification")

	// A stale action token is refused by the installed bridge, and the
	// refusal changes nothing the daemon holds for the run.
	manager := aslbridge.New(aslbridge.Options{
		Mode:     aslbridge.ModeRequired,
		Command:  w.asl,
		Launcher: w.bridgeLauncher(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	bridgeCtx, cancelBridge := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancelBridge()
	manager.Start(bridgeCtx)
	defer manager.Close()
	testutil.Eventually(t, "the installed bridge to accept mutations", func() bool {
		return manager.Status().MutationsEnabled
	}, testutil.Within(60*time.Second), testutil.Every(50*time.Millisecond))
	first.h.SetASLBridge(manager)
	var row aslbridge.Row
	testutil.Eventually(t, "the bridge to project the tmux run", func() bool {
		snapshot, _, err := manager.Snapshot()
		if err != nil {
			return false
		}
		for _, candidate := range snapshot.Rows {
			if candidate.RunID == tmuxRun {
				row = candidate
				return true
			}
		}
		return false
	}, testutil.Within(30*time.Second), testutil.Every(50*time.Millisecond))
	if row.ActionToken == "" {
		t.Fatalf("bridge row for the tmux run carries no action token: %+v", row)
	}
	stale := first.h.Handle(protocol.Request{Type: protocol.TypeASLAction, ASL: &protocol.ASLRequest{
		Method:      aslbridge.MethodRunStopAfterCurrent,
		PlanDir:     row.PlanDir,
		RunID:       row.RunID,
		OperationID: "amx-s10-stale",
		ActionToken: "0000000000000000000000000000dead",
	}})
	if stale.OK || !strings.Contains(stale.Error, aslbridge.CodeStaleActionToken) {
		t.Fatalf("stale action token response = %+v; want a %s refusal", stale, aslbridge.CodeStaleActionToken)
	}
	for _, receipt := range manager.Receipts() {
		if receipt.OperationID == "amx-s10-stale" {
			t.Fatalf("a refused mutation left a receipt: %+v", receipt)
		}
	}
	if _, icon, _ := slotState(first.h, tmuxSlot); icon != "question" || len(liveLeases(first.h, tmuxSlot)) != 1 {
		t.Fatalf("a refused mutation changed the run's state: icon %q leases %v", icon, liveLeases(first.h, tmuxSlot))
	}
	t.Logf("OBSERVED stale-token-refusal: run.stop_after_current for run %s with a stale action token was refused through the daemon with %q (row state %s); no receipt recorded, question and lease unchanged",
		tmuxRun, stale.Error, row.PrimaryState)
	first.h.SetASLBridge(nil)
	manager.Close()

	// --- Daemon restart, while the run is still blocked on its question.
	first.stop()
	second := w.startDaemon()
	restoredSlot, bound := second.boundSlot(onTmux)
	if !bound || !isRuntimeSyntheticSlot(restoredSlot) {
		t.Fatalf("after restart the tmux session is bound to %d (bound %v)", restoredSlot, bound)
	}
	if leases := liveLeases(second.h, restoredSlot); len(leases) != 1 || leases[0] != tmuxRun {
		t.Fatalf("after restart the tmux slot holds leases %v; want [%s]", leases, tmuxRun)
	}
	_, restoredIcon, _ := slotState(second.h, restoredSlot)

	// The still-open question is surfaced again to the new daemon. It is the
	// question the operator was already told about.
	if again := w.surfaceQuestion(onTmux, tmuxPlan); again != tmuxQuestion {
		t.Fatalf("question after restart = %s; want %s", again, tmuxQuestion)
	}
	second.h.maintenanceTick(time.Now().Add(11 * time.Second))
	testutil.Eventually(t, "the restarted daemon to show the still-open question", func() bool {
		_, icon, _ := slotState(second.h, restoredSlot)
		return icon == "question"
	}, testutil.Within(30*time.Second), testutil.Every(50*time.Millisecond))
	time.Sleep(500 * time.Millisecond)
	afterRestart := len(second.notificationsFor(restoredSlot))
	if afterRestart != 0 {
		t.Fatalf("the restarted daemon re-notified %d time(s) for a question announced before the restart", afterRestart)
	}
	t.Logf("OBSERVED daemon-restart: new daemon restored runtime session %s on a runtime slot with run %s's lease live (icon after restore %q); the question resurfaced by `asl outbox wait` shows the question icon again with %d new notifications",
		onTmux, tmuxRun, restoredIcon, afterRestart)

	// Reply through the installed supervisor and wait for the tmux run to finish.
	w.supervise(onTmux, "inbox", "reply", tmuxPlan.dir, "--to", tmuxQuestion, "--text", "Go ahead.", "--state-dir", w.stateRoot, "--json")
	testutil.Eventually(t, "the tmux session's question to clear after its reply", func() bool {
		_, icon, _ := slotState(second.h, restoredSlot)
		return icon != "question"
	}, testutil.Within(30*time.Second), testutil.Every(50*time.Millisecond))
	testutil.Eventually(t, "the tmux run's lease to be released", func() bool {
		return len(liveLeases(second.h, restoredSlot)) == 0
	}, testutil.Within(120*time.Second), testutil.Every(50*time.Millisecond))
	t.Logf("OBSERVED tmux reply: run %s cleared its question and released its lease after restart", tmuxRun)

}
