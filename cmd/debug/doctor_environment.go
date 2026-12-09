package debug

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/buildinfo"
	"github.com/sglavoie/agentmux/internal/cli"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/debugger"
	"github.com/sglavoie/agentmux/internal/hooks"
)

// writeDoctorProjectDirectories reports configured projects whose directory
// is gone. A missing directory is a warning rather than a failure: the
// project cannot launch, but nothing the daemon renders depends on it, and a
// directory on an unmounted volume may come back. An unreadable config is
// left to the hooks check, which already reports it.
func writeDoctorProjectDirectories(out io.Writer, reportMissing func(string, ...any)) error {
	cfg, err := doctorLoadConfig()
	if err != nil || cfg == nil {
		return nil
	}
	// Archived projects are neither judged nor counted as configured: they
	// are kept for later and offered nowhere, so a gone checkout is expected.
	problems := config.ProjectDirectoryProblems(cfg.Projects)
	active := len(config.ActiveProjects(cfg.Projects))
	// With archived projects in the file, the count says "active" so that
	// "28 active, 12 archived" is not read as 12 of the 28.
	archived := ""
	counted := fmt.Sprintf("%d configured", active)
	if n := config.ArchivedCount(cfg.Projects); n > 0 {
		archived = fmt.Sprintf(", %d archived", n)
		counted = fmt.Sprintf("%d active, %d archived", active, n)
	}
	if len(problems) == 0 {
		_, err := fmt.Fprintf(out, "projects: ok (%s)\n", counted)
		return err
	}
	if _, err := fmt.Fprintf(out, "projects: %d of %d have an unusable directory%s\n", len(problems), active, archived); err != nil {
		return err
	}
	noun := "projects have"
	if len(problems) == 1 {
		noun = "project has"
	}
	reportMissing("%d configured %s an unusable directory; run `amx project list --missing` to list them, and fix them or set `archived = true` on the ones to keep", len(problems), noun)
	return nil
}

// writeDoctorSharedHomes notes every home directory that several profiles of
// one harness read. Sharing a home is a legitimate way to launch one account
// under several colors or argument sets, so this is a note rather than a
// warning, but it explains what is otherwise surprising: each conversation in
// that home is listed under every one of those profiles, and a list row names
// one of them. An unreadable config is left to the hooks check.
func writeDoctorSharedHomes(reportNote func(string, ...any)) {
	cfg, err := doctorLoadConfig()
	if err != nil || cfg == nil {
		return
	}
	for _, shared := range sharedProfileHomes(cfg.Profiles) {
		reportNote("profiles %s share the %s home %s, so each of its sessions is listed under all of them",
			strings.Join(shared.profiles, ", "), shared.harness, cli.DisplayPath(shared.home))
	}
}

type sharedProfileHome struct {
	harness, home string
	profiles      []string
}

// sharedProfileHomes groups profiles by (harness, expanded home directory) and
// returns the groups holding more than one profile, in configuration order.
func sharedProfileHomes(profiles []config.Account) []sharedProfileHome {
	var groups []sharedProfileHome
	index := map[[2]string]int{}
	for _, profile := range profiles {
		key := [2]string{profile.EffectiveHarness(), filepath.Clean(config.ExpandTilde(profile.EffectiveHomeDir()))}
		if i, ok := index[key]; ok {
			groups[i].profiles = append(groups[i].profiles, profile.Name)
			continue
		}
		index[key] = len(groups)
		groups = append(groups, sharedProfileHome{harness: key[0], home: key[1], profiles: []string{profile.Name}})
	}
	shared := groups[:0]
	for _, group := range groups {
		if len(group.profiles) > 1 {
			shared = append(shared, group)
		}
	}
	return shared
}

// doctorExpectedBinary is the amx the hook and socket checks judge against:
// the installed amx on PATH whenever this doctor is some other file, as a
// freshly built ./amx in a checkout is (see hooks.ExpectedBinary). foreign
// reports that the two differ.
func doctorExpectedBinary() (running, expected string, foreign bool, err error) {
	running, err = doctorExecutable()
	if err != nil {
		return "", "", false, err
	}
	expected, foreign = hooks.ExpectedBinary(running, doctorLookPath)
	return running, expected, foreign, nil
}

