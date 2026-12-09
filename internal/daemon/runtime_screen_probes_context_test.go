package daemon

import (
	"os/exec"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/hookevent"
	"github.com/sglavoie/agentmux/internal/runtimesession"
)

// The context-limit banner on a working agent's screen turns it to the error
// state once, with one notification; a pane that cannot be read reports
// nothing.
func TestContextLimitBannerIsDetectedOnTmux(t *testing.T) {
	banner := loadClaudeContextLimitFixture(t)
	eachProbedTmux(t, func(t *testing.T, s *probedSession) {
		s.startTurn()
		now := time.Now()

		s.unreadable()
		s.tick(now)
		if icon := s.icon(); icon != "bolt" || s.rec.len() != 0 {
			t.Fatalf("unreadable pane: icon %q, %d notifications; want bolt and none", icon, s.rec.len())
		}

		s.show(banner)
		s.tick(now.Add(time.Second))
		if icon := s.icon(); icon != "error" {
			t.Fatalf("icon with the banner on screen = %q; want error", icon)
		}
		s.h.stateMu.Lock()
		notified, lastAction := s.h.store[s.slot].ContextLimitNotified, s.h.store[s.slot].LastAction
		s.h.stateMu.Unlock()
		if !notified || lastAction != "stop_failure" {
			t.Fatalf("notified=%v last action %q; want the banner recorded as stop_failure", notified, lastAction)
		}
		detail := s.h.Handle(protocol.Request{Type: protocol.TypeSessionDetail, WindowID: s.slot})
		ev, ok := lastEventNamed(detail.Events, claudeContextLimitProbeEvent)
		if !ok || ev.Action != "stop_failure" || ev.ResultIconState != "error" || ev.CurrentIconState != "bolt" || !ev.ContextLimit {
			t.Fatalf("banner event = %+v (%v); want stop_failure bolt->error marked context_limit", ev, ok)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		notifications := s.rec.len()
		if notifications != 1 {
			t.Fatalf("notifications = %d; want 1 (%+v)", notifications, s.rec.snapshot())
		}

		// The banner stays on screen: nothing more is said about it.
		s.tick(now.Add(2 * time.Second))
		s.tick(now.Add(3 * time.Second))
		if s.icon() != "error" || s.rec.len() != notifications {
			t.Fatalf("after two more ticks: icon %q, %d notifications; want error and still %d", s.icon(), s.rec.len(), notifications)
		}
	})
}

// A tmux screen is only evidence about the registered pane of the registered
// server generation while its agent runs. A capture from a restarted server,
// or of a pane whose agent exited, is treated as no capture.
func TestTmuxScreensFromAnotherGenerationOrAnExitedPaneAreNoEvidence(t *testing.T) {
	banner := loadClaudeContextLimitFixture(t)
	for name, spoil := range map[string]func(*fakePaneScreens){
		"another server generation": func(s *fakePaneScreens) { s.generation = "tmux-t-2" },
		"an exited pane":            func(s *fakePaneScreens) { s.exited = true },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, screens := newProbedTmuxSession(t)
				screens.set(spoil)
				s.show(banner)
				s.startTurn()
				s.tick(time.Now())
				if icon := s.icon(); icon != "bolt" || s.rec.len() != 0 {
					t.Fatalf("icon %q, %d notifications; want the banner ignored", icon, s.rec.len())
				}

				s.show(claudeIdleScreen)
				s.stopHeld()
				s.tick(time.Now().Add(time.Second))
				s.tick(time.Now().Add(2 * time.Second))
				if s.confirmed() {
					t.Fatal("a screen that is not the agent's confirmed its stop")
				}
				screens.mu.Lock()
				reads := screens.reads
				screens.mu.Unlock()
				if reads == 0 {
					t.Fatal("fixture: the pane was never read")
				}
				s.h.cancelStopHold(s.slot)
			})
		})
	}
}

// A tmux stop is held for confirmation only when something can confirm it:
// a reader for its pane and a probe for its harness. Otherwise it keeps the
// short reset hold.
func TestTmuxStopIsHeldOnlyWhenItsPaneCanConfirmIt(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, harness string
		reader, want  bool
	}{
		{name: "claude with a reader", harness: harness.Claude, reader: true, want: true},
		{name: "codex with a reader", harness: harness.Codex, reader: true, want: true},
		{name: "copilot with a reader", harness: harness.Copilot, reader: true, want: true},
		{name: "copilot with no reader", harness: harness.Copilot},
		{name: "claude with no reader", harness: harness.Claude},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newProbedHandler(t)
			if tc.reader {
				h.SetRuntimeScreenReader(func(runtimesession.BackendInstance) (RuntimeScreen, error) {
					return &fakePaneScreens{generation: probedGeneration}, nil
				})
			}
			h.stateMu.Lock()
			armable := h.terminalStopHoldArmableLocked(protocol.Request{WindowID: runtimeSlotBase + 1, Action: "stop", Event: "Stop", Harness: tc.harness})
			h.stateMu.Unlock()
			if armable != tc.want {
				t.Fatalf("armable = %v; want %v", armable, tc.want)
			}
		})
	}
}

