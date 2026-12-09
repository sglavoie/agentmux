package project

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/cli"
	"github.com/sglavoie/agentmux/internal/config"
)

// stubProjectDirectories reports every directory in missing as absent and
// every other one as usable, so a test does not depend on the disk.
func stubProjectDirectories(t *testing.T, missing ...string) {
	t.Helper()
	old := projectDirectoryProblem
	t.Cleanup(func() { projectDirectoryProblem = old })
	projectDirectoryProblem = func(dir string) string {
		if slices.Contains(missing, dir) {
			return "does not exist"
		}
		return ""
	}
}

func TestProjectLaunchMissingTitleTextListsProjects(t *testing.T) {
	stubProjectDirectories(t)
	cfg := testConfig()
	_, err := runProject(t, "launch", cfg, false, "", "")
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"a project title is required", "`amx project list`", "candidates:", "work/Web", "codex-work/API"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("text error lacks %q:\n%s", want, err)
		}
	}
	if strings.Contains(err.Error(), "left out") {
		t.Fatalf("text error counts unusable projects when there are none:\n%s", err)
	}
}

// A launch refuses a project whose directory is unusable, so the bare command
// does not offer one; it says how many it left out and where to find them.
func TestProjectLaunchMissingTitleLeavesOutUnusableProjects(t *testing.T) {
	stubProjectDirectories(t, "/tmp/web")
	_, err := runProject(t, "launch", testConfig(), false, "", "")
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "work/Web") {
		t.Fatalf("text error offers a project whose directory is missing:\n%s", err)
	}
	if want := "(1 project whose directory is unusable is left out; `amx project list --missing` names them, and `archived = true` keeps one without offering it)"; !strings.Contains(err.Error(), want) {
		t.Fatalf("text error lacks %q:\n%s", want, err)
	}
}

func TestProjectLaunchMissingTitle(t *testing.T) {
	stubProjectDirectories(t, "/tmp/web")
	out, err := runProject(t, "launch", testConfig(), true, "work", "")
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(out, `"code":"missing_parameter"`) || !strings.Contains(out, `"name":"title"`) {
		t.Fatalf("json = %s, want missing_parameter title", out)
	}
	// The text form's "… and N more (--json lists every candidate)" promises
	// the JSON form carries the list.
	if !strings.Contains(out, `"id":"codex-work/API"`) || strings.Contains(out, `"id":"work/Web"`) {
		t.Fatalf("json = %s, want the launchable projects as candidates", out)
	}
}

func TestProjectLaunchFailureUsesTheErrorEnvelope(t *testing.T) {
	old := projectExecute
	t.Cleanup(func() { projectExecute = old })
	projectExecute = func(context.Context, actions.Dependencies, actions.Request) (actions.Result, error) {
		return actions.Result{}, errors.New("tmux refused")
	}
	out, err := runProject(t, "launch", testConfig(), true, "work", "Web")
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(out, `"code":"action_failed"`) || !strings.Contains(out, "tmux refused") {
		t.Fatalf("json = %s, want action_failed", out)
	}
}

// emojiConfig titles its projects the way operators do, behind an emoji or a
// bullet, with one project whose bare title is another's typed form.
func emojiConfig() *config.Config {
	cfg := testConfig()
	cfg.Projects = []config.Session{
		{Title: "🐱amx", Directory: "/tmp/amx", Profile: "work"},
		{Title: "•dotfiles", Directory: "/tmp/dotfiles", Profile: "work"},
		{Title: "🐱pets", Directory: "/tmp/cats", Profile: "work"},
		{Title: "🐶Pets", Directory: "/tmp/dogs", Profile: "work"},
		{Title: "🗣️coach", Directory: "/tmp/coach", Profile: "codex-work"},
	}
	return cfg
}

func TestProjectLaunchSelectsEmojiTitleOnTmux(t *testing.T) {
	old := projectExecute
	t.Cleanup(func() { projectExecute = old })
	var selected config.Session
	projectExecute = func(_ context.Context, deps actions.Dependencies, request actions.Request) (actions.Result, error) {
		if deps.Backend != "tmux" || request.Project == nil {
			t.Fatalf("launch dependencies = %+v, request = %+v", deps, request)
		}
		selected = *request.Project
		return actions.Result{Action: actions.Launch, Changed: true, Data: map[string]any{"runtime_session_id": "rs-0123456789abcdef0123456789abcdef"}}, nil
	}
	out, err := runProject(t, "launch", emojiConfig(), true, "", "amx")
	if err != nil {
		t.Fatal(err)
	}
	if selected.Title != "🐱amx" || selected.Directory != "/tmp/amx" {
		t.Fatalf("selected project = %+v", selected)
	}
	if !strings.Contains(out, `"backend":"tmux"`) || !strings.Contains(out, `"runtime_session_id":"rs-0123456789abcdef0123456789abcdef"`) {
		t.Fatalf("launch output = %s", out)
	}
}

