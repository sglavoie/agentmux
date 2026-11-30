package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/harness"
)

func TestCodexSyncPreservesAndRestoresExistingApprovals(t *testing.T) {
	stubActivationEvidence(t, map[string]string{"codex": "0.144.4"})
	for _, test := range []struct {
		name  string
		issue string
	}{
		{name: "preserve approved order"},
		{name: "preserve mixed group"},
		{name: "restore approved order"},
		{name: "preserve explicit disable", issue: "codex_hook_disabled"},
		{name: "new managed definition", issue: "codex_hook_modified"},
		{name: "changed user definition", issue: "codex_hook_modified"},
		{name: "incomplete approvals", issue: "codex_hook_untrusted"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			managed := filepath.Join(root, "managed")
			if err := os.MkdirAll(managed, 0o700); err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(root, "codex")
			if err := os.Symlink(managed, home); err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{Accounts: []config.Account{{Name: "work", Harness: harness.Codex, HomeDir: home}}}
			if _, err := MergeAll(cfg, "", testBin); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, "hooks.json")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var file struct {
				Hooks map[string][]codexRawHookGroup `json:"hooks"`
			}
			if err := json.Unmarshal(data, &file); err != nil {
				t.Fatal(err)
			}
			user := codexRawHookEntry{Type: "command", Command: "echo custom-session-start"}
			if test.name == "preserve mixed group" {
				file.Hooks["SessionStart"][0].Hooks = append(file.Hooks["SessionStart"][0].Hooks, user)
			} else {
				file.Hooks["SessionStart"] = append(file.Hooks["SessionStart"], codexRawHookGroup{Hooks: []codexRawHookEntry{user}})
			}
			writeJSON(t, path, file)
			canonical, err := filepath.EvalSymlinks(path)
			if err != nil {
				t.Fatal(err)
			}
			trusted := codexTrustFixture(t, path, canonical)
			bin := testBin
			if test.name != "preserve approved order" && test.name != "preserve mixed group" {
				groups := file.Hooks["SessionStart"]
				groups[0], groups[1] = groups[1], groups[0]
			}
			switch test.name {
			case "preserve explicit disable":
				key := fmt.Sprintf("%s:session_start:0:0", canonical)
				header := fmt.Sprintf("[hooks.state.%q]\n", key)
				trusted = strings.Replace(trusted, header, header+"enabled = false\n", 1)
			case "new managed definition":
				bin = "/new/amx"
			case "changed user definition":
				file.Hooks["SessionStart"][0].Hooks[0].Command += " changed"
			case "incomplete approvals":
				key := fmt.Sprintf("%s:session_start:1:0", canonical)
				block := fmt.Sprintf("\n[hooks.state.%q]\ntrusted_hash = %q\n", key, codexDefinitionHash("SessionStart", nil, user))
				trusted = strings.Replace(trusted, block, "", 1)
			}
			writeJSON(t, path, file)
			configPath := filepath.Join(home, "config.toml")
			if err := os.WriteFile(configPath, []byte(trusted), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := MergeAll(cfg, "", bin); err != nil {
				t.Fatal(err)
			}
			statuses, err := StatusAll(cfg, bin)
			if err != nil {
				t.Fatal(err)
			}
			if test.issue == "" {
				if statuses[0].Activation != ActivationHealthy {
					t.Fatalf("expected existing approvals to remain healthy: %+v", statuses[0])
				}
			} else if statuses[0].Activation != ActivationFailure || !hasActivationIssue(statuses[0], test.issue) {
				t.Fatalf("expected %s, got %+v", test.issue, statuses[0])
			}
			unchanged, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(unchanged, []byte(trusted)) {
				t.Fatal("hook sync changed trust settings")
			}
			results, err := MergeAll(cfg, "", bin)
			if err != nil {
				t.Fatal(err)
			}
			if results[0].Status != MergeSkipped {
				t.Fatalf("repeated sync must preserve hook positions: %+v", results[0])
			}
		})
	}
}
