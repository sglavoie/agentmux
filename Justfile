# Show available recipes by default
[private]
default:
    @just --list

prefix_bin := home_directory() / ".local/bin"
prefix_config := home_directory() / ".config/agent-mux"
root := justfile_directory()

# The TUI scenario harness (tui's uitest_*.go files and cmd/tuitest) builds
# only with this tag, so a release amx carries none of it. Every recipe that
# tests, vets, races, lints, or runs scenarios passes it; `build` and
# `install` never do. Plain `go test ./...` still passes but skips the harness
# and the tests that drive the dashboard through it, so the gates never run it
# that way. cmd/release's TestGatesBuildTheScenarioHarness holds the recipes
# to this.
harness_tags := "tuitest"

# Build the amx binary (release build: no scenario harness)
build:
    go build -o amx .

# Regenerate the terminal demo SVG from the offline TUI tour (requires uv)
readme-media:
    sh scripts/demo/readme-media.sh

# Check that the terminal demo SVG matches the dashboard's current rendering
readme-media-check:
    sh scripts/demo/readme-media.sh --check

# The suite runs once with the harness tag, which is a superset of the
# untagged suite everywhere except root's command assembly: there the tag
# swaps the hidden tui-test stand-in for the real harness, so `./cmd` runs once
# more without the tag to keep the release build's tui-test covered.
#
# Run all tests, including the TUI scenario harness
test:
    go test -tags {{ harness_tags }} ./...
    go test ./cmd

# Vetting both builds is what keeps each side of a build constraint compiled:
# the tagged harness files on one side, the release build's tui-test stand-in
# on the other.
#
# Run go vet over the release and the harness builds
vet:
    go vet ./...
    go vet -tags {{ harness_tags }} ./...

# gofmt exits 0 whether or not it found anything, so the check is on its
# output: any listed path is a file the formatter would rewrite. The paths are
# printed before failing, because "run gofmt -w" is only actionable if the
# operator knows on what.
#
# The file list comes from git rather than from a directory walk. An operator's
# checkout carries agent worktrees and other untracked Go sources under
# .claude/. Skip tracked files deleted in the worktree during a refactor.
#
# Fail when any tracked Go file is not gofmt-clean
fmt-check:
    #!/usr/bin/env bash
    set -euo pipefail
    unformatted="$(git ls-files -z '*.go' | while IFS= read -r -d '' path; do if [ -f "$path" ]; then printf '%s\0' "$path"; fi; done | xargs -0 gofmt -l)"
    if [ -n "$unformatted" ]; then
        echo "gofmt would rewrite these files; run 'gofmt -w' on them:" >&2
        echo "$unformatted" >&2
        exit 1
    fi

# The concurrency-sensitive filesystem persistence, continuity, tmux,
# daemon, and TUI suites.
#
# `./tui` does not include its subpackages. `./tui/commands` owns the live
# topology reads and the package-level seams tests swap, and `./tui/overview`
# runs its own Bubble Tea program with reads in flight, so both are named here
# rather than inherited. `./tui/sessionactions` is named for a different
# reason: it is one declaration read by two surfaces, and it owes each caller an
# independent value, so a later attempt to hand out a cached slice or map has to
# fail here rather than in whichever goroutine happened to write to it.
# `./internal/daemon/ipc` is likewise not inherited from `./internal/daemon`:
# it owns the connection goroutines, their deadlines, and the ingress queue.
#
# Run the concurrency-sensitive suites under the race detector
race-core:
    go test -race -tags {{ harness_tags }} ./internal/transcript ./internal/plans ./internal/handoff ./internal/recap ./internal/worktree ./internal/tmux ./internal/daemon ./internal/daemon/ipc ./tui ./tui/commands ./tui/overview ./tui/sessionactions

