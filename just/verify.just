# Compare the vendored compatibility corpus against the canonical one in an ASL
# checkout. `just test` already proves the vendored bytes and the pinned
# ContractSetID agree with each other; what it cannot see is whether that
# agreed-upon copy is still the one ASL publishes. This recipe closes that gap
# offline, without needing an installed `asl` the way `asl-integration` does.
#
# The byte comparison is the whole check, and it is enough: ContractSetID is
# derived from the vendored bytes by contract_test.go, so identical bytes imply
# an identical ID. manifest.json is compared too -- it is excluded from the
# digest, so a manifest that drifted while the schemas did not is invisible to
# every digest check and visible only here.
#
# `just` passes everything after the recipe name positionally, so a caller who
# writes the documented `asl_root=/path/to/agent-session-loop` form hands the
# recipe that whole string. scripts/named-arg strips the prefix (and expands a
# leading ~, which zsh, unlike bash, leaves unexpanded after =) rather than
# refusing it, so the named and bare forms both work and neither silently
# checks the wrong directory.
#
# Compare the vendored ASL contract corpus with an ASL checkout's (offline)
asl-contract-sync asl_root:
    #!/usr/bin/env bash
    set -euo pipefail

    asl_root="$("{{ root }}/scripts/named-arg" asl_root "{{ asl_root }}")"
    canonical="$asl_root/tests/fixtures/agent_mux_contract"
    vendored="{{ root }}/internal/aslcontract/corpus"

    if [ ! -d "$canonical" ]; then
        echo "no ASL corpus at $canonical" >&2
        echo "pass the ASL checkout: just asl-contract-sync asl_root=/path/to/agent-session-loop" >&2
        exit 1
    fi


    # README.md is Agent Mux's own note about why the copy exists; it is not
    # part of the contract and ASL does not publish one.
    if ! diff -ru --exclude=README.md "$canonical" "$vendored"; then
        echo >&2
        echo "vendored corpus has drifted from ASL's canonical corpus" >&2
        echo "re-vendor it, then rerun: just test" >&2
        exit 1
    fi

    echo "asl-contract-sync: vendored corpus matches $canonical"