// writeDoctorRunningBinary notes a doctor that is not the amx on PATH, as a
// freshly built ./amx in a checkout is not. The socket and hook checks judge
// the installation, so they look at the installed amx rather than at this
// build; the note names both binaries so the reader knows which one was
// judged. A PATH without amx, or a path either side cannot resolve, is left
// unremarked.
func writeDoctorRunningBinary(reportNote func(string, ...any)) {
	running, installed, foreign, err := doctorExpectedBinary()
	if err != nil || !foreign {
		return
	}
	reportNote("this doctor runs %s rather than the amx on PATH (%s); its socket and hook checks judge the installed amx, so hook files that name this build would read as drifted",
		cli.DisplayPath(running), cli.DisplayPath(installed))
}

// writeDoctorSocketStatus reports whether the daemon behind the socket is the
// installed amx. A daemon that reports a content hash is compared with the
// installed binary's own hash, which is the question "restart daemon" answers;
// modification times are only the fallback for a daemon that is not running
// or predates hashing, because a rebuild, a copy, or a touch moves them
// without changing which build is running.
func writeDoctorSocketStatus(out io.Writer, daemonBuild *buildinfo.Info, reportIssue func(string, ...any)) error {
	socketPath := doctorSocketPath()
	socketInfo, socketErr := doctorStat(socketPath)
	if socketErr != nil {
		_, err := fmt.Fprintf(out, "socket: unavailable (%s)\n", socketErr)
		reportIssue("daemon socket is unavailable: %s", socketErr)
		return err
	}

	_, binary, _, binaryErr := doctorExpectedBinary()
	if binaryErr != nil {
		_, err := fmt.Fprintf(out, "socket: %s (binary unavailable: %s)\n", socketPath, binaryErr)
		reportIssue("installed amx binary is unavailable: %s", binaryErr)
		return err
	}
	if daemonBuild != nil && daemonBuild.BinaryHash != "" {
		if installedHash := doctorHashFile(binary); installedHash != "" {
			state := "current"
			if installedHash != daemonBuild.BinaryHash {
				state = "daemon runs another build; restart daemon"
				reportIssue("the daemon is not running the installed amx at %s; run `amx daemon restart`", cli.DisplayPath(binary))
			}
			_, err := fmt.Fprintf(out, "socket: %s (%s)\n", socketPath, state)
			return err
		}
	}
	binaryInfo, binaryStatErr := doctorStat(binary)
	if binaryStatErr != nil {
		_, err := fmt.Fprintf(out, "socket: %s (binary mtime unavailable: %s)\n", socketPath, binaryStatErr)
		reportIssue("daemon binary mtime is unavailable: %s", binaryStatErr)
		return err
	}
	state := "current"
	if binaryInfo.ModTime().After(socketInfo.ModTime()) {
		state = "older than binary; restart daemon"
		reportIssue("daemon socket is older than the installed binary")
	}
	_, err := fmt.Fprintf(out, "socket: %s (%s)\n", socketPath, state)
	return err
}

// configFreshnessSlack absorbs the gap between a restart writing config (as
// `config asl-sync` does) and the new daemon recording its start.
const configFreshnessSlack = 2 * time.Second

func checkDoctorDaemonSettings(running map[string]string, uptime time.Duration, addFinding func(severity, check, format string, args ...any)) {
	cfg, err := doctorLoadConfig()
	if err != nil {
		return
	} // reported by the config check
	if changed, known := config.ChangedDaemonSettings(running, cfg.DaemonSettings()); known {
		if len(changed) > 0 {
			addFinding(severityWarning, "config_changed_since_daemon_start",
				"%s settings differ from the running daemon; run `amx daemon restart`, then `amx config daemon-status` to verify they were applied", strings.Join(changed, ", "))
		}
		return
	}
	checkDoctorConfigFreshness(uptime, addFinding)
}

// checkDoctorConfigFreshness warns when config.toml changed after the running
// daemon started. The daemon reads its configuration once, at startup, so an
// edit made since — a notification toggle, a stop-confirm delay, a pattern
// override — is not in effect, and nothing else says so. It is a warning, not
// a failure: plenty of edits (projects, launcher pins) only matter to the CLI
// and TUI, which read the file fresh. An unreadable config path is not this
// check's to report; the config checks elsewhere already do.
func checkDoctorConfigFreshness(uptime time.Duration, addFinding func(severity, check, format string, args ...any)) {
	if uptime <= 0 {
		return
	}
	modTime, err := doctorConfigModTime()
	if err != nil {
		return
	}
	started := doctorNow().Add(-uptime)
	if modTime.After(started.Add(configFreshnessSlack)) {
		addFinding(severityWarning, "config_changed_since_daemon_start",
			"config.toml changed %s after the daemon started; this daemon cannot compare effective settings, so daemon-side changes may need `amx daemon restart`",
			modTime.Sub(started).Round(time.Second))
	}
}

