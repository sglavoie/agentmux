#   just paired-release-gate asl_root=~/1_dev_projects/sglavoie_agent-session-loop signing_key=~/.ssh/amx_release
#   just paired-release-gate asl_root=~/1_dev_projects/sglavoie_agent-session-loop signing_key=~/.ssh/amx_release tag=yes
#
# The gate itself lives in internal/release and is documented there; this recipe
# only translates the `key=value` invocation into flags. As with
# asl-contract-sync, `just` hands everything after the recipe name to the recipe
# positionally, so scripts/named-arg strips the prefixes rather than refusing
# them, after the checks below have used them to catch arguments out of order.
#
# This has real side effects. It installs both programs, restarts the running
# daemon, and (with tag=yes) writes annotated tags into both repositories.
#
# tag=yes requires signing_key. An unsigned run is a rehearsal, and the pair
# tags are the durable claim that a release happened -- a rehearsal that could
# write them would leave release provenance nobody can verify. The gate refuses
# the combination itself; the recipe refuses it first so the operator hears it
# immediately rather than after the toolchain starts.
#
# Run the paired agent-session-loop / Agent Mux release gate (installs both, restarts the daemon)
paired-release-gate asl_root signing_key="" tag="no":
    #!/usr/bin/env bash
    set -euo pipefail

    asl_root="{{ asl_root }}"
    signing_key="{{ signing_key }}"
    tag="{{ tag }}"

    # A caller who omits asl_root and passes only signing_key would otherwise
    # have the key silently interpreted as a checkout path.
    case "$asl_root" in
        signing_key=*|tag=*)
            echo "first argument must be the ASL checkout: asl_root=/path/to/agent-session-loop" >&2
            exit 1
            ;;
    esac
    # And a caller who omits signing_key and passes only tag would otherwise
    # have "tag=yes" read as a key path -- which the gate then refuses for the
    # wrong reason, after silently dropping the tag request the operator made.
    case "$signing_key" in
        asl_root=*|tag=*)
            echo "second argument must be the signing key: signing_key=/path/to/key" >&2
            echo "to rehearse without one, pass an empty signing_key= before tag=" >&2
            exit 1
            ;;
    esac
    named_arg="{{ root }}/scripts/named-arg"
    asl_root="$("$named_arg" asl_root "$asl_root")"
    signing_key="$("$named_arg" signing_key "$signing_key")"
    tag="$("$named_arg" tag "$tag")"

    tag_requested=no
    case "$tag" in
        yes|true|1) tag_requested=yes ;;
    esac

    args=(release-gate --asl-root "$asl_root" --amx-root "{{ root }}")
    if [ -n "$signing_key" ]; then
        args+=(--signing-key "$signing_key")
    elif [ "$tag_requested" = yes ]; then
        echo "refusing: tag=yes requires signing_key=/path/to/key" >&2
        echo "an unsigned record is a rehearsal, not a release, and a rehearsal does not tag" >&2
        exit 1
    else
        echo "warning: no signing_key given; the evidence record will be unsigned" >&2
        echo "warning: an unsigned record is a rehearsal, not a release" >&2
    fi
    if [ "$tag_requested" = yes ]; then
        args+=(--tag)
    fi

    go run . "${args[@]}"

# Bump and publish; --force skips tests, --force alone retries the current version; --dry-run checks prerequisites
[positional-arguments]
ship bump="" *flags:
    bash scripts/ship-release "$@"

# The one-step release: everything paired-release-gate does with tag=yes, then
# the desktop gate with --notarized over the same revision, then the pair tag
# pushed to both repositories' origin and a GitHub release for Agent Mux with
# the notarized app, a notarized amx, and both evidence records. A signing key
# is required, never optional: an unsigned run is a rehearsal and has nothing
# to publish. scripts/publish-release preflights first, so an unpushed main, an
# already-released version, or a missing Developer ID or notary profile fails
# in seconds rather than after the gates.
#
# AMX_CODESIGN_IDENTITY defaults to this Mac's first Developer ID Application
# identity and AMX_NOTARY_PROFILE to agentmux-notary. Set AMX_MAC_TEST_HOST
# (and AMX_UI_TEST_REMOTE_ONLY) as for `just mac-test`: Xcode and the hosted
# suite run there, signing and notarization here.
#
# Release the pair and the app: both gates, tag, push both tags, publish the GitHub release
release asl_root signing_key:
    #!/usr/bin/env bash
    set -euo pipefail
    named_arg="{{ root }}/scripts/named-arg"
    asl_root="$("$named_arg" asl_root "{{ asl_root }}")"
    signing_key="$("$named_arg" signing_key "{{ signing_key }}")"
    publish="{{ root }}/scripts/publish-release"
    if [ -z "${AMX_CODESIGN_IDENTITY:-}" ]; then
        AMX_CODESIGN_IDENTITY="$(security find-identity -v -p codesigning |
            sed -n 's/^ *[0-9][0-9]*) \([0-9A-F]\{40\}\) "Developer ID Application: .*/\1/p' | head -n 1)"
    fi
    export AMX_CODESIGN_IDENTITY
    export AMX_NOTARY_PROFILE="${AMX_NOTARY_PROFILE:-agentmux-notary}"

    "$publish" preflight "{{ root }}" "$asl_root" "$signing_key"

    summary="$(mktemp)"
    trap 'rm -f "$summary"' EXIT
    "{{ just_executable() }}" --justfile "{{ justfile() }}" \
        paired-release-gate "$asl_root" "$signing_key" yes | tee "$summary"
    record="$(sed -n 's/^  evidence //p' "$summary")"
    [ -n "$record" ] || { echo "release: the paired gate named no evidence record" >&2; exit 1; }

    "{{ just_executable() }}" --justfile "{{ justfile() }}" \
        mac-release-gate --notarized --signing-key "$signing_key" | tee "$summary"
    desktop="$(sed -n 's/^  evidence //p' "$summary")"
    [ -n "$desktop" ] || { echo "release: the desktop gate named no evidence record" >&2; exit 1; }

    "$publish" publish "{{ root }}" "$record" "$desktop"

# Publish what both gates already passed (re-runnable): push both tags, create the GitHub release
publish-release record desktop_record:
    #!/usr/bin/env bash
    set -euo pipefail
    named_arg="{{ root }}/scripts/named-arg"
    if [ -z "${AMX_CODESIGN_IDENTITY:-}" ]; then
        AMX_CODESIGN_IDENTITY="$(security find-identity -v -p codesigning |
            sed -n 's/^ *[0-9][0-9]*) \([0-9A-F]\{40\}\) "Developer ID Application: .*/\1/p' | head -n 1)"
    fi
    export AMX_CODESIGN_IDENTITY
    export AMX_NOTARY_PROFILE="${AMX_NOTARY_PROFILE:-agentmux-notary}"
    "{{ root }}/scripts/publish-release" publish "{{ root }}" \
        "$("$named_arg" record "{{ record }}")" "$("$named_arg" desktop_record "{{ desktop_record }}")"

# Bump version in cmd/root.go (e.g. just bump 0.4.0)
bump version:
    @perl -pi -e 's/const version = ".*"/const version = "{{version}}"/' cmd/root.go
    @grep 'const version' cmd/root.go
