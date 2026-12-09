package daemon

import (
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/rendering"
)

// Fleet budgets: what the daemon's periodic work for tmux sessions costs with
// one, ten, and thirty agents, idle and under sustained output.
//
// The work is the same things at any size. A maintenance pass reconciles
// the registry with the private server every rendering.Interval, and the
// screen-probe loop reads the screen of each agent it has a question about,
// one pane after another, on the same interval. The watchdog judges every
// slot stale or not, and every profile silent or not, once a second, and
// starts a Git round over the sessions' directories when their answers have
// aged out; it needs no other terminal backend for a tmux session. What these tests measure is
// how each grows with the fleet, against a real private tmux server running
// the production configuration and whatever tmux the runtime resolves (the
// reliability-stress recipe points it at the packaged runtime when one is
// built), with stand-in agents: `sleep` for an idle fleet, `yes` for one
// under output, which is every pane printing as fast as the server will take
// it and so the worst a real agent can do.
//
// Two kinds of assertion, and they are different in kind:
//
//   - The bounds are exact and hold at any load: a pass is one tmux client
//     however many agents there are (and one more, once, when it has rendered
//     statuses to write: runtime_status.go), no more than tmux.MaxClientCommands
//     clients ever run at once, and the watchdog and its Git round start
//     none: a session's profile and directory are read once, with its label.
//   - The budgets are wall-clock ceilings with room over what was measured
//     (the table below), so they catch a regression in kind (a pass that
//     starts one client per agent, a read that scans the history) and not a
//     machine that was busy. Like the budgets in performance_test.go they run
//     alone, under `just reliability-stress`, with AMX_PERF_TESTS=1.
//
// Measured 2026-10-10 on a Mac Studio (Apple M2 Ultra, 24 cores, macOS
// 27.0.1) against the packaged tmux 3.7c; p95 over 30 passes and 10 sweeps,
// the server's resident memory at the end:
//
//	fleet        pass      read      sweep     4-wide round   tick      server
//	 1 idle       5.5ms     5.3ms      5.3ms     5.1ms         10.8ms     4 MiB
//	 1 output     6.0ms     6.0ms      6.0ms     6.2ms         12.0ms    29 MiB
//	10 idle       5.6ms     5.3ms     50.2ms    18.3ms         55.8ms     5 MiB
//	10 output     8.3ms     7.2ms     68.4ms    25.7ms         76.7ms   254 MiB
//	30 idle       6.8ms     5.4ms    153.7ms    48.6ms        160.5ms     5 MiB
//	30 output    14.6ms    10.4ms    293.4ms    86.4ms        308.0ms   703 MiB
//
// A pass is one tmux client at every size. A read is one client too, about
// 5ms of which is starting the process, so a sweep grows with the fleet and
// nothing else does. The server's memory is its panes' history: about 24 MiB
// for each pane that has printed its 50,000 lines.
//
// The fleet budget is exercised against the fixture below.
//
// The watchdog's share, measured 2026-10-13 on the same machine and tmux, in
// a daemon with no terminal snapshot and every session active in a repository of
// its own; p95 over 30 ticks, and the slowest of 5 Git rounds with nothing
// cached:
//
//	fleet        watchdog tick   cold git round
//	 1 idle       0.009ms          16.2ms
//	 1 output     0.008ms          16.7ms
//	10 idle       0.013ms          51.6ms
//	10 output     0.014ms          54.9ms
//	30 idle       0.025ms         144.1ms
//	30 output     0.049ms         153.5ms
//
// A tick is daemon memory alone and starts no tmux client: a session's
// profile and directory were read with its label, by the first pass that saw
// it. A round is two git commands for each directory, four at a time, and is
// owed once every gitstate.DefaultTTL, off the watchdog.