// writeDoctorHooks prints one line per profile's hooks. Without verbose,
// healthy profiles are counted on one line instead when there are several, so
// the profiles that need a look are the ones left standing on their own. A
// profile ahead of the verified contract is still healthy and counted: its
// line never said so, and the note it raises is a finding of its own.
func writeDoctorHooks(out io.Writer, verbose bool, daemonStartedAt time.Time, reportIssue func(string, ...any), reportUnverified func(string, ...any), reportNote func(string, ...any), reportUnused func(string, ...any), reportDelivery func(severity, format string, args ...any)) error {
	cfg, err := doctorLoadConfig()
	if err != nil {
		if _, writeErr := fmt.Fprintf(out, "hooks: config unavailable (%s)\n", err); writeErr != nil {
			return writeErr
		}
		reportIssue("hook status unavailable: %s", err)
		return nil
	}
	_, binary, _, err := doctorExpectedBinary()
	if err != nil {
		if _, writeErr := fmt.Fprintf(out, "hooks: binary unavailable (%s)\n", err); writeErr != nil {
			return writeErr
		}
		reportIssue("hook status binary unavailable: %s", err)
		return nil
	}
	now := doctorNow()
	report := debugger.InspectHooks(cfg, binary, now)
	if len(report.Profiles) == 0 {
		if _, err := fmt.Fprintln(out, "hooks: no configured profiles"); err != nil {
			return err
		}
	}
	if err := writeDoctorHookProfiles(out, report.Profiles, verbose, reportIssue, reportUnverified, reportNote, reportUnused); err != nil {
		return err
	}
	if failures := report.DeliveryFailures; failures != nil && failures.Count > 0 {
		summary := failures.Summary(now, daemonStartedAt)
		if _, err := fmt.Fprintf(out, "hooks: %s\n", summary); err != nil {
			return err
		}
		// Drops that all predate the running daemon are the restart gap the
		// hook client accepts by design, so they are worth knowing about and
		// not worth acting on.
		severity := severityWarning
		if failures.PredateDaemonStart(daemonStartedAt) {
			severity = severityInfo
		}
		reportDelivery(severity, "%s", summary)
	}
	if report.Error != "" {
		reportIssue("hook status errors: %s", report.Error)
	}
	return nil
}

// writeDoctorHookProfiles is writeDoctorHooks' per-profile half, separate so
// the summary rule can be exercised against any mix of verdicts.
func writeDoctorHookProfiles(out io.Writer, profiles []debugger.HookProfile, verbose bool, reportIssue func(string, ...any), reportUnverified func(string, ...any), reportNote func(string, ...any), reportUnused func(string, ...any)) error {
	quiet := func(status debugger.HookProfile) bool {
		return status.CheckError == "" && status.Verdict == debugger.VerdictHealthy && !status.Unused
	}
	summarized := 0
	if !verbose {
		for _, status := range profiles {
			if quiet(status) {
				summarized++
			}
		}
		if summarized < 2 {
			summarized = 0
		} else if _, err := fmt.Fprintf(out, "hooks: %d profiles in sync and active (--verbose lists each)\n", summarized); err != nil {
			return err
		}
	}
	for _, status := range profiles {
		if summarized > 0 && quiet(status) {
			continue
		}
		if status.CheckError != "" {
			if _, err := fmt.Fprintf(out, "hooks: %s (%s): error (%s)\n", status.Profile, status.Harness, status.CheckError); err != nil {
				return err
			}
			reportIssue("hooks for %s cannot be checked: %s", status.Profile, status.CheckError)
			continue
		}
		if status.Unused {
			// Healthy, but not "active": nothing has exercised these hooks, so
			// the summary count would claim more than doctor knows.
			if _, err := fmt.Fprintf(out, "hooks: %s (%s): in sync, not in use\n", status.Profile, status.Harness); err != nil {
				return err
			}
			reportUnused("hooks for %s are not in use: no configured project launches the profile and no hook event from it has been observed; remove the profile with `amx config edit` if it is not needed", status.Profile)
			continue
		}
		if _, err := fmt.Fprintf(out, "hooks: %s (%s): %s\n", status.Profile, status.Harness, doctorHookState(status.Sync, status.Activation)); err != nil {
			return err
		}
		switch status.Verdict {
		case debugger.VerdictFailure:
			reportIssue("hooks for %s require attention: %s", status.Profile, status.Detail())
		case debugger.VerdictWarning:
			reportUnverified("hooks for %s are unverified: %s", status.Profile, status.Detail())
		}
		if status.ContractAhead {
			reportNote("hooks for %s are ahead of the verified contract: CLI %s is newer than verified hook contract %s, and its hook events are arriving", status.Profile, status.CLIVersion, status.VerifiedCLIVersion)
		}
	}
	return nil
}

