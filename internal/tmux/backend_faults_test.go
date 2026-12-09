package tmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/backend"
)

func TestServerDisappearance(t *testing.T) {
	f := newFixture(t, Options{})
	l := f.launch(t, "before", echoArgv("before-marker"), nil)
	f.waitFor(t, "before", func(backend.Pane) bool { return true })
	before, err := f.server.Instance()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(f.tmux(t, "display-message", "-p", "#{pid}"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("server %d survived SIGKILL", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(f.server.Socket()); err != nil {
		t.Fatalf("expected a stale socket after SIGKILL: %v", err)
	}

	panes, err := f.backend.Discover()
	if err != nil || len(panes) != 0 {
		t.Fatalf("Discover after server death = %+v, %v; want no panes and no error", panes, err)
	}
	if _, err := f.server.Instance(); !errors.Is(err, ErrServerNotRunning) {
		t.Errorf("Instance err = %v, want ErrServerNotRunning", err)
	}
	ops := map[string]error{
		"Close":       f.backend.Close(l.Group),
		"SetMetadata": f.backend.SetMetadata(l.Pane, map[string]string{"amx_project": "x"}),
		"SetTitle":    f.backend.SetTitle(l.Group, "x"),
	}
	_, ops["Capture"] = f.backend.Capture(l.Pane, backend.ExtentScreen)
	for name, err := range ops {
		if !errors.Is(err, ErrServerNotRunning) {
			t.Errorf("%s after server death err = %v, want ErrServerNotRunning", name, err)
		}
	}

	// The next launch replaces the stale socket with a new generation.
	after := f.launch(t, "after", echoArgv("after-marker"), nil)
	f.waitFor(t, "after", func(backend.Pane) bool { return true })
	if after.Instance.Generation == before.Generation || after.Instance.Address != before.Address {
		t.Errorf("restarted server instance %+v, before %+v; want same address, new generation", after.Instance, before)
	}
	panes, _ = f.backend.Discover()
	for _, p := range panes {
		if p.Vars["amx_launch_id"] == "before" {
			t.Errorf("a pane of the dead server is discovered again: %+v", p)
		}
	}
	t.Logf("observed: SIGKILL of server pid %d left a stale socket; Discover returned no panes and nil error; Instance/Close/SetMetadata/SetTitle/Capture returned ErrServerNotRunning; the next launch started generation %s (was %s) at the same socket; old group ref %s new group ref %s", pid, after.Instance.Generation, before.Generation, l.Group.ID, after.Group.ID)

	// A graceful exit (last session closed) is the same absence.
	if err := f.backend.Close(after.Group); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		if _, err := f.server.Instance(); errors.Is(err, ErrServerNotRunning) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server kept running after its last session closed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if panes, err := f.backend.Discover(); err != nil || len(panes) != 0 {
		t.Errorf("Discover after the last session closed = %+v, %v", panes, err)
	}
}

// faultyTmux writes a tmux wrapper that runs the real tmux and then fails
// the invocation launching the "doomed" marker the way action describes.
func faultyTmux(t *testing.T, action string) string {
	t.Helper()
	real := requireTmux(t)
	path := filepath.Join(t.TempDir(), "tmux")
	script := fmt.Sprintf(`#!/bin/sh
%q "$@"
rc=$?
case " $* " in
*" new-session "*" doomed "*) %s ;;
esac
exit $rc
`, real, action)
	writeFile(t, path, script)
	return path
}

func TestPartialLaunchFailureLeavesNothing(t *testing.T) {
	cases := []struct {
		name        string
		action      string
		wantTimeout bool
	}{
		// The server created the session but the client reported failure.
		{"client_fails_after_create", "echo injected failure >&2; exit 1", false},
		// The server created the session but the client never answered.
		{"client_hangs_after_create", "exec sleep 30", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapper := faultyTmux(t, tc.action)
			// Keep the normal client deadline: Timeout also bounds cleanup and
			// discovery, which must survive contention from other test packages.
			// The injected 30s sleep still exceeds the default 5s deadline.
			f := newFixture(t, Options{Binary: wrapper})
			survivor := f.launch(t, "survivor", echoArgv("survivor"), nil)
			before := f.tmux(t, "list-sessions", "-F", "#{session_id}")
			if before != survivor.Group.ID {
				t.Fatalf("sessions before = %q", before)
			}
			start := time.Now()
			err := f.backend.Launch(backend.LaunchSpec{
				Title: "doomed", Directory: t.TempDir(),
				Vars: map[string]string{"amx_launch_id": "doomed"}, Argv: echoArgv("doomed"),
			})
			if err == nil {
				t.Fatal("Launch reported success")
			}
			if got := errors.Is(err, context.DeadlineExceeded); got != tc.wantTimeout {
				t.Errorf("Launch timeout = %v, want %v: %v", got, tc.wantTimeout, err)
			}
			if !strings.Contains(err.Error(), "partial session") || !strings.Contains(err.Error(), "removed") {
				t.Errorf("Launch err = %v, want it to report the removed partial session", err)
			}
			after := f.tmux(t, "list-sessions", "-F", "#{session_id}")
			if after != survivor.Group.ID {
				t.Errorf("sessions after failed launch = %q, want only the survivor %s", after, survivor.Group.ID)
			}
			panes, derr := f.backend.Discover()
			if derr != nil {
				t.Fatal(derr)
			}
			for _, p := range panes {
				if p.Vars["amx_launch_id"] == "doomed" {
					t.Errorf("partial launch still discovered: %+v", p)
				}
			}
			t.Logf("observed: %s -> Launch error %q after %s; sessions before %q, after %q", tc.name, err, time.Since(start).Round(time.Millisecond), before, after)
		})
	}
	t.Run("server_dies_during_launch", func(t *testing.T) {
		real := requireTmux(t)
		wrapper := faultyTmux(t, fmt.Sprintf(`%q -S "$2" kill-server; exit 1`, real))
		f := newFixture(t, Options{Binary: wrapper})
		err := f.backend.Launch(backend.LaunchSpec{
			Title: "doomed", Directory: t.TempDir(),
			Vars: map[string]string{"amx_launch_id": "doomed"}, Argv: echoArgv("doomed"),
		})
		if err == nil || !strings.Contains(err.Error(), "removed") {
			t.Fatalf("Launch err = %v, want a failed launch with nothing left", err)
		}
		if panes, err := f.backend.Discover(); err != nil || len(panes) != 0 {
			t.Errorf("Discover after the server died mid-launch = %+v, %v", panes, err)
		}
		t.Logf("observed: server killed between session creation and the client's answer -> Launch error %q; Discover empty", err)
	})
	t.Run("refused_before_tmux_runs", func(t *testing.T) {
		f := newFixture(t, Options{})
		specs := map[string]backend.LaunchSpec{
			"missing directory": {Directory: filepath.Join(f.dir, "absent"), Argv: echoArgv("x")},
			"relative dir":      {Directory: "relative", Argv: echoArgv("x")},
			"no program":        {Directory: f.dir},
			"bad env":           {Directory: f.dir, Env: map[string]string{"A=B": "x"}, Argv: echoArgv("x")},
			"bad placement":     {Directory: f.dir, Placement: "sideways", Argv: echoArgv("x")},
		}
		for name, spec := range specs {
			if err := f.backend.Launch(spec); err == nil {
				t.Errorf("%s: Launch succeeded", name)
			}
		}
		if _, err := os.Stat(f.server.Socket()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a refused launch started the server (socket stat err=%v)", err)
		}
	})
}

func TestSetMetadataMergesUnderConcurrency(t *testing.T) {
	f := newFixture(t, Options{})
	l := f.launch(t, "meta", echoArgv("meta"), nil)
	const writers = 8
	errs := make(chan error, writers)
	for i := range writers {
		go func() {
			errs <- f.backend.SetMetadata(l.Pane, map[string]string{fmt.Sprintf("amx_key_%d", i): strconv.Itoa(i)})
		}()
	}
	for range writers {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	p := f.waitFor(t, "meta", func(backend.Pane) bool { return true })
	for i := range writers {
		if p.Vars[fmt.Sprintf("amx_key_%d", i)] != strconv.Itoa(i) {
			t.Errorf("lost concurrent metadata write %d: %+v", i, p.Vars)
		}
	}
	if err := f.backend.Launch(backend.LaunchSpec{Directory: f.dir, Env: map[string]string{"AMX_SECRET": "hunter2"},
		Argv: []string{"/bin/sh", "-c", "exit 0"}, Placement: backend.PlacementAfter}); err != nil {
		t.Fatal(err)
	}
	if err := f.backend.SetMetadata(backend.PaneID("%999"), map[string]string{"amx_project": "x"}); err == nil {
		t.Error("SetMetadata on a missing pane succeeded")
	}
}

func TestRefsRejectForeignTargetSyntax(t *testing.T) {
	t.Parallel()

	refs := []backend.Ref{
		backend.GroupID("amx-name"), backend.GroupID("$1:0"), backend.GroupID("$01"), backend.GroupID("%1"),
		backend.PaneID("$1"), backend.PaneID("%-1"), backend.PaneID("%1;kill-server"), backend.PaneID("=x:"),
	}
	for _, ref := range refs {
		if err := validRef(ref); !errors.Is(err, backend.ErrInvalidRef) {
			t.Errorf("validRef(%v) = %v, want ErrInvalidRef", ref, err)
		}
	}
	for _, ref := range []backend.Ref{backend.GroupID("$0"), backend.GroupID("$12"), backend.PaneID("%0"), backend.PaneID("%7")} {
		if err := validRef(ref); err != nil {
			t.Errorf("validRef(%v) = %v", ref, err)
		}
	}
}

func TestClientEnvStripsTerminalIdentity(t *testing.T) {
	t.Parallel()

	got := clientEnv([]string{"PATH=/bin", "TMUX=x", "TMUX_PANE=%1",
		"WINDOWID=5", "CLAUDECODE=1", "AMX_RUNTIME_SESSION_ID=rs-x", "AMX_WORKSPACE_HOSTED=1", "AMX_WORKSPACE_CONFIRMATION_FILE=/policy", "CLAUDE_CONFIG_DIR=/p", "TMUX_TMPDIR=/t"})
	want := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/p", "TMUX_TMPDIR=/t"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("clientEnv = %q, want %q", got, want)
	}
}

func TestCommandErrorRedactsLaunchEnvironment(t *testing.T) {
	f := newFixture(t, Options{})
	_, err := f.server.runChain([][]string{
		{"new-session", "-d", "-e", "AMX_SECRET=hunter2", "-x", "not-a-width", "--", "claude", "--prompt", "prompt-secret"},
		{"set-option", "-p", "-t", "=x:", varsOption, "vars-secret"},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	for _, secret := range []string{"hunter2", "claude", "--prompt", "prompt-secret", "vars-secret"} {
		if strings.Contains(msg, secret) {
			t.Errorf("error %q shows %q", msg, secret)
		}
	}
	for _, kept := range []string{"AMX_SECRET=<redacted>", "-x not-a-width", varsOption + " <redacted>", "set-option"} {
		if !strings.Contains(msg, kept) {
			t.Errorf("error %q lost %q", msg, kept)
		}
	}
}

// tmux expands a launch directory as a format, so a '#' in it must reach the
// pane as written: `C#Tools` once expanded #T and started the agent in HOME.
func TestLaunchDirectoryWithHashIsNotExpanded(t *testing.T) {
	f := newFixture(t, Options{})
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"C#Tools", "x#{pane_id}##y#(echo z)"} {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(base, "pwd-"+strconv.Itoa(i))
		if _, err := f.backend.LaunchTarget(backend.LaunchSpec{
			Directory: dir,
			Argv:      []string{"/bin/sh", "-c", `pwd -P > "$1"; exec sleep 600`, "pwd", out},
		}); err != nil {
			t.Fatalf("LaunchTarget(%q): %v", name, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		var got []byte
		for ; time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if got, err = os.ReadFile(out); err == nil && len(got) > 0 {
				break
			}
		}
		if strings.TrimSuffix(string(got), "\n") != dir {
			t.Errorf("agent for %q started in %q", dir, got)
		}
	}
}

// A working directory may hold the field separator and newlines. It is the
// last field, so such a pane is read whole and every other pane with it.
func TestOddWorkingDirectoryBreaksNoListing(t *testing.T) {
	f := newFixture(t, Options{})
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	odd := filepath.Join(base, "a"+fieldSep+"b\nc"+fieldSep+"%9\n$1")
	if err := os.Mkdir(odd, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.backend.LaunchTarget(backend.LaunchSpec{
		Directory: odd,
		Vars:      map[string]string{"amx_launch_id": "odd"},
		Argv:      []string{"/bin/sh", "-c", "exec sleep 600"},
	}); err != nil {
		t.Fatalf("LaunchTarget: %v", err)
	}
	plain := f.launch(t, "plain", []string{"/bin/sh", "-c", "exec sleep 600"}, nil)
	f.waitFor(t, "odd", func(p backend.Pane) bool { return p.CWD == odd && p.Exit == nil })
	f.waitFor(t, "plain", func(backend.Pane) bool { return true })

	survey, err := f.backend.Survey()
	if err != nil {
		t.Fatalf("Survey: %v", err)
	}
	if len(survey.Panes) != 2 {
		t.Fatalf("survey panes = %+v, want both", survey.Panes)
	}
	for _, pane := range survey.Panes {
		if pane.Vars["amx_launch_id"] == "odd" && pane.CWD != odd {
			t.Errorf("survey read the odd directory as %q", pane.CWD)
		}
		if size := survey.Sizes[pane.Ref.ID]; size.Cols <= 0 || size.Rows <= 0 {
			t.Errorf("pane %s size = %+v", pane.Ref.ID, size)
		}
	}
	if _, ok := backend.FindPane(survey.Panes, plain.Pane); !ok {
		t.Errorf("survey lost the plain pane %s", plain.Pane.ID)
	}
}

func TestMalformedListingLinesAreSkipped(t *testing.T) {
	t.Parallel()

	good := strings.Join([]string{"$1", "name", "0", "%2", "42", "1", "0", "", "", "", "", "title", "/a\nb"}, fieldSep)
	out := "garbage\n" + good + "\n" + strings.Join([]string{"$x", "too", "few"}, fieldSep) + "\n"
	recs := records(out, isPaneLine, func(string) bool { return true })
	if len(recs) != 1 {
		t.Fatalf("records = %q, want one", recs)
	}
	// The line before the first record is dropped. The lines after it start
	// no record, so they continue its path.
	pane, ok := parsePane(recs[0])
	if !ok || pane.Ref.ID != "%2" || !strings.HasPrefix(pane.CWD, "/a\nb") || pane.Title != "title" {
		t.Fatalf("parsePane = %+v, %v", pane, ok)
	}
	if _, ok := parsePane("garbage"); ok {
		t.Error("garbage parsed as a pane")
	}
}

// Only the launch that starts the server records its tmux; a launch into a
// running server leaves the record alone.
func TestTheLaunchThatStartsTheServerRecordsItsTmux(t *testing.T) {
	f := newFixture(t, Options{})
	if got := PinnedBinary(f.server.dir); got != "" {
		t.Fatalf("a server nobody started is recorded as running %s", got)
	}
	f.launch(t, "first", []string{"/bin/sh", "-c", "exec sleep 600"}, nil)
	if got := PinnedBinary(f.server.dir); got != f.server.Binary() {
		t.Fatalf("record after starting the server = %q, want %s", got, f.server.Binary())
	}
	other := filepath.Join(t.TempDir(), "tmux")
	writeFile(t, other, "#!/bin/sh\n")
	if err := recordBinary(f.server.dir, other); err != nil {
		t.Fatal(err)
	}
	f.launch(t, "second", []string{"/bin/sh", "-c", "exec sleep 600"}, nil)
	if got := PinnedBinary(f.server.dir); got != other {
		t.Fatalf("a launch into a running server rewrote the record to %s", got)
	}
}

func TestEscapeArgKeepsTrailingSemicolon(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{"a": "a", "a;": `a\;`, `a\;`: `a\\;`, ";": `\;`, "a;b": "a;b"} {
		if got := escapeArg(in); got != want {
			t.Errorf("escapeArg(%q) = %q, want %q", in, got, want)
		}
	}
}
