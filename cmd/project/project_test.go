package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/cli"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/tui/layout"
)

func testConfig() *config.Config {
	return &config.Config{
		Defaults: config.Defaults{Sort: "alpha", LaunchBackend: "tmux"},
		Profiles: []config.Account{
			{Name: "work", Harness: "claude", Color: "purple"},
			{Name: "codex-work", Harness: "codex", Color: "blue"},
		},
		Projects: []config.Session{
			{Title: "API", Directory: "/tmp/api", Profile: "work", Groups: []string{"backend"}},
			{Title: "API", Directory: "/tmp/api", Profile: "codex-work"},
			{Title: "Web", Directory: "/tmp/web", Profile: "work"},
		},
	}
}

// runProject runs one leaf's real RunE against cfg with the given
// flags, restoring every seam and flag afterwards.
func runProject(t *testing.T, leaf string, cfg *config.Config, jsonOut bool, profile, title string) (string, error) {
	t.Helper()
	return runProjectArgs(t, leaf, cfg, jsonOut, profile, title, nil)
}

// runProjectArgs is runProject with positional arguments.
func runProjectArgs(t *testing.T, leaf string, cfg *config.Config, jsonOut bool, profile, title string, args []string) (string, error) {
	t.Helper()
	oldLoad := projectLoadConfig
	oldListJSON, oldLaunchJSON, oldProfile, oldTitle := projectListJSON, projectLaunchJSON, projectLaunchProfile, projectLaunchTitle
	oldMissing, oldArchived := projectListMissing, projectListArchived
	oldProfiles, oldHarnesses, oldGroups := projectListProfiles, projectListHarnesses, projectListGroups
	oldIsTerminal, oldWidth := projectListIsTerminal, projectListTerminalWidth
	t.Cleanup(func() {
		projectListIsTerminal, projectListTerminalWidth = oldIsTerminal, oldWidth
		projectLoadConfig = oldLoad
		projectListJSON, projectLaunchJSON, projectLaunchProfile, projectLaunchTitle = oldListJSON, oldLaunchJSON, oldProfile, oldTitle
		projectListMissing, projectListArchived = oldMissing, oldArchived
		projectListProfiles, projectListHarnesses, projectListGroups = oldProfiles, oldHarnesses, oldGroups
	})
	projectLoadConfig = func() (*config.Config, error) { return cfg, nil }
	// Text output is the table a person reads unless a test installs a pipe.
	if !projectListPiped {
		projectListIsTerminal = func(io.Writer) bool { return true }
	} else {
		projectListIsTerminal = func(io.Writer) bool { return false }
	}
	if projectListWidth == 0 {
		projectListTerminalWidth = func(io.Writer) int { return 0 }
	} else {
		width := projectListWidth
		projectListTerminalWidth = func(io.Writer) int { return width }
	}
	projectListJSON, projectLaunchJSON = jsonOut, jsonOut
	projectLaunchProfile, projectLaunchTitle = profile, title

	command := projectListCmd
	if leaf == "launch" {
		command = projectLaunchCmd
	}
	var out bytes.Buffer
	command.SetOut(&out)
	t.Cleanup(func() { command.SetOut(nil) })
	command.SetContext(context.Background())
	err := command.RunE(command, args)
	return out.String(), err
}

