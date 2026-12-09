package daemon

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/daemon/activity"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/hookevent"
	"github.com/sglavoie/agentmux/internal/runtimesession"
)

// The stop hold, the idle probe that confirms it, and the context-limit
// banner are exercised through the production tmux screen-probe tick.

// probedHarness is how one harness's hooks name a turn.
type probedHarness struct {
	name         string
	prompt, stop string
	payload      func(event string) hookevent.HookPayload
}

var (
	probedClaude = probedHarness{name: harness.Claude, prompt: "UserPromptSubmit", stop: "Stop",
		payload: func(string) hookevent.HookPayload { return hookevent.HookPayload{SessionID: "conv"} }}
	probedCodex = probedHarness{name: harness.Codex, prompt: "UserPromptSubmit", stop: "Stop",
		payload: func(string) hookevent.HookPayload { return hookevent.HookPayload{SessionID: "conv"} }}
	probedCopilot = probedHarness{name: harness.Copilot, prompt: "userPromptSubmitted", stop: "agentStop",
		payload: func(event string) hookevent.HookPayload {
			payload := hookevent.HookPayload{SessionIDCamel: "conv"}
			if event == "agentStop" {
				payload.StopReasonCamel = "end_turn"
			}
			return payload
		}}
)

// probedSession is one agent on one backend, with a screen the test controls.
type probedSession struct {
	t       *testing.T
	h       *Handler
	rec     *callRecorder
	slot    int
	harness probedHarness
	// show puts text on the agent's screen; unreadable makes the next reads
	// fail, which is a pane with no capture.
	show       func(text string)
	unreadable func()
	// retitle sets the title the agent's program gave its pane, and
	// showHistory what the pane's screen reads as together with its history.
	retitle     func(title string)
	showHistory func(text string)
	hook        func(event string) protocol.Response
	// tick is one pass of the daemon's screen probes.
	tick func(now time.Time)
	// end marks the runtime session ended and retires its slot.
	end func()
}

const probedGeneration = "tmux-t-1"

// fakePaneScreens is a tmux server's screens as the daemon's reader sees
// them: one pane, whose text, generation and liveness the test sets.
type fakePaneScreens struct {
	mu         sync.Mutex
	text       string
	title      string
	history    string
	err        error
	generation string
	exited     bool
	reads      int
	// captures counts whole-history reads; duringCapture runs inside one,
	// under the lock, as whatever happened to the server meanwhile.
	captures      int
	duringCapture func(*fakePaneScreens)
}

func (s *fakePaneScreens) Capture(pane backend.Ref, extent backend.Extent) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if extent != backend.ExtentAll {
		return "", errors.New("the probes capture a pane only with its history")
	}
	s.captures++
	if s.err != nil {
		return "", s.err
	}
	if s.duringCapture != nil {
		s.duringCapture(s)
	}
	return s.history, nil
}

func (s *fakePaneScreens) Observe(pane backend.Ref) (backend.Screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.err != nil {
		return backend.Screen{}, s.err
	}
	return backend.Screen{
		Instance:   runtimesession.BackendInstance{Kind: runtimesession.BackendTmux, Address: tmuxT, Generation: s.generation},
		Pane:       pane,
		Text:       s.text,
		Title:      s.title,
		Exited:     s.exited,
		CapturedAt: time.Now(),
	}, nil
}

