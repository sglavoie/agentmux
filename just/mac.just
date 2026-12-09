# Debug bundles amx only when AMX_BINARY names one and otherwise finds ~/.local/bin/amx at run
# time; Release builds amx with `just build` and bundles that. Both bundle the
# pinned tmux runtime. Like mac-test, mac-install, mac-ghosttykit, and
# mac-release-gate it needs Xcode, so none of them is part of check,
# acceptance, or paired-release-gate. See macos/README.md.
#
# Build macos/build/Agent Mux.app (Debug, or Release with a freshly built amx)
mac-app configuration="Debug":
    #!/usr/bin/env bash
    set -euo pipefail
    if [ "{{ configuration }}" = Release ]; then
        just build
        export AMX_BINARY="{{ root }}/amx"
    fi
    ./macos/scripts/build-app.sh {{ configuration }}

# Run the Agent Mux.app XCTest suite with xcodebuild test (outside check); `just mac-test Release` runs it against the optimized app
mac-test configuration="Debug":
    ./macos/scripts/test-app.sh {{ configuration }}

# Build the pinned GhosttyKit into macos/Vendor (a no-op when current; mac-app and mac-test run it themselves)
mac-ghosttykit:
    ./macos/scripts/build-ghosttykit.sh

# Build the pinned tmux runtime the app bundles into macos/Vendor/tmux (a no-op when current; mac-app runs it itself)
mac-tmux:
    ./macos/scripts/build-tmux.sh

# Running agents are not touched: they live in a tmux server that outlives the
# app, and the installer fails if it finds that server changed.
#
# Build the Release Agent Mux.app, install or update it in /Applications, and relaunch it
mac-install: (mac-app "Release")
    ./macos/scripts/install-app.sh

# It builds the Release app (on the Mac AMX_MAC_TEST_HOST names, when one is
# named), checks the bundle's seal, its tmux runtime, and that its amx is the
# one this checkout built, runs the hosted suite against the Debug and the
# Release app, and writes its own evidence record. It installs nothing and
# restarts nothing. Like every mac-* recipe it needs Xcode and stays outside
# check, acceptance, and paired-release-gate; when there is no Xcode to be had
# the record says pending and the recipe fails. See docs/desktop-releases.md.
#
#   just mac-release-gate --signing-key ~/.ssh/amx_release
#   just mac-release-gate --notarized --signing-key ~/.ssh/amx_release
#   just mac-release-gate --rehearsal --evidence-dir /tmp/evidence
#
# Run the Agent Mux.app release gate and write its evidence record (outside check)
mac-release-gate *flags:
    go run . desktop-release-gate --amx-root "{{ root }}" {{ flags }}

# Remove Agent Mux.app; agents keep running and data stays unless asked: --end-sessions, --remove-app-data, --yes
mac-uninstall *flags:
    ./macos/scripts/uninstall-app.sh {{ flags }}