func TestProjectListJSONContract(t *testing.T) {
	out, err := runProject(t, "list", testConfig(), true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema_version":1,"data":[` +
		`{"profile":"work","title":"API","harness":"claude","directory":"/tmp/api","groups":["backend"]},` +
		`{"profile":"codex-work","title":"API","harness":"codex","directory":"/tmp/api","groups":[]},` +
		`{"profile":"work","title":"Web","harness":"claude","directory":"/tmp/web","groups":[]}]}`
	if got := strings.TrimSpace(out); got != want {
		t.Fatalf("json = %s\nwant   %s", got, want)
	}
}

// withDirectoryProblems makes /tmp/web missing for one test.
func withDirectoryProblems(t *testing.T) {
	t.Helper()
	old := projectDirectoryProblem
	t.Cleanup(func() { projectDirectoryProblem = old })
	projectDirectoryProblem = func(dir string) string {
		if dir == "/tmp/web" {
			return "does not exist"
		}
		return ""
	}
}

func TestProjectListMarksUnusableDirectories(t *testing.T) {
	withDirectoryProblems(t)
	out, err := runProject(t, "list", testConfig(), true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"directory":"/tmp/web","directory_problem":"does not exist","groups":[]`) ||
		strings.Count(out, "directory_problem") != 1 {
		t.Fatalf("json does not mark exactly the missing directory: %s", out)
	}
	out, err = runProject(t, "list", testConfig(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "/tmp/web (missing)") || strings.Contains(out, "/tmp/api (") {
		t.Fatalf("text does not mark exactly the missing directory:\n%s", out)
	}
}

func TestProjectListMissingKeepsOnlyUnusableDirectories(t *testing.T) {
	withDirectoryProblems(t)
	t.Cleanup(func() { projectListMissing = false })
	projectListMissing = true
	out, err := runProject(t, "list", testConfig(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Web") || strings.Contains(out, "API") {
		t.Fatalf("--missing output:\n%s", out)
	}

	projectDirectoryProblem = func(string) string { return "" }
	projectListMissing = true
	out, err = runProject(t, "list", testConfig(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "Every configured project directory is usable." {
		t.Fatalf("--missing with nothing missing: %q", out)
	}
}

func TestProjectListJSONEmptyIsAnArray(t *testing.T) {
	out, err := runProject(t, "list", &config.Config{}, true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out); got != `{"schema_version":1,"data":[]}` {
		t.Fatalf("json = %s, want an empty array", got)
	}
}

// projectListPiped and projectListWidth are what runProjectArgs tells
// `project list` about its output: a terminal of unknown width by default.
var (
	projectListPiped bool
	projectListWidth int
)

// Piped, the list is headerless and tab-separated, with the directory and its
// problem in a field of its own, so `cut -f4` is a path.
func TestProjectListPipedIsTabSeparated(t *testing.T) {
	withDirectoryProblems(t)
	t.Cleanup(func() { projectListPiped = false })
	projectListPiped = true
	out, err := runProject(t, "list", testConfig(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	want := "work\tAPI\tclaude\t/tmp/api\tbackend\t\n" +
		"codex-work\tAPI\tcodex\t/tmp/api\t\t\n" +
		"work\tWeb\tclaude\t/tmp/web\t\tmissing\n"
	if out != want {
		t.Fatalf("piped output:\n%q\nwant\n%q", out, want)
	}
}

// A configured trailing slash is cleaned off the piped directory, so it
// compares equal to $PWD in the project, and groups are sorted, so projects
// declaring the same groups in different orders read alike. JSON keeps the
// groups as configured.
func TestProjectListPipedCleansDirectoriesAndSortsGroups(t *testing.T) {
	withDirectoryProblems(t)
	t.Cleanup(func() { projectListPiped = false })
	projectListPiped = true
	cfg := testConfig()
	cfg.Projects[0].Directory = "/tmp/api/"
	cfg.Projects[0].Groups = []string{"work", "backend"}
	out, err := runProject(t, "list", cfg, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if first := strings.SplitN(out, "\n", 2)[0]; first != "work\tAPI\tclaude\t/tmp/api\tbackend,work\t" {
		t.Fatalf("first piped row = %q", first)
	}
	out, err = runProject(t, "list", cfg, true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"groups":["work","backend"]`) {
		t.Fatalf("JSON = %s, want groups in configured order", out)
	}
}

// An empty piped list prints nothing, not a sentence a script would read as a
// row.
func TestProjectListPipedEmptyPrintsNothing(t *testing.T) {
	t.Cleanup(func() { projectListPiped = false })
	projectListPiped = true
	out, err := runProject(t, "list", &config.Config{}, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Fatalf("piped empty output = %q, want nothing", out)
	}
}

// A table wider than the terminal cuts directories from the left, keeping the
// end of the path and its mark, rather than wrapping every row.
func TestProjectListFitsDirectoriesToTheTerminal(t *testing.T) {
	cfg := testConfig()
	deep := "/tmp/" + strings.Repeat("deep/", 12) + "web"
	cfg.Projects[2].Directory = deep
	old := projectDirectoryProblem
	t.Cleanup(func() { projectDirectoryProblem = old })
	projectDirectoryProblem = func(dir string) string {
		if dir == deep {
			return "does not exist"
		}
		return ""
	}
	t.Cleanup(func() { projectListWidth = 0 })
	projectListWidth = 70
	out, err := runProject(t, "list", cfg, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if w := layout.Width(line); w > 70 {
			t.Errorf("line is %d cells wide, want at most 70: %q", w, line)
		}
	}
	if !strings.Contains(out, "…") || !strings.Contains(out, "deep/web (missing)") {
		t.Fatalf("directory not cut from the left:\n%s", out)
	}
	if !strings.Contains(out, "/tmp/api") {
		t.Fatalf("a short directory was cut:\n%s", out)
	}
}

func TestProjectListText(t *testing.T) {
	out, err := runProject(t, "list", testConfig(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PROFILE", "codex-work", "/tmp/web", "backend"} {
		if !strings.Contains(out, want) {
			t.Fatalf("text output lacks %q:\n%s", want, out)
		}
	}
}

// Emoji titles are two cells wide in a terminal; the harness column must still
// start at the same cell on every row.
func TestProjectListTextAlignsEmojiTitles(t *testing.T) {
	cfg := testConfig()
	cfg.Projects[0].Title = "🐱API"
	cfg.Projects[2].Title = "🗣️Web"
	out, err := runProject(t, "list", cfg, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	want := -1
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		col := strings.Index(line, "claude")
		if col < 0 {
			col = strings.Index(line, "codex ")
		}
		if col < 0 {
			col = strings.Index(line, "HARNESS")
		}
		cell := layout.Width(line[:col])
		if want < 0 {
			want = cell
		}
		if cell != want {
			t.Errorf("harness column at cell %d in %q, want %d", cell, line, want)
		}
	}
}

// The launch goes through the real DefaultRegistry and the real session launch
// path; the default tmux backend refuses unexpected launches.
func TestProjectLaunchAmbiguousTitleReturnsCandidates(t *testing.T) {
	out, err := runProject(t, "launch", testConfig(), true, "", "API")
	var exit *cli.ExitError
	if !errors.As(err, &exit) || !exit.Quiet || exit.Code == 0 {
		t.Fatalf("err = %v, want a quiet nonzero exit", err)
	}
	want := `{"schema_version":1,"error":{"code":"ambiguous_project","message":"2 configured projects are titled \"API\"; choose one with --profile",` +
		`"candidates":[{"id":"codex-work/API","display_name":"API","canonical_path":"/tmp/api"},{"id":"work/API","display_name":"API","canonical_path":"/tmp/api"}],` +
		`"parameters":[{"name":"profile","description":"configured profile the project launches with","required":true}]}}`
	if got := strings.TrimSpace(out); got != want {
		t.Fatalf("json = %s\nwant   %s", got, want)
	}
}

func TestProjectLaunchAmbiguousTitleTextListsCandidates(t *testing.T) {
	_, err := runProject(t, "launch", testConfig(), false, "", "API")
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"choose one with --profile", "candidates:", "codex-work/API", "work/API", "missing --profile"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("text error lacks %q:\n%s", want, err)
		}
	}
}