func (s *fakePaneScreens) set(change func(*fakePaneScreens)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

func newProbedHandler(t *testing.T) (*Handler, *callRecorder) {
	t.Helper()
	notifier, rec := newTestNotifier(&config.NotificationConfig{Stop: true, Error: true})
	h := NewHandler(activity.NewStateGuard(time.Hour), notifier)
	notifier.SetIsMuted(h.IsMuted)
	h.SetStopConfirm(terminalHoldTestDelay, terminalHoldTestTimeout, true)
	return h, rec
}

// newProbedTmuxSession is the same agent on a tmux runtime session, in a
// daemon with an isolated tmux screen reader.
func newProbedTmuxSession(t *testing.T) (*probedSession, *fakePaneScreens) {
	t.Helper()
	return newProbedTmuxSessionOf(t, probedClaude)
}

func newProbedTmuxSessionOf(t *testing.T, agent probedHarness) (*probedSession, *fakePaneScreens) {
	t.Helper()
	h, rec := newProbedHandler(t)
	directory := newFakeRuntimeDirectory()
	h.SetRuntimeSessionDirectory(directory)
	runtime := newRuntimeID(t)
	directory.put(runtime, runtimesession.StateLive, runtimesession.BackendTmux, tmuxT, probedGeneration, "%7")
	screens := &fakePaneScreens{generation: probedGeneration}
	h.SetRuntimeScreenReader(func(instance runtimesession.BackendInstance) (RuntimeScreen, error) {
		if instance.Kind != runtimesession.BackendTmux || instance.Address != tmuxT {
			t.Errorf("screen reader asked for %+v; want the session's own server", instance)
		}
		return screens, nil
	})
	session := &probedSession{
		t: t, h: h, rec: rec, harness: agent,
		tick:        h.runScreenProbeTick,
		show:        func(text string) { screens.set(func(s *fakePaneScreens) { s.text, s.err = text, nil }) },
		unreadable:  func() { screens.set(func(s *fakePaneScreens) { s.err = errors.New("capture-pane failed") }) },
		retitle:     func(title string) { screens.set(func(s *fakePaneScreens) { s.title = title }) },
		showHistory: func(text string) { screens.set(func(s *fakePaneScreens) { s.history = text }) },
		hook: func(event string) protocol.Response {
			req := runtimeHook(t, runtime, event, agent.payload(event))
			req.Harness = agent.name
			return h.Handle(req)
		},
		end: func() {
			directory.setState(runtime, runtimesession.StateEnded)
			h.retireEndedRuntimeSessions(time.Now())
		},
	}
	// The first hook is what gives the session its slot.
	if resp := session.hook("SessionStart"); !resp.OK {
		t.Fatalf("SessionStart = %+v", resp)
	}
	session.slot = slotOf(t, h, runtime)
	return session, screens
}

func eachProbedTmux(t *testing.T, scenario func(t *testing.T, s *probedSession)) {
	t.Helper()
	eachProbedTmuxOf(t, probedClaude, scenario)
}

func eachProbedTmuxOf(t *testing.T, agent probedHarness, scenario func(t *testing.T, s *probedSession)) {
	t.Helper()
	t.Run("tmux", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, _ := newProbedTmuxSessionOf(t, agent)
			scenario(t, s)
		})
	})
}

func (s *probedSession) icon() string {
	s.t.Helper()
	eff, _ := windowEffective(s.t, s.h, s.slot)
	return eff.Icon
}

// startTurn sends the prompt that puts the agent to work.
func (s *probedSession) startTurn() {
	s.t.Helper()
	if resp := s.hook(s.harness.prompt); !resp.OK {
		s.t.Fatalf("%s = %+v", s.harness.prompt, resp)
	}
	if icon := s.icon(); icon != "bolt" {
		s.t.Fatalf("icon after the prompt = %q; want bolt", icon)
	}
}

// stopHeld sends the native Stop and requires it to be held for confirmation.
func (s *probedSession) stopHeld() {
	s.t.Helper()
	if resp := s.hook(s.harness.stop); !resp.OK {
		s.t.Fatalf("%s = %+v", s.harness.stop, resp)
	}
	pending, armed := terminalHoldPending(s.t, s.h, s.slot)
	if !armed || pending.class != stopHoldClassTerminal {
		s.t.Fatalf("pending hold = %+v/%v; want the stop held for confirmation", pending, armed)
	}
	if icon := s.icon(); icon != "bolt" {
		s.t.Fatalf("icon while the stop is held = %q; want bolt", icon)
	}
}

