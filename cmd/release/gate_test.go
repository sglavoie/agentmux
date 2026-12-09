package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/release"
)

// The gate's behaviour is tested in internal/release against a stand-in world.
// What is left to guard here is the surface: the command must stay hidden and
// registered, its flags are what `just paired-release-gate` types, and the
// recipes the gate leans on must keep the properties that make their results
// mean anything.

// TestReleaseGateJSONSurfaceIsVersioned records the deliberate exception:
// release-gate emits the evidence record directly rather than the shared
// schema-v1 envelope, for the same reason doctor and the debug report families
// do -- the record is the artifact, and wrapping it would put a second,
// unrelated version number in front of the one that governs it.
func TestReleaseGateJSONSurfaceIsVersioned(t *testing.T) {
	if releaseGateCmd.Flags().Lookup("json") == nil {
		t.Fatal("release-gate does not declare --json")
	}
	if release.SchemaVersion != 2 {
		t.Errorf("unexpected release evidence schema version %d", release.SchemaVersion)
	}
	if release.SigningNamespace != "agentmux-asl-release" {
		t.Errorf("signing namespace = %q; it is a verification contract and cannot drift", release.SigningNamespace)
	}
}

// justfileParameterizedRecipe extracts a recipe body by name, tolerating a
// parameter list after the name. The shared helper in justfile_deploy_test.go
// anchors on `name:`, which parameterized recipes do not match.
func justfileParameterizedRecipe(t *testing.T, justfile, name string) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `[^:\n]*:.*$`)
	loc := re.FindStringIndex(justfile)
	if loc == nil {
		t.Fatalf("Justfile has no %q recipe", name)
	}
	rest := justfile[loc[1]:]
	for i, line := range strings.Split(rest, "\n") {
		if i == 0 {
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			return rest[:strings.Index(rest, line)]
		}
	}
	return rest
}

// TestJustCrashRestartCannotPassWithoutRunning guards the failure mode a
// pattern-driven gate has by default: `go test -run` exits 0 when the pattern
// matches nothing, so a renamed scenario turns the gate into a green step that
// checked nothing.
func TestJustCrashRestartCannotPassWithoutRunning(t *testing.T) {
	justfile := readJustfile(t)
	recipe := justfileParameterizedRecipe(t, justfile, "crash-restart")

	if !strings.Contains(recipe, "no tests to run") {
		t.Error("crash-restart does not detect go test's empty-pattern message")
	}
	if !strings.Contains(recipe, "--- PASS") {
		t.Error("crash-restart does not count the scenarios that actually ran")
	}
	// The count it holds them to is the pattern's own, not a number written
	// down beside it that goes stale when a scenario is added.
	if !strings.Contains(recipe, "go test -list '{{ crash_restart_scenarios }}'") {
		t.Error("crash-restart does not derive its expected count from its -run pattern")
	}
	if !strings.Contains(recipe, "-race") {
		t.Error("crash-restart must run the fault and restart scenarios under the race detector")
	}
	if !strings.Contains(justfile, "crash_restart_scenarios :=") {
		t.Fatal("Justfile has no crash_restart_scenarios pattern")
	}
	// The pattern must name the restart-equivalence scenarios, not only the
	// fault injections: a crash gate that never replays a restart is a fault
	// gate with a misleading name.
	for _, want := range []string{"TestFault", "RestartEquivalence", "SurvivesRestart"} {
		if !strings.Contains(justfile, want) {
			t.Errorf("crash_restart_scenarios does not cover %q", want)
		}
	}
}

