package debug

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/sglavoie/agentmux/internal/aslbridge"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/debugger"
	"github.com/sglavoie/agentmux/internal/screenstate"
)

func writeDoctorNotificationCapability(out io.Writer, capability *protocol.NotificationCapability, addFinding func(string, string, string, ...any)) error {
	if capability == nil {
		cfg, err := doctorLoadConfig()
		if err != nil {
			if _, writeErr := fmt.Fprintf(out, "notifications: unknown (older daemon; config unavailable: %s)\n", err); writeErr != nil {
				return writeErr
			}
			addFinding(severityWarning, "notifications_unknown", "notification capability is unreported and config cannot be loaded: %s", err)
			return nil
		}
		if _, err := fmt.Fprintln(out, "notifications: unknown (older daemon; restart required)"); err != nil {
			return err
		}
		if cfg.Defaults.Notifications.AnyEnabled() {
			addFinding(severityFailure, "notifications_unreported", "running daemon does not report notification capability; restart it before relying on click-to-focus")
		}
		return nil
	}

	state := "unavailable"
	if !capability.Enabled {
		state = "disabled"
	} else if capability.Available && capability.Interactive {
		state = "ready"
	}
	detail := capability.Backend
	if capability.Version != "" {
		detail += " " + capability.Version
	}
	if capability.Executable != "" {
		detail += " at " + capability.Executable
	}
	if capability.Reason != "" && capability.Reason != "disabled" {
		detail += "; " + capability.Reason
	}
	if _, err := fmt.Fprintf(out, "notifications: %s (%s)\n", state, detail); err != nil {
		return err
	}
	if capability.Enabled && (!capability.Available || !capability.Interactive) {
		addFinding(severityFailure, "notifications_unavailable", "interactive notifications are enabled but unavailable: %s", capability.Reason)
	}
	return nil
}

// checkScreenPatternOverrideInvalid is the stable identifier for a screen
// pattern override the daemon could not use. It is WARNING severity on
// purpose: the daemon kept classifying with the embedded default, so this is
// degraded-but-working and must not trip `--strict` on its own. That severity
// choice is also why this identifier required no doctorReportSchemaVersion bump
// of its own — see the policy comment on that constant, which bumps for new
// failure identifiers because a strict consumer treats an unknown failure as
// fatal.
const checkScreenPatternOverrideInvalid = "screenstate_override_invalid"