# `just test` already runs the same set through the same CLI path (see the
# acceptance recipe), so this is for running them by hand.
#
# Run every committed narrow/wide TUI acceptance scenario in isolation
tui-scenarios:
    go run -tags {{ harness_tags }} . tui-test run docs/tui-testing/scenarios/*.json

# Exercise the installed agent-session-loop bridge end to end against a
# throwaway plan and state root. Every other recipe stays hermetic and needs no
# ASL; this one is opt-in because it needs a real `asl` on PATH. When it is
# asked for, an ASL that is missing or speaks a different protocol fails here
# rather than skipping: a silent skip would report a compatible pair that was
# never actually checked.
#
# Two packages hold a half each. internal/aslbridge checks the bridge protocol
# against a state corpus. internal/daemon drives real `asl run`s inside the
# private tmux server through this checkout's hook client and daemon handler.
#
# Check the installed agent-session-loop bridge end to end (opt-in; needs asl and tmux)
asl-integration:
    AMX_ASL_INTEGRATION=1 go test -count=1 -run TestInstalledBridge ./internal/aslbridge ./internal/daemon

import "just/verify.just"
import "just/release.just"
import "just/mac.just"

# fmt-check leads because it is the cheapest gate here and the one whose
# failure says the least about the change: a formatting drift found after a
# twenty-minute race suite is a twenty-minute wait for a one-command fix.
#
# Every committed TUI scenario runs inside `test` (which passes the harness
# tag; an untagged `go test` would build neither runner), so tui-scenarios is
# not repeated here: cmd/tuitest's TestTUITestRunCommittedScenariosEndToEnd runs
# the same files through the same CLI path that recipe does (in parallel
# shards, each under a sentinel HOME that must come back untouched), and tui's
# TestExampleScenariosParseAndPass runs them in-package against the README
# inventory. The tui-scenarios recipe stays for running them by hand.
#
# Run product acceptance: gofmt, tests, race suites, vet, TUI scenarios (no linter)
acceptance: fmt-check test race-core vet

# golangci-lint's default lock is machine-wide, not repository-scoped, so a
# linter running in an unrelated checkout would otherwise fail this gate.
#
# A build constraint hides a file from every run that does not satisfy it, so
# one run per build is what lints both the harness files and the release
# build's tui-test stand-in.
#
# Run golangci-lint over the release and the harness builds
lint:
    golangci-lint run --allow-parallel-runners
    golangci-lint run --allow-parallel-runners --build-tags {{ harness_tags }}

# Run the full repository gate: acceptance plus golangci-lint
check: acceptance lint

# The binary is staged beside the destination and renamed into place so the
# replacement is atomic: no window where amx is absent or half-copied, and a
# running daemon keeps its already-open executable.
#
# Install amx atomically into ~/.local/bin, plus a starter config if missing
install: build
    @mkdir -p "{{prefix_bin}}"
    cp amx "{{prefix_bin}}/.amx.staging"
    mv -f "{{prefix_bin}}/.amx.staging" "{{prefix_bin}}/amx"
    @if [ ! -f "{{prefix_config}}/config.toml" ]; then "{{prefix_bin}}/amx" config init >/dev/null; echo "Seeded {{prefix_config}}/config.toml"; fi
    @echo "Installed {{prefix_bin}}/amx"

# Strict doctor verifies the CLI and daemon are the same artifact by
# hash/revision and that no invariant is violated.
#
# Install amx, restart the daemon onto it, and gate on strict doctor
install-restart-smoke: install restart-verify
    @echo "install-restart-smoke: ok"

# The app goes in before the daemon restart so doctor judges the pair as it
# will run, and a bundled amx from another revision shows up as
# companion_build_mismatch. Needs Xcode; without it, use install-restart-smoke.
#
# It runs from any terminal.
#
# Update everything from this checkout: amx, hooks, menu bar app, daemon. The
# app signs its bundled amx, changing its file hash, so install those exact
# signed bytes as the CLI before the daemon restarts and doctor compares them.
update: install sync-hooks mac-install sync-app-binary restart-verify
    @echo "update: ok ($("{{prefix_bin}}/amx" --version))"

[private]
sync-app-binary:
    #!/usr/bin/env bash
    set -euo pipefail
    bundled="${AMX_APP_INSTALL_DIR:-/Applications}/Agent Mux.app/Contents/Resources/bin/amx"
    staging="{{prefix_bin}}/.amx.staging"
    test -x "$bundled"
    cp "$bundled" "$staging"
    codesign --verify "$staging"
    mv -f "$staging" "{{prefix_bin}}/amx"
    echo "Installed signed app binary at {{prefix_bin}}/amx"

# Hook files follow the installed amx's templates, so a new amx can leave an
# installed one drifted, which strict doctor fails on.
[private]
sync-hooks:
    "{{prefix_bin}}/amx" config hooks-sync

# Restart the daemon onto the installed binary, wait for it to report ready,
# and gate on strict doctor. The waiting and the judging are subsequent
# dependencies, so they run after the restart, in order.
[private]
restart-verify: && (daemon-ready "50") verify-daemon
    "{{prefix_bin}}/amx" daemon restart

# Fail unless the installed amx exists. Every recipe that judges the installed
# pair rather than these sources starts here.
[private]
installed-amx:
    @if [ ! -x "{{prefix_bin}}/amx" ]; then \
        echo "no installed amx at {{prefix_bin}}/amx; run just install-restart-smoke first" >&2; \
        exit 1; \
    fi

# Fail unless the installed daemon reports `ready: true`, asking up to `tries`
# times 0.2s apart: once for a daemon that should already be up, fifty after a
# restart. The status is read whole before it is matched, so a reader that
# stops early cannot fail the pipeline under pipefail.
[private]
daemon-ready tries="1": installed-amx
    #!/usr/bin/env bash
    set -euo pipefail
    amx="{{ prefix_bin }}/amx"
    ready=no
    for i in $(seq 1 {{ tries }}); do
        status="$("$amx" daemon status 2>&1 || true)"
        if grep -q '^ready: true' <<< "$status"; then
            ready=yes
            break
        fi
        if [ "$i" -lt {{ tries }} ]; then
            sleep 0.2
        fi
    done
    if [ "$ready" != yes ]; then
        echo "daemon is not ready after {{ tries }} check(s)" >&2
        "$amx" daemon status >&2 || true
        exit 1
    fi

# Judge a daemon that has just reported ready: give a required ASL bridge the
# same bounded window to handshake (it does so after readiness), then strict
# doctor. A bridge that never connects is doctor's to report, not this wait's.
[private]
verify-daemon:
    #!/usr/bin/env bash
    set -euo pipefail
    amx="{{ prefix_bin }}/amx"
    for _ in $(seq 1 50); do
        status="$("$amx" daemon status 2>&1 || true)"
        if ! grep -Eq '^asl: (unavailable|read-only) \(mode required' <<< "$status"; then
            break
        fi
        sleep 0.2
    done
    "$amx" daemon status
    "$amx" doctor --strict

# Stop the daemon, then remove the binary (config.toml and data are kept)
uninstall:
    -"{{prefix_bin}}/amx" daemon stop
    rm -f "{{prefix_bin}}/amx"
    @echo "Removed {{prefix_bin}}/amx"

