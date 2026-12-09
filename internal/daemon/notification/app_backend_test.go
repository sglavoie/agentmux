package notification

// The companion app backend, seen from the notifier: every gate still runs
// before it is chosen, a missing or failed delivery falls back to Alerter, a
// click focuses through the same path an Alerter click does, the app's safe
// actions are recorded the way replied is, and a newer event retracts a notice
// the operator no longer needs.

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// fakeApp is an AppBackend whose reports the test scripts. respond, when set,
// runs inside Deliver and may report on the notice immediately.
type fakeApp struct {
	mu            sync.Mutex
	ready         bool
	notices       []AppNotice
	retracted     []string
	reasons       []string
	open          map[string]chan AppInteraction
	respond       func(notice AppNotice, report func(string))
	beforeDeliver func(AppNotice)
}

func newFakeApp() *fakeApp {
	return &fakeApp{ready: true, open: make(map[string]chan AppInteraction)}
}

func (a *fakeApp) Ready() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready
}

func (a *fakeApp) Deliver(_ context.Context, notice AppNotice) (<-chan AppInteraction, error) {
	if a.beforeDeliver != nil {
		a.beforeDeliver(notice)
	}
	a.mu.Lock()
	ch := make(chan AppInteraction, 2)
	a.notices = append(a.notices, notice)
	a.open[notice.NotificationID] = ch
	respond := a.respond
	a.mu.Unlock()
	if respond != nil {
		respond(notice, func(disposition string) { a.report(notice.NotificationID, disposition) })
	}
	return ch, nil
}

// report delivers one disposition for id; a terminal one settles it.
func (a *fakeApp) report(id, disposition string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch, ok := a.open[id]
	if !ok {
		return
	}
	ch <- AppInteraction{Disposition: disposition}
	if disposition != protocol.DispositionDelivered {
		delete(a.open, id)
	}
}

func (a *fakeApp) Retract(id, reason string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.retracted = append(a.retracted, id)
	a.reasons = append(a.reasons, reason)
	if ch, ok := a.open[id]; ok {
		delete(a.open, id)
		ch <- AppInteraction{Disposition: AppRetracted}
	}
}

func (a *fakeApp) deliveries() []AppNotice {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.notices)
}

func (a *fakeApp) retractions() ([]string, []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.retracted), slices.Clone(a.reasons)
}

// reportAll reports disposition for every open notice.
func (a *fakeApp) reportAll(disposition string) {
	a.mu.Lock()
	ids := make([]string, 0, len(a.open))
	for id := range a.open {
		ids = append(ids, id)
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.report(id, disposition)
	}
}

func deliverThen(terminal string) func(AppNotice, func(string)) {
	return func(_ AppNotice, report func(string)) {
		report(protocol.DispositionDelivered)
		if terminal != "" {
			report(terminal)
		}
	}
}

// backendLog records dispositions with the backend that produced them.
type backendLog struct {
	dispositionLog
	backends map[string]string
}

func (l *backendLog) observe(d NotificationDisposition) {
	l.dispositionLog.observe(d)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.backends == nil {
		l.backends = make(map[string]string)
	}
	l.backends[d.Stage+":"+d.Outcome+":"+d.Reason] = d.Backend
}

func (l *backendLog) backend(entry string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.backends[entry]
}

func runtimeNoticeTarget(windowID int, account string) NotificationTarget {
	return NotificationTarget{WindowID: windowID, Account: account, Navigable: true, RuntimeSessionID: "rs-0123456789abcdef0123456789abcdef", Backend: BackendKindTmux}
}

func newAppTestNotifier(t *testing.T, cfg *config.NotificationConfig, app *fakeApp) (*Notifier, *callRecorder, *backendLog) {
	t.Helper()
	n, rec := newTestNotifier(cfg)
	n.SetAppBackend(app)
	log := &backendLog{}
	n.SetObserver(log.observe)
	return n, rec, log
}

