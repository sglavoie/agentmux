package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/rendering"
	"github.com/sglavoie/agentmux/internal/gitstate"
	"github.com/sglavoie/agentmux/internal/tmux"
)

func msOf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func percentile(durations []time.Duration, p float64) time.Duration {
	sorted := append([]time.Duration(nil), durations...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	if len(sorted) == 0 {
		return 0
	}
	index := int(float64(len(sorted))*p+0.999999) - 1
	return sorted[min(max(index, 0), len(sorted)-1)]
}

// processCPU reads a process's accumulated CPU time and resident size.
func processCPU(t *testing.T, pid int) (time.Duration, float64) {
	t.Helper()
	out, err := exec.Command("ps", "-o", "cputime=,rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		t.Fatalf("ps %d: %v", pid, err)
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		t.Fatalf("ps %d printed %q", pid, out)
	}
	// [[dd-]hh:]mm:ss.cc
	var total time.Duration
	clock := fields[0]
	if days, rest, ok := strings.Cut(clock, "-"); ok {
		d, _ := strconv.Atoi(days)
		total += time.Duration(d) * 24 * time.Hour
		clock = rest
	}
	parts := strings.Split(clock, ":")
	units := []time.Duration{time.Second, time.Minute, time.Hour}
	for i := range parts {
		value, err := strconv.ParseFloat(parts[len(parts)-1-i], 64)
		if err != nil || i >= len(units) {
			t.Fatalf("ps %d cputime %q", pid, fields[0])
		}
		total += time.Duration(value * float64(units[i]))
	}
	rss, _ := strconv.ParseFloat(fields[1], 64)
	return total, rss / 1024
}

func childCPU() time.Duration {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_CHILDREN, &usage); err != nil {
		return 0
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

// measureFleet launches sessions stand-in agents and times the daemon's
// periodic work over them.
func measureFleet(t *testing.T, sessions int, workload string) fleetMeasurement {
	t.Helper()
	w := newRuntimeFaultWorld(t)
	if workload == "output" {
		// Every launch runs `$SHELL -lic <harness command>`; this shell is the
		// agent, and it never stops printing.
		shell := filepath.Join(t.TempDir(), "printing-agent")
		line := strings.Repeat("agent output ", 6)
		if err := os.WriteFile(shell, []byte("#!/bin/sh\nexec yes '"+line+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SHELL", shell)
	}
	h, _ := w.startDaemon(time.Now())
	h.SetScreenObserver(w.tmux.Backend)
	// As Run installs it: a session's profile and directory are its pane's.
	h.SetRuntimeSessionLabeler(TmuxRuntimeSessionLabel)
	// And each session's rendered status goes to its pane.
	h.SetRuntimeStatusWriter(NewTmuxRuntimeStatusWriter())
	m := fleetMeasurement{Sessions: sessions, Workload: workload, ClientLimit: tmux.MaxClientCommands}
	if out, err := exec.Command(w.tmux.Server.Binary(), "-V").Output(); err == nil {
		m.Tmux = strings.TrimSpace(string(out))
	}

	launching := time.Now()
	agents := make([]faultAgent, sessions)
	for i := range agents {
		agents[i] = w.launch(fmt.Sprintf("fleet-%02d", i))
	}
	m.LaunchMs = msOf(time.Since(launching))

	survey := w.survey()
	serverPID, err := strconv.Atoi(strings.SplitN(survey.Instance.Generation, "-", 2)[0])
	if err != nil {
		t.Fatalf("server generation %q names no PID", survey.Instance.Generation)
	}
	// Two passes and one sweep outside the window: the first of each pays for
	// what is paid once, which for a pass is reading each session's label
	// off its pane. It is dated an interval on so that it reconciles however
	// little time the launches took, and so adopts and labels the fleet. The
	// second has the titles the first one's reconciliation could not yet
	// attach to a label, and writes every session's status, once.
	now := time.Now().Add(runtimeReconcileInterval)
	h.maintainRuntimeSessions(now)
	now = now.Add(runtimeReconcileInterval)
	h.maintainRuntimeSessions(now)
	for _, agent := range agents {
		if _, err := h.screenTextCacheFor().Observe(agent.launched.Pane); err != nil {
			t.Fatalf("warm-up read: %v", err)
		}
	}
	if workload == "output" {
		// Let every pane fill its screen and start scrolling.
		time.Sleep(time.Second)
	}

	windowStart := time.Now()
	serverCPUBefore, _ := processCPU(t, serverPID)
	clientCPUBefore := childCPU()
	before := tmux.Stats()

	passes := make([]time.Duration, fleetPasses)
	for i := range passes {
		now = now.Add(runtimeReconcileInterval)
		started := time.Now()
		h.maintainRuntimeSessions(now)
		passes[i] = time.Since(started)
	}
	afterPasses := tmux.Stats()
	m.ClientsPerPass = float64(afterPasses.Commands-before.Commands) / fleetPasses

	var reads, sweeps, rounds []time.Duration
	for sweep := 0; sweep < fleetSweeps; sweep++ {
		// As the probe loop reads: one cache for the tick, one goroutine.
		screens := h.screenTextCacheFor()
		sweepStarted := time.Now()
		for _, agent := range agents {
			started := time.Now()
			screen, err := screens.Observe(agent.launched.Pane)
			reads = append(reads, time.Since(started))
			if err != nil {
				t.Fatalf("read of %s: %v", agent.id, err)
			}
			if workload == "output" && !strings.Contains(screen.Text, "agent output") {
				t.Fatalf("read of %s shows no output: %q", agent.id, screen.Text)
			}
		}
		sweeps = append(sweeps, time.Since(sweepStarted))

		// As an overview reads: every pane asked for at once.
		roundStarted := time.Now()
		var wg sync.WaitGroup
		failed := make(chan error, len(agents))
		for _, agent := range agents {
			wg.Add(1)
			go func(pane backend.Ref) {
				defer wg.Done()
				if _, err := w.tmux.Backend.Observe(pane); err != nil {
					failed <- err
				}
			}(agent.launched.Pane)
		}
		wg.Wait()
		close(failed)
		for err := range failed {
			t.Fatalf("concurrent read: %v", err)
		}
		rounds = append(rounds, time.Since(roundStarted))
	}

	window := time.Since(windowStart)
	serverCPUAfter, rss := processCPU(t, serverPID)
	after := tmux.Stats()

	m.PassP50Ms, m.PassP95Ms, m.PassMaxMs = msOf(percentile(passes, 0.5)), msOf(percentile(passes, 0.95)), msOf(percentile(passes, 1))
	m.ReadP50Ms, m.ReadP95Ms, m.ReadMaxMs = msOf(percentile(reads, 0.5)), msOf(percentile(reads, 0.95)), msOf(percentile(reads, 1))
	m.SweepP95Ms = msOf(percentile(sweeps, 0.95))
	m.RoundP95Ms = msOf(percentile(rounds, 0.95))
	m.TickP95Ms = m.PassP95Ms + m.SweepP95Ms
	m.MaxClientsAtOnce = after.MaxInFlight
	m.ClientTimeouts = after.Timeouts - before.Timeouts
	m.WindowMs = msOf(window)
	m.ServerCPUPercent = 100 * float64(serverCPUAfter-serverCPUBefore) / float64(window)
	m.ServerRSSMiB = rss
	m.ClientCPUMs = msOf(childCPU() - clientCPUBefore)

	measureFleetWatchdog(t, h, agents, &m)

	health := runtimeHealthOf(t, h)
	if health.Sessions.Live != sessions || health.Reconcile.Failures != 0 || health.Capture.Failures != 0 {
		t.Errorf("health after the window: sessions = %+v reconcile = %+v capture = %+v", health.Sessions, health.Reconcile, health.Capture)
	}
	for _, agent := range agents {
		w.requireSameAgent(agent, "the measured window")
	}
	return m
}

// measureFleetWatchdog times the watchdog over the fleet's slots, in a daemon
// that has no terminal snapshot: every session is made active, so each tick
// advances a slot's and a fact's idle time for all of them, its profile is
// judged for silence, and its directory is a repository the Git round reads.
// It runs after the measured window, whose client CPU is tmux's alone.
func measureFleetWatchdog(t *testing.T, h *Handler, agents []faultAgent, m *fleetMeasurement) {
	t.Helper()
	h.SetStaleThresholds(map[string]time.Duration{"active": time.Hour, "subagent": time.Hour, "compact": time.Hour}, nil)
	h.SetHookSilenceThresholds(time.Hour, nil)
	base := time.Now()
	directories := make(map[int]string, len(agents))
	for _, agent := range agents {
		slot := h.runtimeSessionSlot(string(agent.id))
		h.stateMu.Lock()
		st, tracked := h.store[slot]
		label := h.runtimeLabels[string(agent.id)]
		if tracked {
			st.LastAction, st.LastAccount, st.Activity = "active", label.profile, base
			h.lastSeenEventAt[strings.ToLower(label.profile)] = base
		}
		h.stateMu.Unlock()
		directory, ok := gitstate.Key(label.directory)
		if !tracked || !isRuntimeSyntheticSlot(slot) || label.profile == "" || !ok {
			t.Fatalf("%s: slot %d tracked=%v label=%+v; the watchdog has nothing of it to sweep", agent.id, slot, tracked, label)
		}
		seedReducerFact(h, slot, base, protocol.ReducerEvent{
			Source: protocol.SourceID{Kind: protocol.SourceHarness, Key: "main"},
			Action: "active", Seq: 1, At: base.Unix(),
		})
		// A branch has a name once it has a commit.
		for _, args := range [][]string{
			{"init", "--quiet", "--initial-branch", "fleet"},
			{"-c", "user.name=fleet", "-c", "user.email=fleet@example.invalid", "-c", "commit.gpgsign=false",
				"commit", "--quiet", "--allow-empty", "--no-verify", "-m", "fleet"},
		} {
			if out, err := exec.Command("git", append([]string{"-C", directory}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v in %s: %v: %s", args, directory, err, out)
			}
		}
		directories[slot] = directory
	}

	before := tmux.Stats()
	// The round a tick starts is held back, so a tick is timed without one
	// running beside it; the rounds are timed on their own below.
	var started []func()
	h.probeRunner = func(fn func()) { started = append(started, fn) }
	h.SetGitProbe(true, 0, 0)
	ticks := make([]time.Duration, fleetWatchdogTicks)
	now := base
	for i := range ticks {
		now = now.Add(watchdogInterval)
		tickStarted := time.Now()
		h.watchdogTick(now, watchdogInterval)
		ticks[i] = time.Since(tickStarted)
	}
	if len(started) != 1 {
		t.Fatalf("%d watchdog ticks started %d Git rounds; one is in flight at a time", fleetWatchdogTicks, len(started))
	}
	for slot := range directories {
		if got := effectiveState(h, slot).Icon; got != "bolt" {
			t.Fatalf("slot %d icon = %q after %d ticks; the measured sweep was to leave an active session active", slot, got, fleetWatchdogTicks)
		}
	}

	rounds := make([]time.Duration, fleetGitRounds)
	for i := range rounds {
		// A new cache has no answers, so every directory is probed.
		h.SetGitProbe(true, 0, 0)
		roundStarted := time.Now()
		h.runGitStateRefresh()
		rounds[i] = time.Since(roundStarted)
	}
	for slot, directory := range directories {
		if got := windowGitState(t, h, slot); got.GitDirectory != directory || got.GitBranch != "fleet" {
			t.Fatalf("slot %d git state = %q %q; want branch fleet in %s", slot, got.GitDirectory, got.GitBranch, directory)
		}
	}
	h.probeRunner = nil
	h.SetGitProbe(false, 0, 0)

	m.WatchdogP95Ms = msOf(percentile(ticks, 0.95))
	m.GitRoundP50Ms, m.GitRoundMaxMs = msOf(percentile(rounds, 0.5)), msOf(percentile(rounds, 1))
	m.ClientsPerWatchdog = float64(tmux.Stats().Commands-before.Commands) / fleetWatchdogTicks
}

func TestPerformance_FleetBudgets(t *testing.T) {
	requirePerformanceOptIn(t)

	var recorded []fleetMeasurement
	for _, sessions := range []int{1, 10, 30} {
		for _, workload := range []string{"idle", "output"} {
			t.Run(fmt.Sprintf("%d-sessions-%s", sessions, workload), func(t *testing.T) {
				m := measureFleet(t, sessions, workload)
				recorded = append(recorded, m)
				t.Logf("%s: launch %.0fms; pass p50 %.1fms p95 %.1fms max %.1fms (%.2f tmux clients per pass); read p50 %.1fms p95 %.1fms max %.1fms; sweep of %d p95 %.1fms; %d-wide round p95 %.1fms; tick p95 %.1fms of %s; at most %d clients at once; server %.1f%% CPU, %.1f MiB; clients %.0fms CPU over %.0fms; watchdog tick p95 %.3fms (%.2f tmux clients); cold git round p50 %.1fms max %.1fms",
					m.Tmux, m.LaunchMs, m.PassP50Ms, m.PassP95Ms, m.PassMaxMs, m.ClientsPerPass,
					m.ReadP50Ms, m.ReadP95Ms, m.ReadMaxMs, sessions, m.SweepP95Ms, m.ClientLimit, m.RoundP95Ms,
					m.TickP95Ms, rendering.Interval, m.MaxClientsAtOnce, m.ServerCPUPercent, m.ServerRSSMiB, m.ClientCPUMs, m.WindowMs,
					m.WatchdogP95Ms, m.ClientsPerWatchdog, m.GitRoundP50Ms, m.GitRoundMaxMs)

				// Bounds: exact, whatever the load.
				if m.ClientsPerPass > 1 {
					t.Errorf("a maintenance pass over %d sessions started %.2f tmux clients; it is one survey per server", sessions, m.ClientsPerPass)
				}
				if m.MaxClientsAtOnce > m.ClientLimit {
					t.Errorf("%d tmux clients ran at once; the limit is %d", m.MaxClientsAtOnce, m.ClientLimit)
				}
				if m.ClientTimeouts != 0 {
					t.Errorf("%d tmux clients timed out", m.ClientTimeouts)
				}
				if limit := fleetServerMemoryBase + fleetServerMemoryPerSession*float64(sessions); m.ServerRSSMiB > limit {
					t.Errorf("tmux server holds %.0f MiB for %d sessions; budget is %.0f MiB", m.ServerRSSMiB, sessions, limit)
				}
				if m.ClientsPerWatchdog != 0 {
					t.Errorf("the watchdog over %d sessions started %.2f tmux clients a tick; it reads daemon memory alone", sessions, m.ClientsPerWatchdog)
				}
				// Budgets: ceilings over what was measured.
				if got := time.Duration(m.PassP95Ms * float64(time.Millisecond)); got > fleetPassBudget {
					t.Errorf("maintenance pass p95 = %s; budget is %s", got, fleetPassBudget)
				}
				if got := time.Duration(m.ReadP95Ms * float64(time.Millisecond)); got > fleetReadBudget {
					t.Errorf("screen read p95 = %s; budget is %s", got, fleetReadBudget)
				}
				if got := time.Duration(m.WatchdogP95Ms * float64(time.Millisecond)); got > fleetWatchdogBudget {
					t.Errorf("watchdog tick p95 = %s; budget is %s", got, fleetWatchdogBudget)
				}
				if got := time.Duration(m.GitRoundMaxMs * float64(time.Millisecond)); got > fleetGitRoundBudget {
					t.Errorf("cold Git round over %d directories took %s; budget is %s", sessions, got, fleetGitRoundBudget)
				}
				if got := time.Duration(m.TickP95Ms * float64(time.Millisecond)); got > fleetTickBudget {
					t.Errorf("one tick's work (a pass and a read of all %d panes) p95 = %s; budget is %s", sessions, got, fleetTickBudget)
				}
			})
		}
	}

	// AMX_PERF_RECORD names a file the measurements are written to, which is
	// how a run becomes a record.
	if path := os.Getenv("AMX_PERF_RECORD"); path != "" && !t.Failed() {
		data, err := json.MarshalIndent(map[string]any{
			"measured_at": time.Now().UTC().Format(time.RFC3339),
			"budgets_ms": map[string]float64{
				"pass_p95": msOf(fleetPassBudget), "read_p95": msOf(fleetReadBudget), "tick_p95": msOf(fleetTickBudget),
				"watchdog_p95": msOf(fleetWatchdogBudget), "git_round_max": msOf(fleetGitRoundBudget),
			},
			"budget_server_mib_per_session": fleetServerMemoryPerSession, "budget_server_mib_base": fleetServerMemoryBase,
			"bounds":      map[string]any{"tmux_clients_per_pass": 1, "tmux_clients_at_once": tmux.MaxClientCommands, "tmux_clients_per_watchdog": 0},
			"interval_ms": msOf(rendering.Interval), "passes": fleetPasses, "sweeps": fleetSweeps,
			"watchdog_ticks": fleetWatchdogTicks, "git_rounds": fleetGitRounds,
			"fleets": recorded,
		}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatalf("recording measurements: %v", err)
		}
	}
}