const (
	// fleetPassBudget is the ceiling on one maintenance pass (reconcile,
	// retire, label, checkpoint) at any measured fleet size.
	fleetPassBudget = 250 * time.Millisecond
	// fleetReadBudget is the ceiling on one screen read of one pane.
	fleetReadBudget = 150 * time.Millisecond
	// fleetTickBudget is the ceiling on everything one tick can ask for at
	// once: a maintenance pass plus a screen read of every agent in the
	// fleet. It is the interval itself, less a margin: work that did not fit
	// in a tick would fall behind forever.
	fleetTickBudget = rendering.Interval * 3 / 4
	// fleetServerMemoryPerSession is the ceiling on the tmux server's
	// resident memory per agent, over fleetServerMemoryBase for the server
	// itself. A pane's memory is its history, and the history is capped
	// (history-limit in the server configuration): a printing agent fills it
	// within a second and then stays there.
	fleetServerMemoryPerSession = 48.0
	fleetServerMemoryBase       = 32.0
	// fleetWatchdogBudget is the ceiling on one watchdog tick over the fleet:
	// the stale sweep of every slot, the hook-silence sweep of every profile,
	// and starting the Git round. It is daemon memory under stateMu, which
	// every hook acknowledgement waits on, so it is held to a small part of
	// the hook budget and not to the watchdog's own interval: less than one
	// subprocess costs, so a sweep that started one would not fit.
	fleetWatchdogBudget = 5 * time.Millisecond
	// fleetGitRoundBudget is the ceiling on one Git round over the fleet with
	// nothing cached: two git commands for each session's directory,
	// gitstate.DefaultWorkers at a time, off the watchdog and off stateMu. A
	// round is owed once per gitstate.DefaultTTL; one that outlasted the
	// watchdog's interval would hold the next tick's round back.
	fleetGitRoundBudget = watchdogInterval
	// fleetPasses and fleetSweeps are how many of each are timed, and
	// fleetWatchdogTicks and fleetGitRounds likewise.
	fleetPasses        = 30
	fleetSweeps        = 10
	fleetWatchdogTicks = 30
	fleetGitRounds     = 5
)

// fleetMeasurement is one fleet's numbers, as logged and as recorded.
type fleetMeasurement struct {
	Sessions int    `json:"sessions"`
	Workload string `json:"workload"`
	Tmux     string `json:"tmux"`

	LaunchMs float64 `json:"launch_ms"`

	PassP50Ms float64 `json:"pass_p50_ms"`
	PassP95Ms float64 `json:"pass_p95_ms"`
	PassMaxMs float64 `json:"pass_max_ms"`
	// ClientsPerPass is tmux client processes started per maintenance pass.
	ClientsPerPass float64 `json:"clients_per_pass"`

	ReadP50Ms float64 `json:"read_p50_ms"`
	ReadP95Ms float64 `json:"read_p95_ms"`
	ReadMaxMs float64 `json:"read_max_ms"`
	// SweepP95Ms is a read of every pane, one after another, as the probe
	// loop makes them.
	SweepP95Ms float64 `json:"sweep_p95_ms"`
	// RoundP95Ms is a read of every pane asked for at once, as an overview
	// asks, admitted MaxClientCommands at a time.
	RoundP95Ms float64 `json:"round_p95_ms"`
	// TickP95Ms is PassP95Ms + SweepP95Ms: the most one tick asks for.
	TickP95Ms float64 `json:"tick_p95_ms"`

	MaxClientsAtOnce int    `json:"max_clients_at_once"`
	ClientLimit      int    `json:"client_limit"`
	ClientTimeouts   uint64 `json:"client_timeouts"`

	// ServerCPUPercent is the tmux server's CPU over the measured window,
	// and ServerRSSMiB its resident memory at the end of it.
	// WatchdogP95Ms is one watchdog tick over the fleet, every slot active,
	// and ClientsPerWatchdog the tmux clients its ticks and Git rounds
	// started, which is none.
	WatchdogP95Ms      float64 `json:"watchdog_p95_ms"`
	ClientsPerWatchdog float64 `json:"clients_per_watchdog"`
	// GitRoundP50Ms and GitRoundMaxMs are a Git round over the directories
	// of the whole fleet with nothing cached.
	GitRoundP50Ms float64 `json:"git_round_p50_ms"`
	GitRoundMaxMs float64 `json:"git_round_max_ms"`

	ServerCPUPercent float64 `json:"server_cpu_percent"`
	ServerRSSMiB     float64 `json:"server_rss_mib"`
	// ClientCPUMs is the CPU the tmux clients of the window used, in total.
	ClientCPUMs float64 `json:"client_cpu_ms"`
	WindowMs    float64 `json:"window_ms"`
}