func TestAppBackendClickDelegatesRuntimeFocus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen(protocol.DispositionClicked)
		n, rec, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

		n.MaybeNotifyTracedTarget(runtimeNoticeTarget(42, "work"), "W:api", "stop", false, NotificationTrace{SessionID: "s-1"})
		synctest.Wait()

		if rec.len() != 0 {
			t.Fatalf("alerter dispatched %d times although the app delivered", rec.len())
		}
		notices := app.deliveries()
		if len(notices) != 1 {
			t.Fatalf("app notices = %d, want 1", len(notices))
		}
		got := notices[0]
		if got.NotificationID == "" || got.WindowID != 0 || !got.Navigable || got.Title != "W:api" || got.Subtitle != "Session stopped" || got.Action != "stop" || got.SessionID != "s-1" {
			t.Fatalf("notice = %+v", got)
		}
		if !slices.Equal(got.Actions, []string{protocol.NotificationActionMute, protocol.NotificationActionSnooze}) {
			t.Fatalf("actions = %v", got.Actions)
		}
		if !log.has("dispatch:sent:send_success") || log.backend("dispatch:sent:send_success") != BackendApp {
			t.Fatalf("no app send_success disposition: %v", log.entries)
		}
		if !log.has("focus:suppressed:focus_delegated") {
			t.Fatalf("click was not delegated to the app: %v", log.entries)
		}
		if log.has("dispatch:fallback:app_fallback") {
			t.Fatal("a delivered notice recorded app_fallback")
		}
	})
}

func TestAppBackendMissingAckFallsBackToAlerter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp() // never reports anything
		n, rec, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()
		if rec.len() != 0 {
			t.Fatal("alerter ran before the delivered window elapsed")
		}
		time.Sleep(appDeliveredTimeout)
		synctest.Wait()

		if rec.len() != 1 {
			t.Fatalf("alerter dispatches = %d, want 1 after the missing ack", rec.len())
		}
		if !log.has("dispatch:fallback:app_fallback") {
			t.Fatalf("no app_fallback disposition: %v", log.entries)
		}
		if log.backend("dispatch:sent:send_success") != BackendAlerter {
			t.Fatalf("send_success backend = %q, want alerter", log.backend("dispatch:sent:send_success"))
		}
		ids, reasons := app.retractions()
		if len(ids) != 1 || ids[0] != app.deliveries()[0].NotificationID || reasons[0] != "unconfirmed" {
			t.Fatalf("retractions = %v %v; the unconfirmed notice must be withdrawn", ids, reasons)
		}
	})
}

func TestAppBackendFailedDeliveryFallsBackToAlerter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = func(_ AppNotice, report func(string)) { report(protocol.DispositionFailed) }
		n, rec, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()

		if rec.len() != 1 || !log.has("dispatch:fallback:app_fallback") {
			t.Fatalf("alerter dispatches = %d, dispositions = %v; want a fallback", rec.len(), log.entries)
		}
	})
}

func TestAppBackendNotReadyUsesAlerter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.ready = false
		n, rec, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()

		if len(app.deliveries()) != 0 || rec.len() != 1 {
			t.Fatalf("app notices = %d, alerter dispatches = %d; want alerter only", len(app.deliveries()), rec.len())
		}
		if log.has("dispatch:fallback:app_fallback") {
			t.Fatal("an app that was never ready recorded app_fallback")
		}
	})
}

func TestAppBackendAvailableWithoutAlerter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen(protocol.DispositionDismissed)
		n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)
		n.dispatch = nil

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()

		if log.has("decision:suppressed:backend_unavailable") || log.has("dispatch:suppressed:backend_unavailable") {
			t.Fatalf("backend_unavailable with a ready app: %v", log.entries)
		}
		if !log.has("focus:suppressed:dismissed") {
			t.Fatalf("dismissal not recorded: %v", log.entries)
		}
	})
}