// A tmux session at rest on a finished turn costs no screen read, and one
// showing no icon is read only every few ticks: each read is a tmux client.
func TestRuntimeProbesSpareSessionsThatAreNotWorking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, screens := newProbedTmuxSession(t)
		s.show(claudeIdleScreen)
		reads := func() int {
			screens.mu.Lock()
			defer screens.mu.Unlock()
			return screens.reads
		}
		now := time.Now()
		ticks := 2 * runtimeQuietProbeEvery
		for i := range ticks {
			s.tick(now.Add(time.Duration(i) * time.Second))
		}
		if got := reads(); got != 2 {
			t.Fatalf("%d reads of a session with no icon over %d ticks; want one every %d", got, ticks, runtimeQuietProbeEvery)
		}

		// Working: read on every tick.
		s.startTurn()
		s.show("✻ Thinking… (12s · esc to interrupt)")
		before := reads()
		for i := range 3 {
			s.tick(now.Add(time.Duration(ticks+i) * time.Second))
		}
		if got := reads() - before; got != 3 {
			t.Fatalf("%d reads of a working session over 3 ticks; want 3", got)
		}

		// At rest on a finished turn: not read at all.
		s.show(claudeIdleScreen)
		s.stopHeld()
		s.tick(now.Add(time.Minute))
		s.tick(now.Add(time.Minute + time.Second))
		time.Sleep(terminalHoldTestDelay)
		synctest.Wait()
		if icon := s.icon(); icon != "stop" {
			t.Fatalf("icon = %q; want the session at rest", icon)
		}
		before = reads()
		for i := range ticks {
			s.tick(now.Add(2*time.Minute + time.Duration(i)*time.Second))
		}
		if got := reads() - before; got != 0 {
			t.Fatalf("%d reads of a session at rest; want none", got)
		}
	})
}

// The production reader against a real private tmux server: the daemon reads
// the registered pane of a tmux agent with no terminal attached,
// finds the context-limit banner on it, and reads nothing once the server is
// gone.
func TestRuntimeScreenProbeReadsARealTmuxPane(t *testing.T) {
	w := newRuntimeFaultWorld(t)
	agent := w.launch("api")
	h, _ := w.startDaemon(time.Now())
	h.SetRuntimeScreenReader(NewTmuxRuntimeScreenReader())
	requireAccepted(t, h.Handle(runtimeHook(t, agent.id, "UserPromptSubmit", hookevent.HookPayload{SessionID: "conv"})))
	slot := slotOf(t, h, agent.id)

	h.runScreenProbeTick(time.Now())
	if icon := slotIcon(h, slot); icon != "bolt" {
		t.Fatalf("icon of a working agent with nothing on screen = %q; want bolt", icon)
	}
	health := h.runtimeHealthSnapshot(time.Now())
	if health.Capture.Reads == 0 || health.Capture.Failures != 0 {
		t.Fatalf("capture health = %+v; want the pane read without failure", health.Capture)
	}

	// The stand-in agent echoes what is typed at it, which is how the banner
	// gets on its screen.
	typed := exec.Command(w.tmux.Server.Binary(), "-S", w.tmux.Server.Socket(), "send-keys", "-t", agent.launched.Pane.ID, "-l",
		"Context limit reached · /compact or /clear to continue")
	if out, err := typed.CombinedOutput(); err != nil {
		t.Fatalf("send-keys: %v\n%s", err, out)
	}
	for deadline := time.Now().Add(10 * time.Second); slotIcon(h, slot) != "error"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the banner on the pane was never detected: icon %q", slotIcon(h, slot))
		}
		h.runScreenProbeTick(time.Now())
	}
	if clients := w.survey().Clients; len(clients) != 0 {
		t.Fatalf("reading the pane attached %d terminals", len(clients))
	}
	w.requireSameAgent(agent, "its screen was read")

	// A second agent starts working and the server dies under it: its pane
	// can no longer be captured, and the probe reports a failed read and
	// changes nothing.
	other := w.launch("web")
	requireAccepted(t, h.Handle(runtimeHook(t, other.id, "UserPromptSubmit", hookevent.HookPayload{SessionID: "conv-2"})))
	otherSlot := slotOf(t, h, other.id)
	if err := w.tmux.Server.Kill(); err != nil {
		t.Fatal(err)
	}
	h.runScreenProbeTick(time.Now())
	if icon := slotIcon(h, otherSlot); icon != "bolt" {
		t.Fatalf("icon after a read of a pane that is gone = %q; want bolt kept", icon)
	}
	if after := h.runtimeHealthSnapshot(time.Now()); after.Capture.Failures == 0 {
		t.Fatalf("capture health = %+v; want the failed read counted", after.Capture)
	}
}