# Exercise the overseer against the *installed* pair: the amx in ~/.local/bin
# and the asl wrapper on PATH. It drives policy, history, watch, checkpoint and
# resume through ASL's own leaves, and checks the compatibility both ways --
# that the installed binary answers the contracts ASL speaks, and that a
# component which does not is refused rather than read past.
#
# This is the one gate that judges what an operator actually has. `just check`
# judges these sources; `asl-integration` judges the installed ASL against
# *these* sources; `asl-contract-sync` compares two checkouts offline. A version
# skew between the two installed programs is invisible to all three, and it is
# the skew an operator meets, because the two are released separately.
#
# Everything it touches is a throwaway world the suite builds and deletes:
# its own Git repositories, its own state root, its own config.toml reached
# through AMX_CONFIG, its own profile home and transcripts, and fake harness
# processes standing in for the ones a lock names. It never reads the
# operator's configuration and never touches a real plan.
#
# Like asl-integration, it fails rather than skips: AMX_ASL_OVERSEER_SMOKE
# turns the suite's "no installed pair here" skip into a failure, because a
# silent skip would report a compatible pair that was never actually checked.
#
# As with asl-contract-sync, the documented
# `asl_root=/path/to/agent-session-loop` prefix is stripped by scripts/named-arg
# rather than refused.
#
# Exercise the overseer against the installed amx and asl pair, in a throwaway world
overseer-integration asl_root: installed-amx
    #!/usr/bin/env bash
    set -euo pipefail

    asl_root="$("{{ root }}/scripts/named-arg" asl_root "{{ asl_root }}")"
    amx="{{ prefix_bin }}/amx"
    suite="tests.test_asl_overseer_paired_smoke"

    if [ ! -d "$asl_root/agent_session_loop" ]; then
        echo "no ASL checkout at $asl_root" >&2
        echo "pass the ASL checkout: just overseer-integration asl_root=/path/to/agent-session-loop" >&2
        exit 1
    fi

    # The installed wrapper has to be the one this checkout publishes, or the
    # run would judge a pair nobody deployed. The suite asserts this too; it is
    # repeated here so the operator hears which checkout is wrong, immediately,
    # rather than as a failing test.
    if ! wrapper="$(command -v asl)"; then
        echo "no asl on PATH; install it from $asl_root: just all" >&2
        exit 1
    fi
    resolved="$(cd "$(dirname "$(readlink -f "$wrapper")")" && pwd -P)"
    canonical="$(cd "$asl_root" && pwd -P)"
    case "$resolved/" in
        "$canonical"/*) ;;
        *)
            echo "installed asl resolves to $resolved, outside $canonical" >&2
            echo "install this checkout first: cd $asl_root && just all" >&2
            exit 1
            ;;
    esac

    echo "== installed pair =="
    "$amx" --version
    echo "asl: $wrapper -> $(readlink -f "$wrapper")"

    echo "== overseer smoke =="
    cd "$asl_root"
    AMX_ASL_OVERSEER_SMOKE=1 AMX_INSTALLED_BINARY="$amx" \
        python3 -m unittest "$suite" -v

    echo "overseer-integration: ok"

# Daemon lifecycle scenarios whose determinism this repository stresses:
# startup publication, owned-loop shutdown drain, and the concurrent handler
# state paths, which include health asked while maintenance reconciles a real
# private tmux server and the probes read its panes. Extend this pattern as new
# fault scenarios land.
stress_scenarios := "TestRun_|TestServer_|TestHandler_Concurrent"

# Repeats the daemon lifecycle scenarios in isolation, then again as concurrent
# shards while the full suite loads the machine (both the shards and the loaded
# suite must pass), then measures the latency budgets on a quiet machine.
#
# The correctness scenarios synchronize on signals the daemon publishes, so
# contention must not change their outcome; the latency budgets are measured
# separately and deliberately, because contention legitimately changes those.
#
# Run the reliability stress gate: lifecycle scenarios under contention, then latency budgets
reliability-stress reps="20" shards="4":
    #!/usr/bin/env bash
    set -euo pipefail

    log_dir="$(mktemp -d)"
    trap 'rm -rf "$log_dir"' EXIT

    echo "== isolated repetitions (x{{ reps }}) =="
    go test -count={{ reps }} -run '{{ stress_scenarios }}' ./internal/daemon

    echo "== isolated repetitions under -race (x{{ reps }}) =="
    go test -race -count={{ reps }} -run '{{ stress_scenarios }}' ./internal/daemon

    # The full suite runs here to saturate the machine while the daemon shards
    # race against it, and it is gated too: a test that fails only when the
    # machine is loaded is a reliability failure, which is what this recipe is
    # for. Both outcomes are printed before either fails the recipe, so a
    # failure says which half broke.
    echo "== {{ shards }} concurrent shards (x{{ reps }}) under full-suite load =="
    go test -count=1 -tags {{ harness_tags }} ./... > "$log_dir/suite.log" 2>&1 &
    suite_pid=$!
    shard_pids=()
    for shard in $(seq 1 {{ shards }}); do
        go test -count={{ reps }} -run '{{ stress_scenarios }}' ./internal/daemon \
            > "$log_dir/shard-$shard.log" 2>&1 &
        shard_pids+=("$!")
    done
    failed=0
    for pid in "${shard_pids[@]}"; do
        wait "$pid" || failed=1
    done
    suite_status=0
    wait "$suite_pid" || suite_status=$?
    if [ "$failed" -ne 0 ]; then
        echo "-- daemon shards under load: FAILED"
        for log in "$log_dir"/shard-*.log; do
            echo "--- $log"
            cat "$log"
        done
    else
        echo "-- daemon shards under load: ok"
    fi
    if [ "$suite_status" -ne 0 ]; then
        echo "-- full suite under load: FAILED (exit $suite_status)"
        grep -E '^(--- FAIL|FAIL|panic:)' "$log_dir/suite.log" || true
        echo "--- last 40 lines of the suite log"
        tail -n 40 "$log_dir/suite.log"
    else
        echo "-- full suite under load: ok"
    fi
    if [ "$failed" -ne 0 ] || [ "$suite_status" -ne 0 ]; then
        exit 1
    fi

    # Budgets last and alone: everything above has finished, so the machine is
    # quiet and a measured overrun means the daemon got slower, not that the
    # stress run was still competing with itself.
    #
    # The fleet budgets (1, 10, and 30 tmux agents, idle and printing) are
    # measured against the tmux the app ships when one has been built
    # (`just mac-tmux`), so the numbers are of the packaged runtime; without
    # one they use whatever tmux the runtime resolves, and skip without any.
    echo "== latency budgets (quiet machine) =="
    packaged_tmux="{{ justfile_directory() }}/macos/Vendor/tmux/bin/tmux"
    if [ -z "${AMX_TMUX:-}" ] && [ -x "$packaged_tmux" ]; then
        export AMX_TMUX="$packaged_tmux"
        echo "-- fleet budgets against the packaged $("$packaged_tmux" -V)"
    fi
    AMX_PERF_TESTS=1 go test -count=1 -v -run 'TestPerformance_' ./internal/daemon

    echo "reliability-stress: ok"

# The daemon scenarios that assert state survives a crash, a restart, or a
# degraded start. TestFault also covers the companion stream: a daemon stop
# says bye{shutdown} to every subscriber, and a subscriber killed mid-write
# leaves the daemon healthy. It also covers tmux-hosted agents against a real
# private tmux server: the same process after a daemon restart, a killed
# viewer, or a change of owner; exited or lost, and never relaunched, after
# the agent or its server dies. Kept separate from stress_scenarios: those repeat healthy
# lifecycle paths to shake out ordering races, while these inject a fault and
# assert the observable state afterwards.
crash_restart_scenarios := "TestFault|TestFuzzReducerRestartEquivalence|TestTraceReplayRestartEquivalence|TestShadowReducerSurvivesRestart|TestInteractiveOwnershipSurvivesRestart"

# The count guard is the point of the shell wrapper. `go test -run PATTERN`
# exits 0 when the pattern matches nothing, so a renamed test silently converts
# this gate into a green step that checked nothing -- the exact failure mode a
# release gate must not have. The expected count is not written down: it is
# however many top-level tests `go test -list` finds for the same pattern, so
# adding or removing a scenario needs no edit here, and every one it lists has
# to pass rather than skip.
#
# Run the crash, restart, and degraded-start scenarios under the race detector
crash-restart:
    #!/usr/bin/env bash
    set -euo pipefail

    log="$(mktemp)"
    trap 'rm -f "$log"' EXIT

    expected=$(go test -list '{{ crash_restart_scenarios }}' ./internal/daemon | grep -c '^Test' || true)
    if [ "$expected" -eq 0 ]; then
        echo "crash-restart's pattern lists no tests: the -run pattern is stale" >&2
        exit 1
    fi

    go test -race -count=1 -v -run '{{ crash_restart_scenarios }}' ./internal/daemon 2>&1 | tee "$log"

    if grep -q "no tests to run" "$log"; then
        echo >&2
        echo "crash-restart matched no tests: the -run pattern is stale" >&2
        exit 1
    fi

    # Subtest lines are indented, so this counts top-level scenarios only.
    passed=$(grep -c '^--- PASS' "$log" || true)
    # The tmux scenarios skip when tmux is not installed, which leaves the
    # count short: a fault gate that passes without them proves nothing about
    # the agents the desktop app keeps alive.
    if [ "$passed" -ne "$expected" ]; then
        echo >&2
        echo "crash-restart passed $passed of the $expected top-level scenarios its pattern lists (the tmux scenarios need tmux)" >&2
        grep '^--- SKIP' "$log" >&2 || true
        exit 1
    fi

    echo "crash-restart: ok ($passed scenarios)"

# Read-only: it observes, it never mutates a session, a plan, or config.toml.
#
# Everything else in this repository runs tmux in a world of its own. This
# recipe is the one place the installed amx, the tmux it would start agents
# on, a real daemon, and a real ASL pairing preflight are all required at
# once, which is why it belongs to the release gate rather than to
# `just check`. It runs from any terminal. A missing or
# unusable tmux is a failure: a cockpit smoke that quietly passes because
# there was no backend to observe is worse than no smoke.
#
# The tmux round trip runs the executable `amx backend status` resolved, in a
# server of its own on a socket in a temporary directory, so the operator's
# agents and the private server that holds them are never touched.
#
# Scope note, so the evidence is not read as more than it is: this proves the
# installed amx resolves a tmux that runs, that the daemon is ready and
# answers for the sessions it holds, and that its invariants hold. Reducing a
# real tmux session's hooks is proven by `just asl-integration`, and the
# intervention half -- fetching a question body, refusing a stale token,
# accepting a mutation and getting a body-free receipt -- by the same recipe
# against the installed ASL wrapper; the release gate runs it separately.
#
# Smoke the installed pair against a real tmux and daemon, from any terminal (read-only)
cockpit-smoke: installed-amx daemon-ready
    #!/usr/bin/env bash
    set -euo pipefail

    amx="{{ prefix_bin }}/amx"

    echo "== tmux backend =="
    "$amx" backend status
    "$amx" backend status --check || {
        echo "the tmux backend cannot start agents on this machine" >&2
        exit 1
    }
    tmux_bin="$("$amx" backend status | sed -n 's/^tmux: \(.*\) ([^()]*)$/\1/p')"
    if [ -z "$tmux_bin" ] || [ ! -x "$tmux_bin" ]; then
        echo "amx backend status named no tmux executable" >&2
        exit 1
    fi

    echo "== tmux round trip =="
    world="$(mktemp -d "${TMPDIR:-/tmp}/amx-smoke.XXXXXX")"
    socket="$world/t.sock"
    cleanup() {
        "$tmux_bin" -S "$socket" kill-server > /dev/null 2>&1 || true
        rm -rf "$world"
    }
    trap cleanup EXIT
    "$tmux_bin" -S "$socket" -f /dev/null new-session -d -s smoke -x 80 -y 24 'sleep 120'
    pane="$("$tmux_bin" -S "$socket" list-panes -a -F '#{pane_id} #{pane_dead}')"
    case "$pane" in
        "%"*" 0") echo "$tmux_bin: one live pane ($pane)" ;;
        *)
            echo "$tmux_bin started no live pane: '$pane'" >&2
            exit 1
            ;;
    esac
    "$tmux_bin" -S "$socket" kill-server

    # daemon-ready, a dependency, has already required `ready: true`.
    echo "== daemon =="
    "$amx" daemon status

    # Proves the daemon answers for the sessions it holds, not merely that
    # its socket is reachable.
    echo "== session events =="
    "$amx" daemon export-events --last 50 > /dev/null
    echo "export-events: ok"

    echo "== invariants =="
    "$amx" doctor --strict

    echo "== asl pairing preflight =="
    "$amx" config asl-sync --check

    echo "cockpit-smoke: ok"