func (s *probedSession) confirmed() bool {
	pending, ok := terminalHoldPending(s.t, s.h, s.slot)
	return ok && pending.confirmed
}

// An idle screen confirms the held stop after two agreeing reads, and the
// native stop is what paints: one notification, no stop of the probe's own.
func TestHeldStopIsConfirmedByTheIdleScreenOnTmux(t *testing.T) {
	eachProbedTmux(t, func(t *testing.T, s *probedSession) {
		s.show(claudeIdleScreen)
		s.startTurn()
		s.stopHeld()
		base := time.Now()

		s.tick(base)
		if s.confirmed() {
			t.Fatal("one read of the screen confirmed the stop; Claude needs two that agree")
		}
		s.tick(base.Add(time.Second))
		pending, _ := terminalHoldPending(t, s.h, s.slot)
		if !pending.confirmed || pending.confirmedBy != protocol.StopConfirmedByClaudeScreen {
			t.Fatalf("hold after two reads = %+v; want confirmed by %s", pending, protocol.StopConfirmedByClaudeScreen)
		}
		if icon := s.icon(); icon != "bolt" {
			t.Fatalf("icon inside the quiet period = %q; want bolt", icon)
		}

		time.Sleep(terminalHoldTestDelay)
		synctest.Wait()
		if icon := s.icon(); icon != "stop" {
			t.Fatalf("icon after the confirmed hold = %q; want stop", icon)
		}
		if got := s.rec.len(); got != 1 {
			t.Fatalf("notifications = %d; want 1 (%+v)", got, s.rec.snapshot())
		}
		ev := lastStopEvent(t, s.h, s.slot)
		if ev.StopHoldOutcome != protocol.StopHoldOutcomeConfirmed || ev.StopConfirmedBy != protocol.StopConfirmedByClaudeScreen {
			t.Fatalf("released stop = %q by %q; want confirmed by the Claude screen", ev.StopHoldOutcome, ev.StopConfirmedBy)
		}
		assertNoProbeStopFact(t, s.h, s.slot)
	})
}

// A pane that cannot be captured confirms nothing: the stop stays held past
// its quiet period and is released at the deadline, as a stop nothing
// confirmed.
func TestHeldStopOfAnUnreadablePaneIsReleasedAtTheDeadlineOnTmux(t *testing.T) {
	eachProbedTmux(t, func(t *testing.T, s *probedSession) {
		s.unreadable()
		s.startTurn()
		s.stopHeld()
		base := time.Now()
		for i := range 3 {
			s.tick(base.Add(time.Duration(i) * time.Second))
		}
		if s.confirmed() {
			t.Fatal("a pane that could not be read confirmed the stop")
		}

		time.Sleep(terminalHoldTestDelay + time.Second)
		synctest.Wait()
		if icon := s.icon(); icon != "bolt" {
			t.Fatalf("icon after the quiet period alone = %q; want bolt", icon)
		}
		if got := s.rec.len(); got != 0 {
			t.Fatalf("notifications before the deadline = %d; want 0", got)
		}

		time.Sleep(terminalHoldTestTimeout)
		synctest.Wait()
		if icon := s.icon(); icon != "stop" {
			t.Fatalf("icon after the deadline = %q; want stop", icon)
		}
		if got := s.rec.len(); got != 1 {
			t.Fatalf("notifications = %d; want 1 (%+v)", got, s.rec.snapshot())
		}
		ev := lastStopEvent(t, s.h, s.slot)
		if ev.StopHoldOutcome != protocol.StopHoldOutcomeDeadline || ev.StopConfirmedBy != protocol.StopConfirmedByDeadline {
			t.Fatalf("released stop = %q by %q; want the deadline", ev.StopHoldOutcome, ev.StopConfirmedBy)
		}
	})
}