func TestProjectLaunchNotFoundOffersNearMisses(t *testing.T) {
	out, err := runProject(t, "launch", testConfig(), true, "missing", "web")
	if err == nil {
		t.Fatal("want an error")
	}
	var envelope cli.JSONErrorEnvelope
	if decodeErr := json.Unmarshal([]byte(out), &envelope); decodeErr != nil {
		t.Fatalf("decode %q: %v", out, decodeErr)
	}
	if envelope.Error.Code != "not_found" || len(envelope.Error.Candidates) != 1 || envelope.Error.Candidates[0].ID != "work/Web" {
		t.Fatalf("error = %+v, want not_found with the differently cased Web", envelope.Error)
	}
}

func TestProjectLaunchWithNoNearMissPointsAtProjectList(t *testing.T) {
	cfg := testConfig()
	out, err := runProject(t, "launch", cfg, true, "", "zzz")
	if err == nil {
		t.Fatal("want an error")
	}
	var envelope cli.JSONErrorEnvelope
	if decodeErr := json.Unmarshal([]byte(out), &envelope); decodeErr != nil {
		t.Fatalf("decode %q: %v", out, decodeErr)
	}
	if !strings.Contains(envelope.Error.Message, "`amx project list` shows every project") || len(envelope.Error.Candidates) != len(cfg.Projects) {
		t.Fatalf("error = %+v, want the project list hint and every project as a candidate", envelope.Error)
	}
}