// doctorHookState is one profile's sync and activation in the words doctor's
// summary line uses, "in sync and active", rather than the raw enum pairs
// `debug status` prints for a reader who greps for them. The remedy is the
// finding's to name, not every line's.
func doctorHookState(sync hooks.SyncStatus, activation hooks.ActivationVerdict) string {
	syncWords := map[hooks.SyncStatus]string{
		hooks.SyncInSync:  "in sync",
		hooks.SyncDrifted: "drifted",
		hooks.SyncMissing: "not installed",
	}[sync]
	if syncWords == "" {
		syncWords = "sync " + string(sync)
	}
	activationWords := map[hooks.ActivationVerdict]string{
		hooks.ActivationHealthy:    "active",
		hooks.ActivationFailure:    "not active",
		hooks.ActivationUnverified: "activation unverified",
	}[activation]
	if activationWords == "" {
		activationWords = "activation " + string(activation)
	}
	if sync == hooks.SyncInSync && activation == hooks.ActivationHealthy {
		return "in sync and active"
	}
	return syncWords + ", " + activationWords
}

// suppressionSummary is the one-line form of the suppression counts: the
// total, and the reason behind more than half of it when one is, since that is
// usually the answer to "what were they" and saves a --verbose run.
func suppressionSummary(reasons []string, counts map[string]int, total int) string {
	if len(reasons) == 1 {
		return fmt.Sprintf("%d, all %s", total, reasons[0])
	}
	for _, reason := range reasons {
		if counts[reason]*2 > total {
			return fmt.Sprintf("%d across %d reasons, mostly %s (--verbose lists each)", total, len(reasons), reason)
		}
	}
	return fmt.Sprintf("%d across %d reasons (--verbose lists each)", total, len(reasons))
}

// writeDoctorSuppressions reports how many events the daemon suppressed in
// the trailing window. Suppression is the reducer working as designed, so the
// ordinary report gives one total; the per-reason breakdown is for whoever is
// debugging delivery and is printed under --verbose.
func writeDoctorSuppressions(out io.Writer, snapshot protocol.EventsExport, now time.Time, verbose bool) error {
	cutoff := now.Add(-doctorSuppressionWindow).Unix()
	counts := make(map[string]int)
	for _, events := range snapshot.EventsByWindow {
		for _, event := range events {
			if event.At >= cutoff && event.Suppressed && event.SuppressionReason != "" {
				counts[event.SuppressionReason]++
			}
		}
	}
	if len(counts) == 0 {
		_, err := fmt.Fprintf(out, "recent suppressions (last %s): none\n", doctorSuppressionWindow)
		return err
	}
	reasons := make([]string, 0, len(counts))
	total := 0
	for reason, count := range counts {
		reasons = append(reasons, reason)
		total += count
	}
	sort.Strings(reasons)
	if !verbose {
		_, err := fmt.Fprintf(out, "recent suppressions (last %s): %s\n", doctorSuppressionWindow, suppressionSummary(reasons, counts, total))
		return err
	}
	if _, err := fmt.Fprintf(out, "recent suppressions (last %s):\n", doctorSuppressionWindow); err != nil {
		return err
	}
	for _, reason := range reasons {
		if _, err := fmt.Fprintf(out, "- %s: %d\n", reason, counts[reason]); err != nil {
			return err
		}
	}
	return nil
}
