// This file is the root's action feedback: the toast queue that reports what
// an action is doing and what became of it, and the close recovery those reports
// offer.
//
// What a toast says is tied to an operation's outcome rather than to its
// dispatch. A key used to push "closed api" and a recovery entry the moment the
// close command was handed to Bubble Tea, before a terminal command ran —
// so a close that failed, and a close nobody could confirm, both read as done,
// and both left an undo that would have launched a second copy of a session that
// was still running. Every lifecycle action here now says what it is doing while
// it is in flight and what happened when it reports back, on one addressable
// toast channel per dispatch.
//
// The recovery stack itself lives in tui/sessionactions, not here: the overview
// is the second surface that will offer it, and a stack held in this model's own
// fields could not be handed over.

package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/tui/layout"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// toastSeverity classifies a toast for styling and ordering.
type toastSeverity int

const (
	toastInfo toastSeverity = iota
	toastSuccess
	toastWarning
	toastError
)

// maxToasts caps the number of transient status messages retained. Older
// toasts are dropped when a push would exceed this — newest-on-top means the
// sticky status bar always sees the most recent active action first.
const maxToasts = 3

// defaultToastTTL is the lifetime of a success or informational toast.
const defaultToastTTL = 4 * time.Second

// progressToastTTL is the threshold for explaining that an operation is
// still waiting. It never turns a missing result into success or failure.
const progressToastTTL = 10 * time.Second

// toastTickInterval drives the TTL sweeper. Coarse enough to avoid waking
// the runloop too often, fine enough that visible expiry is snappy.
const toastTickInterval = 250 * time.Millisecond

// Toast is an operation notice shown through the status bar and feedback panel.
type Toast struct {
	NoticeID uint64
	Occurred time.Time
	Target   sessionactions.Target
	Severity toastSeverity
	Text     string
	Expires  time.Time
	// id ties a toast to a logical channel (e.g., a launch batch) so a
	// follow-up push can replace the existing toast instead of stacking
	// alongside it. Zero means "not addressable" — the toast is purely
	// uncorrelated.
	id int
	// Persistent notices survive until dismissed or replaced by their outcome.
	Persistent bool
	// Pending turns its deadline into a delayed-operation notice, never success.
	Pending     bool
	Unconfirmed bool
}

// toastTickMsg fires while a toast has a deadline. Persistent notices alone
// do not wake the event loop.
type toastTickMsg struct{}

// launchProgressMsg reports the result of a single picker-launched
// session. The picker dispatches one of these per selected session via
// tea.Batch so the toast subsystem can show 1/N, 2/N progress.
type launchProgressMsg struct {
	batchID int
	total   int
	title   string
	err     error
}

// toastTickCmd schedules the next toast TTL sweep.
func toastTickCmd() tea.Cmd {
	return tea.Tick(toastTickInterval, func(time.Time) tea.Msg {
		return toastTickMsg{}
	})
}

// prepareToast chooses persistence by severity while keeping close recovery
// on its independent deadline.
//
// An error or warning with no deadline of its own is retained until dismissed
// or replaced: an unresolved failure is what the operator most needs to see. A
// caller that sets an explicit Expires has decided the notice is momentary (a
// "terminal too small" refusal, say), and that decision is honoured rather than
// overruled into a notice nothing ever clears.
func (m *Model) prepareToast(t Toast) Toast {
	if t.NoticeID == 0 {
		m.nextNoticeID++
		t.NoticeID = m.nextNoticeID
	}
	if t.Occurred.IsZero() {
		t.Occurred = modelNow(*m)
	}
	if t.id != undoCloseToastID && t.Expires.IsZero() && (t.Severity == toastError || t.Severity == toastWarning) {
		t.Persistent = true
	}
	if t.Persistent && !t.Pending {
		t.Expires = time.Time{}
	} else if t.Expires.IsZero() {
		t.Expires = modelNow(*m).Add(defaultToastTTL)
	}
	return t
}

func (m *Model) armToastTick() tea.Cmd {
	if m.toastTicking {
		return nil
	}
	for _, t := range m.toasts {
		if !t.Expires.IsZero() {
			m.toastTicking = true
			return toastTickCmd()
		}
	}
	return nil
}

func (m *Model) pushToast(t Toast) tea.Cmd {
	t = m.prepareToast(t)
	// Only transient successes/information are capped. Dropping an unresolved
	// failure when another action finishes would hide precisely what we retain.
	kept := []Toast{t}
	transient := 0
	if !t.Persistent && !t.Pending {
		transient++
	}
	for _, old := range m.toasts {
		if !old.Persistent && !old.Pending {
			transient++
			if transient > maxToasts {
				continue
			}
		}
		kept = append(kept, old)
	}
	m.toasts = kept
	return m.armToastTick()
}

// An outcome replaces only the operation that produced it, including a delayed
// notice. Unrelated successful actions cannot clear a retained failure.
func (m *Model) replaceToastByID(id int, t Toast) tea.Cmd {
	t.id = id
	if id != 0 {
		for _, previous := range m.toasts {
			if previous.id == id {
				t.NoticeID = previous.NoticeID
				if t.Occurred.IsZero() {
					t.Occurred = previous.Occurred
				}
				if !t.Target.HasSession {
					t.Target = previous.Target
				}
				break
			}
		}
		m.clearToastByID(id)
	}
	return m.pushToast(t)
}

func (m *Model) clearToastByID(id int) {
	if id == 0 || len(m.toasts) == 0 {
		return
	}
	kept := make([]Toast, 0, len(m.toasts))
	for _, t := range m.toasts {
		if t.id != id {
			kept = append(kept, t)
		}
	}
	m.toasts = kept
}

// sweepToasts expires transient notices and turns overdue operations into
// retained notices. The ticker stops when no deadline remains.
//
// Both this and clearToastByID filter into a fresh array rather than compacting
// with `m.toasts[:0]`. The model is copied by value on every update, so a
// compaction writes through every copy that shares the backing array — the
// stale one a pending command still holds included, which would see a toast it
// never dropped replaced by a later one.
func (m *Model) sweepToasts() tea.Cmd {
	m.toastTicking = false
	now := modelNow(*m)
	kept := make([]Toast, 0, len(m.toasts))
	for _, t := range m.toasts {
		if t.Expires.IsZero() || now.Before(t.Expires) {
			kept = append(kept, t)
		} else if t.Pending {
			t.Text = "Still waiting: " + t.Text
			t.Persistent = true
			t.Expires = time.Time{}
			kept = append(kept, t)
		}
	}
	m.toasts = kept
	return m.armToastTick()
}

// copyExcerptWidth bounds the copied text echoed back in the success toast.
const copyExcerptWidth = 48

// copyExcerpt is the first non-blank line of a copy, trimmed to a toast-sized
// width and marked when anything was left out.
func copyExcerpt(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	first := strings.TrimSpace(lines[0])
	if len(lines) > 1 {
		first += " …"
	}
	return layout.Truncate(first, copyExcerptWidth, "…")
}