func TestProjectLaunchRefusesATypedTitleSeveralProjectsShare(t *testing.T) {
	out, err := runProject(t, "launch", emojiConfig(), true, "", "pets")
	if err == nil {
		t.Fatalf("err = %v; want a refusal", err)
	}
	want := `{"schema_version":1,"error":{"code":"ambiguous_project","message":"2 configured projects match title \"pets\"; give the exact title",` +
		`"candidates":[{"id":"work/🐱pets","display_name":"🐱pets","canonical_path":"/tmp/cats"},{"id":"work/🐶Pets","display_name":"🐶Pets","canonical_path":"/tmp/dogs"}]}}`
	if got := strings.TrimSpace(out); got != want {
		t.Fatalf("json = %s\nwant   %s", got, want)
	}
}

// A typed title that reaches one title under several profiles is the ordinary
// shared-title case: --profile, not a longer title, tells them apart.
func TestProjectLaunchTypedSharedTitleAsksForProfile(t *testing.T) {
	_, err := runProject(t, "launch", testConfig(), false, "", "api")
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{`2 configured projects are titled "API"; choose one with --profile`, "codex-work/API", "work/API", "missing --profile"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("text error lacks %q:\n%s", want, err)
		}
	}
}

func TestProjectLaunchNotFoundOffersOnlyTitlesContainingTheQuery(t *testing.T) {
	_, err := runProject(t, "launch", emojiConfig(), false, "", "dot")
	if err == nil {
		t.Fatal("want an error")
	}
	want := "no configured project matches title \"dot\"\ncandidates:\n  work/•dotfiles  /tmp/dotfiles"
	if err.Error() != want {
		t.Fatalf("err = %q\nwant  %q", err, want)
	}
}

func TestProjectLaunchRefusesTwoDifferentTitles(t *testing.T) {
	out, err := runProjectArgs(t, "launch", emojiConfig(), true, "", "dotfiles", []string{"amx"})
	if err == nil {
		t.Fatalf("err = %v; want a refusal", err)
	}
	if !strings.Contains(out, `"code":"invalid_arguments"`) {
		t.Fatalf("json = %s, want invalid_arguments", out)
	}
}

// listedProjects runs `project list --json` under the given filters and
// returns each row as profile/title.
func listedProjects(t *testing.T, profiles, harnesses, groups []string) []string {
	t.Helper()
	stubProjectDirectories(t)
	t.Cleanup(func() { projectListProfiles, projectListHarnesses, projectListGroups = nil, nil, nil })
	projectListProfiles, projectListHarnesses, projectListGroups = profiles, harnesses, groups
	out, err := runProject(t, "list", testConfig(), true, "", "")
	if err != nil {
		t.Fatalf("project list: %v\n%s", err, out)
	}
	var envelope struct {
		Data []projectView `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	rows := make([]string, 0, len(envelope.Data))
	for _, view := range envelope.Data {
		rows = append(rows, view.Profile+"/"+view.Title)
	}
	return rows
}

func TestProjectListFiltersByProfileHarnessAndGroup(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		profiles, harnesses, groups []string
		want                        []string
	}{
		{name: "none", want: []string{"work/API", "codex-work/API", "work/Web"}},
		{name: "profile ignores case", profiles: []string{"WORK"}, want: []string{"work/API", "work/Web"}},
		{name: "profiles are alternatives", profiles: []string{"work", "codex-work"}, want: []string{"work/API", "codex-work/API", "work/Web"}},
		{name: "harness", harnesses: []string{"codex"}, want: []string{"codex-work/API"}},
		{name: "group", groups: []string{"backend"}, want: []string{"work/API"}},
		{name: "flags combine", profiles: []string{"codex-work"}, groups: []string{"backend"}, want: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := listedProjects(t, tc.profiles, tc.harnesses, tc.groups); !slices.Equal(got, tc.want) {
				t.Errorf("rows = %v, want %v", got, tc.want)
			}
		})
	}
}

// An unknown name is refused rather than matched against nothing, so a typo
// does not read as "no such projects".
func TestProjectListRefusesAnUnknownFilterName(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		profiles, harnesses, groups []string
		want                        string
	}{
		{name: "profile", profiles: []string{"home"}, want: `--profile \"home\": want one of work, codex-work`},
		{name: "harness", harnesses: []string{"gemini"}, want: `--harness \"gemini\": want one of`},
		{name: "group", groups: []string{"frontend"}, want: `--group \"frontend\": want one of backend`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { projectListProfiles, projectListHarnesses, projectListGroups = nil, nil, nil })
			projectListProfiles, projectListHarnesses, projectListGroups = tc.profiles, tc.harnesses, tc.groups
			out, err := runProject(t, "list", testConfig(), true, "", "")
			if err == nil {
				t.Fatalf("want a refusal, got %s", out)
			}
			if !strings.Contains(out, `"code":"invalid_arguments"`) || !strings.Contains(out, tc.want) {
				t.Errorf("json = %s, want invalid_arguments naming %s", out, tc.want)
			}
		})
	}
}

