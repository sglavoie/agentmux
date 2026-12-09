package tui

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sglavoie/agentmux/tui/cmdtest"
	"github.com/sglavoie/agentmux/tui/dashboard"
)

// TestARetiredTickChainNeverSchedulesAgain is the duplicate-polling guard. Two
// chains beating on one pane double its read rate with no path back to one, and
// the way to get two is to show a pane twice inside one refresh interval — which
// a hide/show, a launcher round trip, and a resize that re-fits all do.
func TestARetiredTickChainNeverSchedulesAgain(t *testing.T) {
	t.Parallel()

	m := previewReadModel(t)
	if m.previewPollSeq != 0 {
		t.Fatalf("setup: the model already owns chain %d", m.previewPollSeq)
	}
	if first := m.startPreviewPoll(); first == nil {
		t.Fatal("a shown pane opened no chain")
	}
	retired := m.previewPollSeq

	if second := m.startPreviewPoll(); second == nil {
		t.Fatal("reopening the chain produced no tick")
	}
	if m.previewPollSeq == retired {
		t.Fatal("the second chain reused the first chain's identity")
	}

	updated, follow := m.Update(previewTickMsg{pollSeq: retired})
	m = updated.(Model)
	if follow != nil {
		t.Error("a tick from the retired chain scheduled a successor, so the pane now polls twice per interval")
	}
	if m.previewReadInFlight {
		t.Error("a tick from the retired chain also read")
	}

	// The live chain does beat on, and one beat is one read plus one successor.
	updated, follow = m.Update(previewTickMsg{pollSeq: m.previewPollSeq})
	m = updated.(Model)
	if follow == nil {
		t.Fatal("the live chain stopped scheduling")
	}
	if cmdtest.IsTimer(follow) {
		t.Error("the live chain scheduled its successor but dispatched no read")
	}
	if !m.previewReadInFlight {
		t.Error("the live chain's beat read nothing")
	}

	// An unstamped tick belongs to no chain and is refused even against the zero
	// counter a model that has never shown a pane holds.
	fresh := listViewModel(dashboard.ViewUrgency)
	updated, follow = fresh.Update(previewTickMsg{})
	if follow != nil {
		t.Error("an unstamped tick opened a polling chain")
	}
	if updated.(Model).previewReadInFlight {
		t.Error("an unstamped tick read the pane")
	}
}

// TestATickCoalescesWithTheReadAlreadyOut is the starvation the tick used to
// cause on its own: a read slower than the refresh interval met a tick that read
// again regardless, so the pane ran several subprocesses at once and each was
// superseded before it landed.
func TestATickCoalescesWithTheReadAlreadyOut(t *testing.T) {
	t.Parallel()

	m := previewReadModel(t)
	m = selectLine(t, m, "session:web")
	read := m.refreshPreviewForCursor()
	if read == nil {
		t.Fatal("setup: the move dispatched no read")
	}
	m.previewPollSeq = 7

	for beat := 0; beat < 3; beat++ {
		updated, follow := m.Update(previewTickMsg{pollSeq: 7})
		m = updated.(Model)
		if follow == nil {
			t.Fatalf("beat %d stopped the chain", beat)
		}
		// The one command handed back is the next tick: the read coalesced
		// rather than stacking behind the one still out.
		if !cmdtest.IsTimer(follow) {
			t.Fatalf("beat %d dispatched a read while one was in flight", beat)
		}
	}
	if !m.previewReadPending {
		t.Error("three beats against an outstanding read left nothing owed")
	}
	settlePreviewRead(t, &m, read)
	if m.previewReadInFlight || m.previewReadPending {
		t.Errorf("the coalesced beats cost more than one catch-up (in flight %v, pending %v)",
			m.previewReadInFlight, m.previewReadPending)
	}
}

// TestThePaneRetainsOnlyTwoSnapshots pins the retention rule: what was last
// fetched, and — while the operator has scrolled back — the copy they are
// reading. Nothing accumulates, so a session that has printed for an hour costs
// the same two captures as one that just started.
func TestThePaneRetainsOnlyTwoSnapshots(t *testing.T) {
	t.Parallel()

	m := previewReadModel(t)
	m = selectLine(t, m, "session:web")
	settlePreviewRead(t, &m, m.refreshPreviewForCursor())

	deliver := func(text string) {
		updated, _ := m.Update(previewContentMsg{
			targetSeq: m.previewTargetSeq, requestSeq: m.previewRequestSeq,
			windowID: m.previewWindowID, text: text,
		})
		m = updated.(Model)
	}

	deliver(strings.Repeat("old\n", 40))
	m.inspectorViewport = m.inspectorViewport.ScrollUp(dashboard.SplitOutput(m.previewText), 4, 2)
	if !m.inspectorViewport.Paused() {
		t.Fatal("setup: scrolling back held no snapshot")
	}

	for i := 0; i < 5; i++ {
		deliver(strings.Repeat("new\n", 40))
	}
	if !strings.Contains(m.previewText, "new") || strings.Contains(m.previewText, "old") {
		t.Errorf("the model is not holding the latest snapshot alone: %q", firstPreviewLine(m.previewText))
	}
	window := strings.Join(m.inspectorViewport.Window(dashboard.SplitOutput(m.previewText), 4), "\n")
	if !strings.Contains(window, "old") {
		t.Errorf("five refreshes under a held pane lost the snapshot being read: %q", window)
	}
}

func firstPreviewLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// TestConcurrentPreviewReadsAreRaceFree drives the read seam the way the program
// loop does — commands on their own goroutines against a pane reader that is slow
// and sometimes fails, with replies applied one at a time.
//
// The bound is measured from inside the reader rather than counted from outside
// it, because "one read at a time" is about overlap and not about totals: a
// steady stream of moves is allowed to cost many reads over a run and is never
// allowed to have two of them in the terminal at once.
func TestConcurrentPreviewReadsAreRaceFree(t *testing.T) {
	t.Parallel()

	var reads, concurrent, overlaps atomic.Int64
	m := previewReadModel(t)
	m.backgroundCommands.scrollback = func(int) (string, error) {
		if concurrent.Add(1) > 1 {
			overlaps.Add(1)
		}
		defer concurrent.Add(-1)
		time.Sleep(time.Millisecond)
		if reads.Add(1)%3 == 0 {
			return "", errors.New("tmux server is not responding")
		}
		return strings.Repeat("scrollback\n", 20), nil
	}

	m.previewPollSeq = 1

	replies := make(chan tea.Msg, 128)
	var wg sync.WaitGroup
	run := func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			replies <- cmd()
		}()
	}

	lines := []string{"session:web", "session:cli", "session:lib", "session:etl", "session:api"}
	const rounds = 12
	for round := 0; round < rounds; round++ {
		m = selectLine(t, m, lines[round%len(lines)])
		run(m.refreshPreviewForCursor())
		// The beat the chain would deliver, without the timer that carries it.
		run(m.requestPreviewRead())
		for drained := true; drained; {
			select {
			case msg := <-replies:
				updated, catchUp := m.Update(msg)
				m = updated.(Model)
				run(catchUp)
			default:
				drained = false
			}
		}
	}

	wg.Wait()
	close(replies)
	for msg := range replies {
		updated, catchUp := m.Update(msg)
		m = updated.(Model)
		settlePreviewRead(t, &m, catchUp)
	}
	if m.previewReadPending && !m.previewReadInFlight {
		t.Error("the run ended owing a catch-up nothing will start")
	}
	if n := reads.Load(); n == 0 {
		t.Fatal("the pane reader was never called")
	}
	if n := overlaps.Load(); n != 0 {
		t.Errorf("%d read(s) found another already in the terminal; the pane is meant to hold one at a time", n)
	}
}

// TestASlowReadNeverBlocksTheUpdateLoop is the responsiveness half. The read is
// a command, so the loop that handles keys never waits on it: with a read parked
// mid-flight the dashboard still navigates, filters, and renders, and the pane
// keeps showing what it last had.
func TestASlowReadNeverBlocksTheUpdateLoop(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	m := previewReadModel(t)
	m.backgroundCommands.scrollback = func(int) (string, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return "released", nil
	}

	m.previewPollSeq = 1
	m = selectLine(t, m, "session:web")
	read := m.refreshPreviewForCursor()
	if read == nil {
		t.Fatal("setup: the move dispatched no read")
	}
	parked := m.previewReadActiveSeq
	done := make(chan tea.Msg, 1)
	go func() { done <- read() }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("pane read did not start")
	}

	// The read is parked inside the pane reader. Every one of these is handled
	// on the update loop and must return without waiting for it.
	settled := make(chan Model, 1)
	go func() {
		local := m
		for _, key := range []string{"j", "k", "g", "G"} {
			updated, _ := local.Update(keyPress(key))
			local = updated.(Model)
		}
		updated, _ := local.Update(previewTickMsg{pollSeq: 1})
		local = updated.(Model)
		_ = local.render()
		settled <- local
	}()

	select {
	case m = <-settled:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the update loop blocked on a preview read that had not answered")
	}

	close(release)
	select {
	case msg := <-done:
		updated, _ := m.Update(msg)
		// The slot the parked read held is released. A catch-up may take it
		// again in the same step — the moves above coalesced into one — so the
		// question is whether this read is still the one being waited on.
		after := updated.(Model)
		if after.previewReadInFlight && after.previewReadActiveSeq == parked {
			t.Error("the released read did not settle")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the released read never answered")
	}
}