// TestJustCockpitSmokeFailsRatherThanSkips is the property that makes the
// smoke's result mean something. A smoke that passes because tmux was absent
// is worse than no smoke: it reports a boundary as exercised that was never
// touched.
func TestJustCockpitSmokeFailsRatherThanSkips(t *testing.T) {
	recipe := justfileRecipeClosure(t, readJustfile(t), "cockpit-smoke")

	for _, want := range []string{
		"{{ prefix_bin }}/amx",    // the installed amx, not a build
		"backend status --check",  // the tmux amx would start agents on is usable
		"new-session -d",          // a real tmux round trip
		`-S "$socket"`,            // on a socket of its own, never the private server's
		"ready: true",             // the real daemon, not just a reachable socket
		"export-events",           // the daemon answers for the sessions it holds
		"doctor --strict",         // invariants hold on the installed pair
		"config asl-sync --check", // the ASL pairing preflight, writing nothing
	} {
		if !strings.Contains(recipe, want) {
			t.Errorf("cockpit-smoke does not exercise %q:\n%s", want, recipe)
		}
	}
	for _, absent := range []string{"exit 0", "skip"} {
		if strings.Contains(recipe, absent) {
			t.Errorf("cockpit-smoke contains %q; it must fail rather than skip:\n%s", absent, recipe)
		}
	}
	// Read-only over the operator's live installation.
	for _, mutation := range []string{"session launch", "worktree remove", "config init", "daemon stop", "backend stop", "amx send", "kill-session"} {
		if strings.Contains(recipe, mutation) {
			t.Errorf("cockpit-smoke runs %q; the smoke must observe, not mutate", mutation)
		}
	}
	// Every tmux it runs names the smoke's own socket, so the server holding
	// the operator's agents is never the one started, listed, or killed.
	for _, line := range strings.Split(recipe, "\n") {
		if strings.Contains(line, `"$tmux_bin" -`) && !strings.Contains(line, `"$tmux_bin" -S "$socket"`) {
			t.Errorf("cockpit-smoke runs tmux outside its own socket: %s", strings.TrimSpace(line))
		}
	}
}

// TestJustOverseerIntegrationFailsRatherThanSkips is the same property as the
// cockpit smoke's, for the gate that judges the installed *pair*. The suite it
// runs skips itself when there is no installed pair, because a checkout is a
// legitimate place to have none; this recipe is the caller that says there is
// supposed to be one, so the skip has to become a failure here or the step is a
// green report about two programs nobody checked against each other.
func TestJustOverseerIntegrationFailsRatherThanSkips(t *testing.T) {
	recipe := justfileRecipeClosure(t, readJustfile(t), "overseer-integration")

	for _, want := range []string{
		"AMX_ASL_OVERSEER_SMOKE=1",             // the suite's skip becomes a failure
		"AMX_INSTALLED_BINARY=",                // and it judges the installed binary
		"{{ prefix_bin }}/amx",                 // which is the installed one, not a build
		"tests.test_asl_overseer_paired_smoke", // the paired smoke suite itself
		`scripts/named-arg" asl_root`,          // `just` hands key=value positionally
		"command -v asl",                       // the ASL half is the one on PATH
	} {
		if !strings.Contains(recipe, want) {
			t.Errorf("overseer-integration does not exercise %q:\n%s", want, recipe)
		}
	}
	// Every failure path must be a nonzero exit. A recipe that shrugged at a
	// missing half would report a compatible pair it never assembled.
	for _, absent := range []string{"exit 0", "|| true", "skip"} {
		if strings.Contains(recipe, absent) {
			t.Errorf("overseer-integration contains %q; it must fail rather than skip:\n%s", absent, recipe)
		}
	}
}

// TestOverseerIntegrationSmokesBeforeTheCockpit pins the smoke phase's internal
// order. The overseer smoke needs only the two installed programs; the cockpit
// smoke needs a real tmux and the restarted daemon. Running the step that
// depends on the machine last is what lets an earlier failure be reported as a
// real regression rather than as the machine being wrong.
func TestOverseerIntegrationSmokesBeforeTheCockpit(t *testing.T) {
	steps := release.Plan("/amx", "/asl")

	overseer, cockpit := -1, -1
	for i, step := range steps {
		switch step.Name {
		case "overseer-integration":
			overseer = i
		case "cockpit-smoke":
			cockpit = i
		}
	}
	if overseer < 0 {
		t.Fatal("plan has no overseer-integration step")
	}
	if cockpit < 0 {
		t.Fatal("plan has no cockpit-smoke step")
	}
	if overseer > cockpit {
		t.Errorf("overseer-integration runs at %d, after cockpit-smoke at %d", overseer, cockpit)
	}
	if steps[overseer].Phase != release.PhaseSmoke {
		t.Errorf("overseer-integration is in phase %q, not %q", steps[overseer].Phase, release.PhaseSmoke)
	}
	// The checkout has to reach the recipe, or the gate smokes some other
	// pair -- or none, if nothing is installed where it looked.
	if got := strings.Join(steps[overseer].Argv, " "); !strings.Contains(got, "asl_root=/asl") {
		t.Errorf("overseer-integration argv = %q; it does not carry the ASL checkout", got)
	}
}

