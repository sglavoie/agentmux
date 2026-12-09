package notification

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// TestAppBackendRecordsSafeActionsLikeReplied: mute, snooze, and answer end a
// notification without a click and are recorded by name.
func TestAppBackendRecordsSafeActionsLikeReplied(t *testing.T) {
	for _, disposition := range []string{protocol.DispositionActionMute, protocol.DispositionActionSnooze, protocol.DispositionActionAnswer, protocol.DispositionActionRespond} {
		t.Run(disposition, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app := newFakeApp()
				app.respond = deliverThen(disposition)
				n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

				n.MaybeNotifyTracedTarget(runtimeNoticeTarget(1, "work"), "W:api", "stop", false, NotificationTrace{})
				synctest.Wait()

				if !log.has("focus:suppressed:" + disposition) {
					t.Fatalf("dispositions = %v; want focus:suppressed:%s", log.entries, disposition)
				}
			})
		})
	}
}

// A permission prompt is never answered from a banner. On a session that can
// be written to with nothing attached, the banner may offer to show the
// prompt and take the answer there; anywhere else it offers nothing.
func TestAppBackendOffersRespondOnlyWhereAPromptCanBeAnsweredInPlace(t *testing.T) {
	tmux := NotificationTarget{WindowID: 1 << 40, RuntimeSessionID: "rs-0123456789abcdef0123456789abcdef", Backend: BackendKindTmux}
	if got := appActions(tmux, "permission", NotificationTrace{}); !slices.Equal(got, []string{protocol.NotificationActionRespond}) {
		t.Fatalf("tmux permission actions = %v; want respond alone", got)
	}
	for name, target := range map[string]NotificationTarget{
		"tmux with no session": {WindowID: 3, Backend: BackendKindTmux},
	} {
		if got := appActions(target, "permission", NotificationTrace{}); len(got) != 0 {
			t.Errorf("%s: permission actions = %v; want none", name, got)
		}
	}
	if got := appActions(tmux, "stop", NotificationTrace{}); slices.Contains(got, protocol.NotificationActionRespond) {
		t.Fatalf("stop actions = %v; respond is for a prompt", got)
	}
}

// The app mutes a tmux session by its runtime identity.
func TestAppBackendOffersMuteForRuntimeSessions(t *testing.T) {
	want := []string{protocol.NotificationActionMute, protocol.NotificationActionSnooze}
	for name, target := range map[string]NotificationTarget{
		"a tmux session":                {WindowID: 1 << 40, Navigable: true, RuntimeSessionID: "rs-0123456789abcdef0123456789abcdef", Backend: BackendKindTmux},
		"a tmux session with no window": {Navigable: true, RuntimeSessionID: "rs-0123456789abcdef0123456789abcdef", Backend: BackendKindTmux},
	} {
		if got := appActions(target, "stop", NotificationTrace{}); !slices.Equal(got, want) {
			t.Errorf("%s: stop actions = %v; want %v", name, got, want)
		}
	}
	if got := appActions(NotificationTarget{WindowID: 1 << 40, RuntimeSessionID: "rs-0123456789abcdef0123456789abcdef", Backend: BackendKindTmux}, "stop", NotificationTrace{}); slices.Contains(got, protocol.NotificationActionMute) {
		t.Fatalf("a session nothing can show offered mute: %v", got)
	}
	tmux := NotificationTarget{WindowID: 1 << 40, Navigable: true, RuntimeSessionID: "rs-0123456789abcdef0123456789abcdef", Backend: BackendKindTmux}
	if got := appActions(tmux, "permission", NotificationTrace{}); !slices.Equal(got, []string{protocol.NotificationActionRespond}) {
		t.Fatalf("tmux permission actions = %v; want respond alone", got)
	}
}

func TestAppBackendOffersAnswerOnlyForASLQuestions(t *testing.T) {
	target := NotificationTarget{WindowID: 3, Navigable: true}
	if got := appActions(target, "elicitation", NotificationTrace{RunID: "run-1"}); !slices.Contains(got, protocol.NotificationActionAnswer) {
		t.Fatalf("ASL question actions = %v; want answer", got)
	}
	if got := appActions(target, "elicitation", NotificationTrace{}); slices.Contains(got, protocol.NotificationActionAnswer) {
		t.Fatalf("plain elicitation actions = %v; want no answer", got)
	}
	if got := appActions(NotificationTarget{WindowID: -1}, "hook_silence", NotificationTrace{}); !slices.Equal(got, []string{protocol.NotificationActionSnooze}) {
		t.Fatalf("profile-wide actions = %v; want snooze only", got)
	}
}