// writeScreenPatternSources lists each pattern set with where it was loaded
// from. Anything that is not the embedded default is a file on disk, so its
// path is printed: "override" alone would leave the operator hunting for which
// file is in force.
func writeScreenPatternSources(out io.Writer, names []string, sources map[string]string) error {
	if _, err := fmt.Fprintln(out, "screen patterns:"); err != nil {
		return err
	}
	for _, name := range names {
		source := sources[name]
		if source == screenstate.SourceEmbedded {
			if _, err := fmt.Fprintf(out, "- %s: embedded\n", name); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(out, "- %s: override (%s)\n", name, source); err != nil {
			return err
		}
	}
	return nil
}

// writeDoctorScreenPatterns reports which UI-copy pattern set the classifier is
// actually running per pattern set, and raises a warning for any override the
// daemon declined. The active source matters on its own: a stale override that
// still parses is the most likely explanation for a classifier that silently
// stopped matching, and it is invisible everywhere else.
//
// A pattern set's name is not always a harness — internal/contextlimit owns one
// under the name "contextlimit" — so this reports "pattern sets" rather than
// claiming each name is a harness.
func writeDoctorScreenPatterns(out io.Writer, patterns *protocol.ScreenPatternsSnapshot, addFinding func(string, string, string, ...any)) error {
	if patterns == nil {
		_, err := fmt.Fprintln(out, "screen patterns: unreported (older daemon; restart required)")
		return err
	}
	if len(patterns.Sources) == 0 {
		if _, err := fmt.Fprintln(out, "screen patterns: none installed"); err != nil {
			return err
		}
	} else {
		names := make([]string, 0, len(patterns.Sources))
		for name := range patterns.Sources {
			names = append(names, name)
		}
		sort.Strings(names)
		allEmbedded := true
		for _, name := range names {
			allEmbedded = allEmbedded && patterns.Sources[name] == screenstate.SourceEmbedded
		}
		// The usual case says so in one line; a list is only worth its lines
		// when an override makes the sets differ.
		if allEmbedded {
			if _, err := fmt.Fprintf(out, "screen patterns: embedded (%s)\n", strings.Join(names, ", ")); err != nil {
				return err
			}
		} else if err := writeScreenPatternSources(out, names, patterns.Sources); err != nil {
			return err
		}
	}
	for _, warning := range patterns.Warnings {
		// override_applied is not a problem — it is the source line above, said
		// again as an event. Every other kind means the daemon fell back to the
		// embedded copy for a reason the operator needs to fix.
		if warning.Kind == string(screenstate.WarnOverrideApplied) {
			continue
		}
		detail := warning.Kind
		if warning.Harness != "" {
			detail += " for " + warning.Harness
		}
		if warning.Path != "" {
			detail += " at " + warning.Path
		}
		if warning.Detail != "" {
			detail += ": " + warning.Detail
		}
		if _, err := fmt.Fprintf(out, "- pattern load warning: %s\n", detail); err != nil {
			return err
		}
		addFinding(severityWarning, checkScreenPatternOverrideInvalid,
			"screen pattern override was not applied; embedded patterns are in force (%s)", detail)
	}
	return nil
}

// writeDoctorASLCapability reports the optional agent-session-loop
// integration. An absent or unavailable bridge is a failure only when the
// operator required it: in auto mode a missing ASL is a supported
// configuration, not a health problem.
func writeDoctorASLCapability(out io.Writer, status *aslbridge.Status, addFinding func(string, string, string, ...any)) error {
	if status == nil {
		if _, err := fmt.Fprintln(out, "asl: unreported (older daemon)"); err != nil {
			return err
		}
		return nil
	}
	if _, err := fmt.Fprintf(out, "asl: %s\n", ASLStatusLine(status)); err != nil {
		return err
	}
	switch {
	case !status.Available && status.Reason == aslbridge.ReasonStarting:
		// The daemon has only just started the bridge. Calling that a failure
		// would fail the doctor run every restart is followed by.
		addFinding(severityWarning, "asl_starting", "asl integration is still starting (no handshake yet); run `amx doctor` again in a few seconds")
	case status.Mode == string(aslbridge.ModeRequired) && !status.Available:
		addFinding(severityFailure, "asl_unavailable", "asl integration is required but unavailable: %s", status.Reason)
	}
	if status.Available && !status.MutationsEnabled {
		addFinding(severityWarning, "asl_read_only", "asl integration is connected but actions are disabled pending a fresh snapshot")
	}
	return nil
}

func writeDoctorNativeLogs(out io.Writer, reportWarning func(string, ...any)) error {
	cfg, err := doctorLoadConfig()
	if err != nil {
		if _, writeErr := fmt.Fprintf(out, "native logs: config unavailable (%s)\n", err); writeErr != nil {
			return writeErr
		}
		reportWarning("native logging status unavailable: %s", err)
		return nil
	}
	policy := cfg.Defaults.Diagnostics
	if !policy.NativeLoggingValue() {
		_, err := fmt.Fprintln(out, "native logs: disabled by defaults.diagnostics.native_logging")
		return err
	}
	paths, err := doctorDiagnosticPaths()
	if err != nil {
		if _, writeErr := fmt.Fprintf(out, "native logs: state path unavailable (%s)\n", err); writeErr != nil {
			return writeErr
		}
		reportWarning("native logging state path unavailable: %s", err)
		return nil
	}
	native := debugger.InspectNative(paths, policy, doctorNow())
	if native.Error != "" {
		if _, writeErr := fmt.Fprintf(out, "native logs: unavailable (%s)\n", native.Error); writeErr != nil {
			return writeErr
		}
		reportWarning("native log storage cannot be inspected: %s", native.Error)
		return nil
	}
	if _, err := fmt.Fprintf(out, "native logs: %s (%s across %d launches; %d active)\n",
		paths.NativeDir, formatDoctorBytes(native.Storage.TotalBytes), native.Storage.Launches, native.Storage.ActiveLaunches); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "native privacy: raw local logs; managed directories are 0700 and files are created with umask 077; bundles redact them"); err != nil {
		return err
	}

	if native.Storage.ActiveExcessBytes > 0 {
		reportWarning("active native log writers exceed per-launch targets by %s; pruning is deferred until exit", formatDoctorBytes(native.Storage.ActiveExcessBytes))
	}
	if native.Storage.ExcessBytes > 0 {
		reportWarning("native log storage exceeds the aggregate target by %s; active launches remain protected", formatDoctorBytes(native.Storage.ExcessBytes))
	}
	if len(native.Storage.Errors) > 0 {
		reportWarning("native log storage has %d unreadable or unexpected entries", len(native.Storage.Errors))
	}
	return nil
}

func formatDoctorBytes(value int64) string {
	const mib = int64(1 << 20)
	if value < mib {
		return fmt.Sprintf("%d B", value)
	}
	return fmt.Sprintf("%.1f MiB", float64(value)/float64(mib))
}