// TestJustPairedReleaseGatePassesTheCheckoutThrough covers the one thing the
// recipe itself owns: `just` hands `key=value` after a recipe name to the
// recipe positionally, so the prefixes have to be stripped or the gate is
// pointed at a directory named "asl_root=...".
func TestJustPairedReleaseGatePassesTheCheckoutThrough(t *testing.T) {
	recipe := justfileParameterizedRecipe(t, readJustfile(t), "paired-release-gate")

	for _, want := range []string{
		`"$named_arg" asl_root`,
		`"$named_arg" signing_key`,
		`"$named_arg" tag`,
		"release-gate",
		"--asl-root",
		"--signing-key",
	} {
		if !strings.Contains(recipe, want) {
			t.Errorf("paired-release-gate recipe missing %q:\n%s", want, recipe)
		}
	}
	// An omitted signing key must be loud. An unsigned record looks exactly
	// like a signed one to anyone who does not check.
	if !strings.Contains(recipe, "unsigned") {
		t.Errorf("paired-release-gate does not warn when no signing key is given:\n%s", recipe)
	}
	// A caller who passes only signing_key must not have it read as a checkout.
	if !strings.Contains(recipe, "signing_key=*") {
		t.Errorf("paired-release-gate does not reject a misplaced signing_key argument:\n%s", recipe)
	}
}

// TestJustPairedReleaseGateRefusesTagWithoutSigningKey is the recipe half of the
// invariant `release.TestTaggingRequiresSigningKey` pins in the library: the
// pair tags are the durable claim that a release happened, so a rehearsal must
// not be able to write them. The gate refuses the combination itself; the recipe
// refuses it first, before the Go toolchain is even started, because this is the
// one operator mistake whose cost is a tag that cannot be un-pushed.
func TestJustPairedReleaseGateRefusesTagWithoutSigningKey(t *testing.T) {
	recipe := justfileParameterizedRecipe(t, readJustfile(t), "paired-release-gate")

	// The tag decision has to be made before the signing decision, or the
	// refusal cannot see that tagging was asked for.
	if !strings.Contains(recipe, "tag_requested") {
		t.Errorf("paired-release-gate does not decide tagging before it decides signing:\n%s", recipe)
	}
	if !strings.Contains(recipe, "tag=yes requires signing_key") {
		t.Errorf("paired-release-gate does not refuse tag=yes without a signing key:\n%s", recipe)
	}
	// `just` fills the parameters positionally, so `asl_root=… tag=yes` lands
	// "tag=yes" in the signing_key slot. Left alone that is the worst outcome
	// available: the tag request is silently dropped and the run is refused for
	// an unreadable key instead.
	if !strings.Contains(recipe, "asl_root=*|tag=*") {
		t.Errorf("paired-release-gate does not reject a tag= argument in the signing_key slot:\n%s", recipe)
	}
	// The refusal must precede the invocation, not annotate it.
	refusal := strings.Index(recipe, "tag=yes requires signing_key")
	invocation := strings.Index(recipe, "go run .")
	if invocation < 0 {
		t.Fatalf("paired-release-gate no longer invokes the gate:\n%s", recipe)
	}
	if refusal > invocation {
		t.Errorf("paired-release-gate refuses an unsigned tagging run only after invoking the gate:\n%s", recipe)
	}
	// And the library must agree, so the recipe is a courtesy rather than the
	// only thing standing between a rehearsal and a release tag.
	if !strings.Contains(release.ErrUnsignedTag.Error(), "signing key") {
		t.Errorf("release.ErrUnsignedTag = %v; the recipe mirrors a refusal that no longer names the prerequisite", release.ErrUnsignedTag)
	}
}

// TestReleaseEvidenceDefaultsUnderTheDataDirectory keeps release records beside
// the caches, handoffs, and worktrees rather than in a location invented for
// this feature.
func TestReleaseEvidenceDefaultsUnderTheDataDirectory(t *testing.T) {
	dir, err := release.DefaultEvidenceDir()
	if err != nil {
		t.Fatalf("default evidence dir: %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home dir: %v", err)
	}
	want := filepath.Join(home, ".local", "share", "agent-mux", "release-evidence")
	if dir != want {
		t.Errorf("default evidence dir = %q, want %q", dir, want)
	}
}