func TestAppBackendRetractsOnSupersede(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen("")
		n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true, Error: true}, app)

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()
		first := app.deliveries()[0].NotificationID

		n.MaybeNotify(1, "W:api", "work", "failure", false)
		synctest.Wait()

		ids, reasons := app.retractions()
		if len(ids) != 1 || ids[0] != first || reasons[0] != "superseded" {
			t.Fatalf("retractions = %v %v; want the stop notice superseded", ids, reasons)
		}
		if !log.has("focus:suppressed:retracted") {
			t.Fatalf("dispositions = %v; want the superseded notice settled as retracted", log.entries)
		}
		if len(app.deliveries()) != 2 {
			t.Fatalf("notices = %d; want the failure delivered too", len(app.deliveries()))
		}
		app.reportAll(protocol.DispositionDismissed)
		synctest.Wait()
	})
}

// Cancellation can arrive while the backend is still accepting the notice,
// before Deliver returns. It must withdraw that notice once acceptance ends,
// without showing the obsolete event through Alerter.
func TestAppBackendCancellationDuringDelivery(t *testing.T) {
	for _, beforeAcceptance := range []bool{true, false} {
		for _, reason := range []string{"superseded", "window_closed"} {
			name := fmt.Sprintf("before_acceptance=%t/%s", beforeAcceptance, reason)
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					app := newFakeApp()
					n, rec, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)
					defer func() {
						app.reportAll(protocol.DispositionDismissed)
						synctest.Wait()
					}()
					cancel := func() {
						if reason == "window_closed" {
							n.PurgeWindow(1)
						} else {
							n.CancelPending(1)
						}
					}
					if beforeAcceptance {
						app.beforeDeliver = func(AppNotice) { cancel() }
					}
					app.respond = func(_ AppNotice, report func(string)) {
						report(protocol.DispositionDelivered)
						if !beforeAcceptance {
							cancel()
						}
					}
					n.MaybeNotify(1, "W:api", "work", "stop", false)
					synctest.Wait()
					ids, reasons := app.retractions()
					if len(ids) != 1 || ids[0] != app.deliveries()[0].NotificationID || reasons[0] != reason {
						t.Fatalf("retractions = %v %v; want the notice withdrawn once as %s", ids, reasons, reason)
					}
					if rec.len() != 0 || log.has("dispatch:fallback:app_fallback") {
						t.Fatal("a cancelled notice fell back to Alerter")
					}
					if !log.has("dispatch:cancelled:retracted") {
						t.Fatalf("no cancellation recorded: %v", log.entries)
					}
				})
			})
		}
	}
}

func TestAppBackendCancellationDuringDeliveryWaitsForFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)
		defer func() {
			app.reportAll(protocol.DispositionDismissed)
			synctest.Wait()
		}()
		var pending PendingCancellation
		app.beforeDeliver = func(AppNotice) { pending = n.CancelPendingDisposition(1) }
		app.respond = deliverThen("")
		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()
		if ids, _ := app.retractions(); len(ids) != 0 {
			t.Fatalf("a cancellation retracted %v before FinishCancellation", ids)
		}
		n.FinishCancellation(pending)
		synctest.Wait()
		ids, reasons := app.retractions()
		if len(ids) != 1 || ids[0] != app.deliveries()[0].NotificationID || reasons[0] != "superseded" {
			t.Fatalf("retractions = %v %v; want the accepted notice superseded once", ids, reasons)
		}
		if !log.has("focus:suppressed:retracted") {
			t.Fatalf("no settled retraction recorded: %v", log.entries)
		}
	})
}

func TestAppBackendSuppressedEventDoesNotRetract(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen("")
		n, _, _ := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()
		n.MaybeNotify(1, "W:api", "work", "stop", false) // inside the cooldown
		synctest.Wait()

		if ids, _ := app.retractions(); len(ids) != 0 {
			t.Fatalf("a suppressed event retracted %v; the operator would be left with nothing", ids)
		}
		app.reportAll(protocol.DispositionDismissed)
		synctest.Wait()
	})
}

func TestAppBackendRetractsOnCancelPendingAndWindowClose(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel func(*Notifier)
		reason string
	}{
		{"cancel_pending", func(n *Notifier) { n.CancelPending(1) }, "superseded"},
		{"cancel_pending_disposition", func(n *Notifier) { n.FinishCancellation(n.CancelPendingDisposition(1)) }, "superseded"},
		{"purge_window", func(n *Notifier) { n.PurgeWindow(1) }, "window_closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app := newFakeApp()
				app.respond = deliverThen("")
				n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

				n.MaybeNotify(1, "W:api", "work", "stop", false)
				n.MaybeNotify(2, "W:web", "work", "stop", false)
				synctest.Wait()
				tc.cancel(n)
				synctest.Wait()

				ids, reasons := app.retractions()
				if len(ids) != 1 || reasons[0] != tc.reason {
					t.Fatalf("retractions = %v %v; want window 1's notice only, reason %s", ids, reasons, tc.reason)
				}
				if !log.has("focus:suppressed:retracted") {
					t.Fatalf("dispositions = %v", log.entries)
				}
				app.reportAll(protocol.DispositionDismissed)
				synctest.Wait()
			})
		})
	}
}