func TestAppBackendFallbackWithoutAlerterIsBackendUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = func(_ AppNotice, report func(string)) { report(protocol.DispositionFailed) }
		n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Stop: true}, app)
		n.dispatch = nil

		n.MaybeNotify(1, "W:api", "work", "stop", false)
		synctest.Wait()

		if !log.has("dispatch:fallback:app_fallback") || !log.has("dispatch:suppressed:backend_unavailable") {
			t.Fatalf("dispositions = %v; want app_fallback then backend_unavailable", log.entries)
		}
	})
}

// TestAppBackendEveryGateStillSuppresses: no gate is bypassed because a
// companion would deliver; the app never sees a suppressed notification.
func TestAppBackendEveryGateStillSuppresses(t *testing.T) {
	quietNow := time.Date(2026, 10, 2, 23, 0, 0, 0, time.Local)
	cases := []struct {
		name   string
		cfg    config.NotificationConfig
		action string
		pipe   bool
		setup  func(*Notifier)
		want   string
	}{
		{name: "pipe_mode", cfg: config.NotificationConfig{Stop: true}, action: "stop", pipe: true, want: "pipe_mode"},
		{name: "muted", cfg: config.NotificationConfig{Stop: true}, action: "stop", setup: func(n *Notifier) { n.SetIsMuted(func(int) bool { return true }) }, want: "muted"},
		{name: "unsupported_action", cfg: config.NotificationConfig{Stop: true}, action: "active", want: "unsupported_action"},
		{name: "config_disabled", cfg: config.NotificationConfig{Stop: false, Error: true}, action: "stop", want: "config_disabled"},
		{name: "quiet_hours", cfg: config.NotificationConfig{Stop: true, QuietHours: "22:00-08:00"}, action: "stop", setup: func(n *Notifier) { n.now = func() time.Time { return quietNow } }, want: "quiet_hours"},
		{name: "snoozed", cfg: config.NotificationConfig{Stop: true}, action: "stop", setup: func(n *Notifier) {
			if _, err := n.SetSnooze(protocol.SnoozeModeIndefinite, time.Time{}); err != nil {
				panic(err)
			}
		}, want: "snoozed"},
		{name: "cooldown", cfg: config.NotificationConfig{Stop: true}, action: "stop", setup: func(n *Notifier) { n.MarkNotified(1, "stop", n.now()) }, want: "cooldown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app := newFakeApp()
				app.respond = deliverThen(protocol.DispositionDismissed)
				cfg := tc.cfg
				n, rec, log := newAppTestNotifier(t, &cfg, app)
				if tc.setup != nil {
					tc.setup(n)
				}
				target := runtimeNoticeTarget(1, "work")
				n.MaybeNotifyTracedTarget(target, "W:api", tc.action, tc.pipe, NotificationTrace{})
				synctest.Wait()

				if len(app.deliveries()) != 0 || rec.len() != 0 {
					t.Fatalf("app notices = %d, alerter = %d; want both suppressed", len(app.deliveries()), rec.len())
				}
				if !log.has("decision:suppressed:" + tc.want) {
					t.Fatalf("dispositions = %v; want decision:suppressed:%s", log.entries, tc.want)
				}
			})
		})
	}
}

func TestAppBackendDebouncedPermissionStillDebounces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newFakeApp()
		app.respond = deliverThen(protocol.DispositionDismissed)
		n, _, log := newAppTestNotifier(t, &config.NotificationConfig{Permission: true, PermissionDebounceMs: 200}, app)

		n.MaybeNotify(1, "W:api", "work", "permission", false)
		n.CancelPending(1)
		time.Sleep(time.Second)
		synctest.Wait()
		if len(app.deliveries()) != 0 {
			t.Fatal("a cancelled debouncing permission reached the app")
		}

		n.MaybeNotify(1, "W:api", "work", "permission", false)
		time.Sleep(time.Second)
		synctest.Wait()
		notices := app.deliveries()
		if len(notices) != 1 || len(notices[0].Actions) != 0 {
			t.Fatalf("notices = %+v; want one permission notice offering no actions", notices)
		}
		if !log.has("focus:suppressed:dismissed") {
			t.Fatalf("dispositions = %v", log.entries)
		}
	})
}