func TestProjectListSaysWhenNoProjectMatchesTheFilters(t *testing.T) {
	stubProjectDirectories(t)
	t.Cleanup(func() { projectListProfiles, projectListGroups = nil, nil })
	projectListProfiles, projectListGroups = []string{"codex-work"}, []string{"backend"}
	out, err := runProject(t, "list", testConfig(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "No configured project matches these filters.\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// A mistyped title may best match a project whose directory is gone. It stays
// a candidate, because it is what was meant, but says why launching it would
// still be refused rather than offering a failure without warning.
func TestProjectLaunchNotFoundMarksUnusableCandidates(t *testing.T) {
	stubProjectDirectories(t, "/tmp/web")
	_, err := runProject(t, "launch", testConfig(), false, "", "webb")
	if err == nil {
		t.Fatal("want an error")
	}
	if want := "work/Web  /tmp/web (directory missing)"; !strings.Contains(err.Error(), want) {
		t.Fatalf("text error lacks %q:\n%s", want, err)
	}

	out, err := runProject(t, "launch", testConfig(), true, "", "webb")
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(out, `"id":"work/Web","display_name":"Web","canonical_path":"/tmp/web","problem":"directory missing"`) {
		t.Fatalf("json = %s, want the candidate's problem", out)
	}
}

// A candidate an error printed, profile/title, launches when passed back.
func archivedTestConfig() *config.Config {
	cfg := testConfig()
	cfg.Projects = append(cfg.Projects, config.Session{Title: "🦄Old", Directory: "/tmp/old", Profile: "work", Archived: true})
	return cfg
}

// An archived project is offered nowhere: the plain list, --missing, and the
// bare launch's candidates leave it out, and only --archived lists it.
func TestProjectListLeavesOutArchivedProjects(t *testing.T) {
	old := projectDirectoryProblem
	t.Cleanup(func() { projectDirectoryProblem = old })
	projectDirectoryProblem = func(dir string) string {
		if dir == "/tmp/old" {
			return "does not exist"
		}
		return ""
	}

	out, err := runProject(t, "list", archivedTestConfig(), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Old") {
		t.Fatalf("plain list shows the archived project:\n%s", out)
	}
	if !strings.HasSuffix(out, "\n1 archived project is hidden; --archived lists it.\n") {
		t.Fatalf("plain list does not say the archived project is hidden:\n%s", out)
	}
	allArchived := archivedTestConfig()
	allArchived.Projects = allArchived.Projects[len(allArchived.Projects)-1:]
	out, err = runProject(t, "list", allArchived, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "Every configured project is archived.\n1 archived project is hidden; --archived lists it.\n" {
		t.Fatalf("list of only archived projects = %q", out)
	}
	projectListProfiles = []string{"codex-work"}
	out, err = runProject(t, "list", archivedTestConfig(), false, "", "")
	projectListProfiles = nil
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "archived") {
		t.Fatalf("a filter the archived project fails still counts it:\n%s", out)
	}
	projectListMissing = true
	out, err = runProject(t, "list", archivedTestConfig(), false, "", "")
	projectListMissing = false
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "Every configured project directory is usable." {
		t.Fatalf("--missing reports the archived project: %q", out)
	}

	projectListArchived = true
	out, err = runProject(t, "list", archivedTestConfig(), true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema_version":1,"data":[{"profile":"work","title":"🦄Old","harness":"claude","directory":"/tmp/old","directory_problem":"does not exist","groups":[],"archived":true}]}`
	if got := strings.TrimSpace(out); got != want {
		t.Fatalf("--archived json = %s\nwant          %s", got, want)
	}

	out, _ = runProject(t, "launch", archivedTestConfig(), false, "", "")
	if strings.Contains(out, "Old") {
		t.Fatalf("bare launch offers the archived project:\n%s", out)
	}
}

// Naming an archived project launches nothing and says why, by exact title,
// by the title without its emoji, and by the profile/title pair.
func TestProjectLaunchRefusesAnArchivedProject(t *testing.T) {
	for _, title := range []string{"🦄Old", "old", "work/🦄Old"} {
		out, err := runProject(t, "launch", archivedTestConfig(), true, "", title)
		if err == nil {
			t.Fatalf("%q: want an error", title)
		}
		var envelope cli.JSONErrorEnvelope
		if decodeErr := json.Unmarshal([]byte(out), &envelope); decodeErr != nil {
			t.Fatalf("%q: decode %q: %v", title, out, decodeErr)
		}
		if envelope.Error.Code != "project_archived" || !strings.Contains(envelope.Error.Message, "archived = true") {
			t.Fatalf("%q: error = %+v; want project_archived naming the key", title, envelope.Error)
		}
	}
}

func TestProjectLaunchRefusesUnknownLaunchProfile(t *testing.T) {
	projectLaunchAs = "missing"
	t.Cleanup(func() { projectLaunchAs = "" })
	out, err := runProject(t, "launch", testConfig(), true, "work", "Web")
	if err == nil || !strings.Contains(out, `"code":"not_found"`) {
		t.Fatalf("unknown profile: %v %s", err, out)
	}
}