// CancelPendingDisposition only takes the notices, so a caller holding its own
// locks never reaches the companion; FinishCancellation retracts them.
func TestAppBackendCancelPendingDispositionDefersRetraction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen("")
		n, _, _ := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()
		cancellation := n.CancelPendingDisposition(1)
		synctest.Wait()
		if ids, _ := app.retractions(); len(ids) != 0 {
			t.Fatalf("CancelPendingDisposition retracted %v before FinishCancellation", ids)
		}
		n.FinishCancellation(cancellation)
		synctest.Wait()
		if ids, reasons := app.retractions(); len(ids) != 1 || reasons[0] != "superseded" {
			t.Fatalf("retractions = %v %v; want the window's notice, superseded", ids, reasons)
		}
		app.reportAll(protocol.DispositionDismissed)
		synctest.Wait()
	})
}

func TestAppBackendInteractionTimeoutRetracts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen("")
		n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()
		time.Sleep(n.dispatchTimeout)
		synctest.Wait()

		if !log.has("focus:suppressed:interaction_timeout") {
			t.Fatalf("dispositions = %v", log.entries)
		}
		if _, reasons := app.retractions(); len(reasons) != 1 || reasons[0] != "interaction_timeout" {
			t.Fatalf("retraction reasons = %v", reasons)
		}
	})
}

func TestTestAppDeliveryReportsTheApp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := newTestNotifier(&config.NotificationConfig{})
		if got := n.TestAppDelivery(context.Background()); got.Delivered || got.Reason != "app_unavailable" {
			t.Fatalf("no app: %+v", got)
		}

		app := newFakeApp()
		app.respond = deliverThen("")
		n.SetAppBackend(app)
		if got := n.TestAppDelivery(context.Background()); !got.Delivered || got.Backend != BackendApp {
			t.Fatalf("delivering app: %+v", got)
		}

		silent := newFakeApp()
		n.SetAppBackend(silent)
		if got := n.TestAppDelivery(context.Background()); got.Delivered || got.Reason != "app_unconfirmed" {
			t.Fatalf("silent app: %+v", got)
		}
		if ids, _ := silent.retractions(); len(ids) != 1 {
			t.Fatal("an unconfirmed test notice was not withdrawn")
		}
	})
}

// A notice for a runtime session names the session. It offers
// mute, which the app carries out by runtime session. It is navigable by its runtime session, which the app asks the daemon to show
// (focus_session), so the click is recorded as delegated.
func TestAppNoticeForRuntimeSessionCarriesRuntimeTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen(protocol.DispositionClicked)
		n, rec, log := newAppTestNotifier(t, &config.NotificationConfig{Permission: true}, app)
		var shown []string
		n.SetSessionFocus(func(id string) error { shown = append(shown, id); return nil })

		const slot = 1<<40 + 3
		n.MaybeNotifyTracedTarget(NotificationTarget{
			WindowID: slot, Account: "work", Navigable: true, RuntimeSessionID: "rs-0123456789abcdef0123456789abcdef", Backend: "tmux",
		}, "W:api", "elicitation", false, NotificationTrace{RunID: "run-1"})
		synctest.Wait()

		notices := app.deliveries()
		if len(notices) != 1 || rec.len() != 0 {
			t.Fatalf("app notices = %d, alerter dispatches = %d; want 1 and 0", len(notices), rec.len())
		}
		got := notices[0]
		if got.WindowID != 0 || !got.Navigable ||
			got.RuntimeSessionID != "rs-0123456789abcdef0123456789abcdef" || got.Backend != "tmux" || got.RunID != "run-1" {
			t.Fatalf("notice = %+v", got)
		}
		if !slices.Equal(got.Actions, []string{protocol.NotificationActionMute, protocol.NotificationActionSnooze, protocol.NotificationActionAnswer}) {
			t.Fatalf("actions = %v; want mute by runtime session, snooze, and answer", got.Actions)
		}
		if !log.has("focus:suppressed:focus_delegated") || len(shown) != 0 {
			t.Fatalf("click on the app notice: log %v, shown %v; want it left to the app", log.entries, shown)
		}
	})
}