func TestProjectLaunchTypoOffersClosestProjectsFirst(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = append(cfg.Projects, config.Session{Title: "🐱amx", Directory: "/tmp/amx", Profile: "work"}, config.Session{Title: "Amp", Directory: "/tmp/amp", Profile: "work"})
	out, err := runProject(t, "launch", cfg, true, "", "amxx")
	if err == nil {
		t.Fatal("want an error")
	}
	var envelope cli.JSONErrorEnvelope
	if decodeErr := json.Unmarshal([]byte(out), &envelope); decodeErr != nil {
		t.Fatalf("decode %q: %v", out, decodeErr)
	}
	var ids []string
	for _, candidate := range envelope.Error.Candidates {
		ids = append(ids, candidate.ID)
	}
	if got := strings.Join(ids, ","); got != "work/🐱amx,work/Amp" {
		t.Fatalf("candidates = %s, want the one-edit 🐱amx before the two-edit Amp and nothing else", got)
	}
	if strings.Contains(envelope.Error.Message, "amx project list") {
		t.Fatalf("message = %q, want no project list hint when typo candidates exist", envelope.Error.Message)
	}
}

// TestProjectLaunchTypoOfAFirstWordOffersItsProject pins that a typo of a
// multi-word title's first word finds it, though the whole title is too many
// edits away.
func TestProjectLaunchTypoOfAFirstWordOffersItsProject(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = append(cfg.Projects, config.Session{Title: "🥧Raspberry Pi", Directory: "/tmp/pi", Profile: "work"})
	out, err := runProject(t, "launch", cfg, true, "", "rasberry")
	if err == nil {
		t.Fatal("want an error")
	}
	var envelope cli.JSONErrorEnvelope
	if decodeErr := json.Unmarshal([]byte(out), &envelope); decodeErr != nil {
		t.Fatalf("decode %q: %v", out, decodeErr)
	}
	if len(envelope.Error.Candidates) != 1 || envelope.Error.Candidates[0].ID != "work/🥧Raspberry Pi" {
		t.Fatalf("candidates = %+v, want only work/🥧Raspberry Pi", envelope.Error.Candidates)
	}
}

// TestProjectCandidatesSortTitlesPastLeadingSymbols pins that a title's
// leading emoji or bullet does not move it out of alphabetical order in a
// candidate list.
func TestProjectCandidatesSortTitlesPastLeadingSymbols(t *testing.T) {
	var ids []string
	for _, candidate := range projectCandidates([]config.Session{
		{Title: "spec", Profile: "work"},
		{Title: "•dotfiles", Profile: "work"},
		{Title: "🐱amx", Profile: "work"},
		{Title: "Lyzma", Profile: "work"},
		{Title: "api", Profile: "home"},
	}) {
		ids = append(ids, candidate.ID)
	}
	if got, want := strings.Join(ids, ","), "home/api,work/🐱amx,work/•dotfiles,work/Lyzma,work/spec"; got != want {
		t.Fatalf("candidates = %s, want %s", got, want)
	}
}