// TestJustReleasePublishesOnlyAfterTheGateTags keeps the one-step release a
// wrapper around the two gates rather than a release procedure of its own: it
// requires a signing key, preflights before either gate so an unpushed main
// fails in seconds, runs paired-release-gate with tagging on, then the desktop
// gate requiring notarization, and publishes the records those runs wrote, in
// that order.
func TestJustReleasePublishesOnlyAfterTheGateTags(t *testing.T) {
	justfile := readJustfile(t)
	recipe := justfileParameterizedRecipe(t, justfile, "release")

	if strings.Contains(recipe, `signing_key=""`) {
		t.Errorf("release lets the signing key default to empty; an unsigned run has nothing to publish:\n%s", recipe)
	}
	order := []string{
		`publish" preflight`,
		`paired-release-gate "$asl_root" "$signing_key" yes`,
		`mac-release-gate --notarized --signing-key "$signing_key"`,
		`publish" publish "{{ root }}" "$record" "$desktop"`,
	}
	last := -1
	for _, want := range order {
		at := strings.Index(recipe, want)
		if at < 0 {
			t.Fatalf("release recipe missing %q:\n%s", want, recipe)
		}
		if at < last {
			t.Errorf("release recipe runs %q out of order (want %q):\n%s", want, order, recipe)
		}
		last = at
	}
	if publish := justfileParameterizedRecipe(t, justfile, "publish-release"); strings.Contains(publish, "release-gate") {
		t.Errorf("publish-release reaches a gate; it publishes records that already exist:\n%s", publish)
	}
}

// TestPublishReleaseRefusesAnythingButSignedPasses runs the publish half against
// records the gates can write but that are not releases. Each refusal has to
// come before the script touches Git, GitHub, or Apple: the gh, git, codesign,
// and xcrun on PATH fail loudly, so reaching one fails differently from the
// refusal the case expects.
func TestPublishReleaseRefusesAnythingButSignedPasses(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "publish-release"))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	for _, tool := range []string{"jq", "ssh-keygen"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"gh", "git", "codesign", "xcrun"} {
		stub := "#!/bin/sh\necho " + tool + " was reached >&2\nexit 99\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	key := filepath.Join(t.TempDir(), "key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	sign := func(t *testing.T, path, namespace string) {
		t.Helper()
		if out, err := exec.Command("ssh-keygen", "-q", "-Y", "sign", "-f", key, "-n", namespace, path).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen -Y sign: %v\n%s", err, out)
		}
	}
	const (
		pairNS    = "agentmux-asl-release"
		desktopNS = "agentmux-desktop-release"
		passed    = `{"result":"passed","signature":{"signed":true}}`
	)
	type record struct {
		body      string
		namespace string // "" leaves it without a signature; "junk" writes one that is not
	}
	for _, tc := range []struct {
		name          string
		pair, desktop record
		want          string
	}{
		{"failed", record{`{"result":"failed","signature":{"signed":true}}`, "junk"}, record{passed, desktopNS}, "is failed, not passed"},
		{"partial", record{`{"result":"partial","signature":{"signed":true}}`, "junk"}, record{passed, desktopNS}, "is partial, not passed"},
		{"unsigned", record{`{"result":"passed","signature":{"signed":false}}`, ""}, record{passed, desktopNS}, "unsigned: a rehearsal"},
		{"signature missing", record{passed, ""}, record{passed, desktopNS}, "no signature beside"},
		{"signature wrong", record{passed, "junk"}, record{passed, desktopNS}, "does not verify"},
		{"desktop failed", record{passed, pairNS}, record{`{"result":"pending","signature":{"signed":true}}`, desktopNS}, "is pending, not passed"},
		{"desktop unsigned", record{passed, pairNS}, record{`{"result":"passed","signature":{"signed":false}}`, ""}, "unsigned: a rehearsal"},
		{"desktop signed as a pair", record{passed, pairNS}, record{passed, pairNS}, "under " + desktopNS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			paths := []string{filepath.Join(dir, "amx-asl-1.test.json"), filepath.Join(dir, "amx-desktop-1.test.json")}
			for i, r := range []record{tc.pair, tc.desktop} {
				if err := os.WriteFile(paths[i], []byte(r.body), 0o644); err != nil {
					t.Fatal(err)
				}
				switch r.namespace {
				case "":
				case "junk":
					if err := os.WriteFile(paths[i]+".sig", []byte("not a signature"), 0o644); err != nil {
						t.Fatal(err)
					}
				default:
					sign(t, paths[i], r.namespace)
				}
			}
			cmd := exec.Command(script, "publish", dir, paths[0], paths[1])
			cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
				"AMX_CODESIGN_IDENTITY=Developer ID Application: Test", "AMX_NOTARY_PROFILE=test")
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("publish-release accepted a %s record:\n%s", tc.name, out)
			}
			if !strings.Contains(string(out), tc.want) || strings.Contains(string(out), "was reached") {
				t.Errorf("publish-release on a %s record said %q, want %q before reaching any tool", tc.name, out, tc.want)
			}
		})
	}
}