// A session that ends while its stop is held is gone before the hold could
// release it: the stop neither paints nor notifies, and the closed slot does
// not come back. On tmux the binding that named the session goes with the
// slot, so a release would notify under no session's name.
func TestHeldStopOfASessionThatEndsIsDroppedOnTmux(t *testing.T) {
	eachProbedTmux(t, func(t *testing.T, s *probedSession) {
		s.unreadable()
		s.startTurn()
		s.stopHeld()

		s.end()
		if _, held := terminalHoldPending(t, s.h, s.slot); held {
			t.Fatal("the stop of an ended session stayed held")
		}

		time.Sleep(terminalHoldTestTimeout + time.Second)
		synctest.Wait()
		if got := s.rec.len(); got != 0 {
			t.Fatalf("notifications = %d; want 0 (%+v)", got, s.rec.snapshot())
		}
		s.h.stateMu.Lock()
		_, revived := s.h.store[s.slot]
		s.h.stateMu.Unlock()
		if revived {
			t.Fatal("the held stop brought the closed slot's state back")
		}
	})
}

// A held stop that has passed its last check when the tmux session ends still
// commits after the close. The slot is unbound by then, so the update is
// refused: the closed slot's state does not come back, since nothing would
// ever drop it again, and nobody is told a gone session stopped.
func TestHeldStopCommittingAfterItsTmuxSessionEndsLeavesTheSlotClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newProbedTmuxSession(t)
		s.unreadable()
		s.startTurn()
		s.stopHeld()
		pending, _ := terminalHoldPending(t, s.h, s.slot)

		s.end()
		if resp := s.h.handleStateUpdate(pending.req); resp.OK {
			t.Fatalf("stop on the closed slot = %+v; want it refused", resp)
		}
		synctest.Wait()
		s.h.stateMu.Lock()
		_, revived := s.h.store[s.slot]
		s.h.stateMu.Unlock()
		if revived {
			t.Fatal("the late stop brought the closed slot's state back")
		}
		if got := s.rec.len(); got != 0 {
			t.Fatalf("notifications = %d; want 0 (%+v)", got, s.rec.snapshot())
		}
	})
}

// The same stop can pass applyStateUpdate's check and lose the slot before
// its reducer step retakes the lock: the session ended in between. Folding the
// event then, or recording it as bypassed, must not bring the closed slot's
// state back either.
func TestStopFoldedAfterItsTmuxSessionEndsLeavesTheSlotClosed(t *testing.T) {
	for _, bypassed := range []bool{false, true} {
		t.Run(fmt.Sprintf("bypassed=%v", bypassed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := newProbedTmuxSession(t)
				s.unreadable()
				s.startTurn()
				s.stopHeld()
				pending, _ := terminalHoldPending(t, s.h, s.slot)
				req := pending.req
				req.PreservesIcon = bypassed
				req.Type = protocol.TypeStateUpdate
				req.EventRef = &protocol.SessionEventReference{}

				before := s.h.effectiveStateForTrace(req.WindowID)
				resp, outcome := s.h.applyStateUpdate(req)
				if !resp.OK || outcome.skipReduce != bypassed {
					t.Fatalf("apply = %+v (skip %v); want it accepted", resp, outcome.skipReduce)
				}
				s.end()
				if bypassed {
					s.h.finalizeBypassedStateUpdate(req, outcome, before)
				} else {
					s.h.reduceStateUpdate(req, outcome, resp, time.Now())
				}
				synctest.Wait()
				s.h.stateMu.Lock()
				_, revived := s.h.store[s.slot]
				s.h.stateMu.Unlock()
				if revived {
					t.Fatal("the stop folded after the close brought the slot's state back")
				}
				if got := s.rec.len(); got != 0 {
					t.Fatalf("notifications = %d; want 0 (%+v)", got, s.rec.snapshot())
				}
			})
		})
	}
}