// writeDoctorFindings renders the structured findings grouped by severity.
// The headings are the JSON severities (failure is "health failures"). The
// ASL integration findings are left out: the integration section above
// already printed each one with its remediation, and the verdict still
// counts them.
func writeDoctorFindings(out io.Writer, findings []doctorFinding, verbose bool) error {
	shown := make([]doctorFinding, 0, len(findings))
	for _, finding := range findings {
		if !aslIntegrationFinding(finding.Check) {
			shown = append(shown, finding)
		}
	}
	for _, group := range []struct {
		severity string
		heading  string
	}{
		{severityFailure, "health failures:"},
		{severityWarning, "warnings:"},
		{severityInfo, "info:"},
	} {
		if countFindings(shown, group.severity) == 0 {
			continue
		}
		if _, err := fmt.Fprintln(out, group.heading); err != nil {
			return err
		}
		entries := doctorFindingEntries(shown, group.severity)
		if !verbose {
			entries = summarizeClosedTombstones(entries, shown, group.severity)
		}
		for _, entry := range entries {
			if _, err := fmt.Fprintln(out, entry.line); err != nil {
				return err
			}
			if entry.remediation != "" {
				if _, err := fmt.Fprintln(out, entry.remediation); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// aslIntegrationFinding reports whether check is raised by the ASL
// integration section, which prints it itself.
func aslIntegrationFinding(check string) bool {
	for _, finding := range aslDimensionFinding {
		if check == finding {
			return true
		}
	}
	return false
}

// doctorVerdict is the closing line of the text report. Its warning count is
// the number of warning lines printed above rather than the number of
// findings, because per-profile hook findings share one line and the total
// should match what the operator just read.
func doctorVerdict(findings []doctorFinding) string {
	if countFindings(findings, severityFailure) > 0 {
		return "overall: issues detected"
	}
	switch warnings := len(doctorFindingLines(findings, severityWarning)); warnings {
	case 0:
		return "overall: clean"
	case 1:
		return "overall: ok (1 warning)"
	default:
		return fmt.Sprintf("overall: ok (%d warnings)", warnings)
	}
}

// doctorFindingLines renders one severity's findings as text. Per-profile
// hook findings that differ only in the profile they name — every profile of
// one harness behind the same CLI version — share one line listing the
// profiles, so a harness upgrade reads as one finding rather than one per
// profile. The structured findings are untouched: JSON consumers still get
// one per profile.
func doctorFindingLines(findings []doctorFinding, severity string) []string {
	entries := doctorFindingEntries(findings, severity)
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		lines = append(lines, entry.line)
	}
	return lines
}

// doctorFindingEntry is one finding line of the text report and the
// remediation line printed under it ("" for none). A grouped hook line keeps
// the remediation of its first finding: the group shares one detail, and so
// one remedy.
type doctorFindingEntry struct {
	line        string
	remediation string
}

func doctorFindingEntries(findings []doctorFinding, severity string) []doctorFindingEntry {
	const hooksPrefix = "hooks for "
	infixes := map[string]string{"hooks": " require attention: ", "hooks_unverified": " are unverified: ", "hooks_contract_ahead": " are ahead of the verified contract: ", "hooks_unused": " are not in use: "}
	var lines []doctorFindingEntry
	groupLine := map[string]int{}
	groupProfiles := map[string][]string{}
	for _, finding := range findings {
		if finding.Severity != severity {
			continue
		}
		if infix, grouped := infixes[finding.Check]; grouped && finding.WindowID == 0 && strings.HasPrefix(finding.Message, hooksPrefix) {
			if profile, detail, ok := strings.Cut(strings.TrimPrefix(finding.Message, hooksPrefix), infix); ok {
				key := finding.Check + "\x00" + detail
				if index, seen := groupLine[key]; seen {
					groupProfiles[key] = append(groupProfiles[key], profile)
					lines[index].line = fmt.Sprintf("- [%s] %s%s%s%s", finding.Check, hooksPrefix, strings.Join(groupProfiles[key], ", "), infix, detail)
					continue
				}
				groupLine[key] = len(lines)
				groupProfiles[key] = []string{profile}
			}
		}
		location := ""
		if finding.WindowID != 0 {
			location = fmt.Sprintf("window %d: ", finding.WindowID)
		}
		lines = append(lines, doctorFindingEntry{
			line:        fmt.Sprintf("- [%s] %s%s", finding.Check, location, finding.Message),
			remediation: remediationLine(finding),
		})
	}
	return lines
}

// summarizeClosedTombstones replaces the per-window closed_tombstone notes
// with one line naming the windows. Every window closed since the daemon
// started leaves one, so after an ordinary day they would be the longest part
// of the report and the one an operator can do nothing about. The summary
// takes the place of the first of them; --verbose and the JSON findings keep
// one per window.
func summarizeClosedTombstones(lines []doctorFindingEntry, findings []doctorFinding, severity string) []doctorFindingEntry {
	var ids []string
	for _, finding := range findings {
		if finding.Severity == severity && finding.Check == checkClosedTombstone && finding.WindowID != 0 {
			ids = append(ids, strconv.Itoa(finding.WindowID))
		}
	}
	if len(ids) == 0 {
		return lines
	}
	prefix := "- [" + checkClosedTombstone + "] "
	noun := "closed windows"
	if len(ids) == 1 {
		noun = "closed window"
	}
	summary := fmt.Sprintf("%s%d %s (%s) retained for post-mortem export; `amx doctor --verbose` lists them",
		prefix, len(ids), noun, strings.Join(ids, ", "))
	kept := make([]doctorFindingEntry, 0, len(lines)-len(ids)+1)
	for _, line := range lines {
		if !strings.HasPrefix(line.line, prefix) {
			kept = append(kept, line)
		} else if summary != "" {
			kept = append(kept, doctorFindingEntry{line: summary})
			summary = ""
		}
	}
	return kept
}
