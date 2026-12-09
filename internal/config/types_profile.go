package config

import (
	"sort"
	"strings"

	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/palette"
)

// Account defines a launch profile. Accounts remain as a deprecated internal
// type name because much of the codebase still uses it while the user-facing
// config is moving to `profiles`.
type Account struct {
	Name      string `toml:"name"`
	Harness   string `toml:"harness"`
	HomeDir   string `toml:"home_dir"`
	ConfigDir string `toml:"config_dir"`
	// Color is the required per-profile palette color used to render the
	// project title (picker, main list, detail header, preview headers,
	// account chips/badges). Validation rejects an empty or invalid value.
	Color    string         `toml:"color"`
	Args     []string       `toml:"args"`
	Watchdog WatchdogConfig `toml:"watchdog"` // per-profile override; zero fields fall back to defaults at read time
}

// Session defines a configured project / launch template. Sessions remain as a
// deprecated internal type name because much of the codebase still uses it
// while the user-facing config is moving to `projects`.
type Session struct {
	Title       string            `toml:"title"`
	Directory   string            `toml:"directory"`
	Profile     string            `toml:"profile"`
	Account     string            `toml:"account"`
	Args        []string          `toml:"args"`         // preferred per-project args
	ClaudeFlags []string          `toml:"claude_flags"` // legacy alias for args
	Env         map[string]string `toml:"env"`
	Groups      []string          `toml:"groups"`

	// Archived keeps a project in config.toml without offering it: the
	// launcher, `project list`, and `project launch` leave it out, and the
	// directory checks in `config validate` and `doctor` do not warn about
	// it, since a project kept for later commonly names a checkout that is
	// gone. It decides nothing about authorization — overseer policy still
	// reads an archived project's declarations, so archiving one can never
	// lift an exclusion — and session rows are still labelled by it.
	Archived bool `toml:"archived"`

	// ASLOverseer is the project's explicit opt-in to overseer supervision of
	// its agent-session-loop runs. *bool rather than bool because the three
	// states are not interchangeable to anything that has to justify acting on
	// someone's repository: omitted is "never asked", explicit false is "asked
	// and declined", and only explicit true is consent. Nothing may collapse
	// the first two into a default, and installation and the overseer itself
	// must never write this key — enrollment is the operator's decision, made
	// in their own config file.
	//
	// Only explicit true grants supervision (see ASLOverseerValue), so an
	// unreadable, absent, or malformed value fails closed. The pointer is
	// deep-copied by cloneSessions so the deprecated [[sessions]] alias can
	// never mutate the canonical [[projects]] answer.
	ASLOverseer *bool `toml:"asl_overseer"`
}

// HooksConfig is the top-level [hooks] table.
type HooksConfig struct {
	Overrides map[string]AccountHookOverride `toml:"overrides"`
}

// AccountHookOverride holds per-account hook customizations.
type AccountHookOverride struct {
	DisabledEvents []string `toml:"disabled_events"`
}

// validSorts is the set of allowed sort values.
var validSorts = map[string]bool{
	"alpha": true, "account": true,
}

// validPreviewDirections is the set of allowed preview directions.
var validPreviewDirections = map[string]bool{
	"horizontal": true, "vertical": true,
}

// ValidColor reports whether s is a valid palette color name. The palette is
// the only list of colors: a name added to palette.json is valid here without
// a second edit.
func ValidColor(s string) bool {
	_, err := palette.Lookup(s)
	return err == nil
}

// validColorsHint is the "→ valid colors: …" line a color error ends with,
// listing the palette's names in sorted order.
func validColorsHint() string {
	return "\n  → valid colors: " + strings.Join(palette.Names(), ", ")
}

// ValidSort reports whether s is a valid sort value.
func ValidSort(s string) bool { return validSorts[s] }

// ValidPreviewDirection reports whether s is a valid preview direction.
func ValidPreviewDirection(s string) bool { return validPreviewDirections[s] }

// EffectiveArgs returns the normalized default args, preserving legacy
// claude_flags behavior when args is unset.
func (d Defaults) EffectiveArgs() []string {
	if len(d.Args) > 0 {
		return d.Args
	}
	return d.ClaudeFlags
}

// EffectiveHarness returns the normalized harness for the profile.
func (a Account) EffectiveHarness() string {
	return harness.Normalize(a.Harness)
}

// HarnessEmoji returns the configured tab-title emoji badge for the named
// harness, or "" if none is set. Normalizes the harness name so callers
// can pass raw or effective harness names interchangeably.
func (c *Config) HarnessEmoji(name string) string {
	if c == nil {
		return ""
	}
	return c.HarnessEmojis[harness.Normalize(name)]
}

// HarnessIcons returns the distinct configured harness emojis, longest first,
// so the first one a title starts with is the badge that title carries.
func (c *Config) HarnessIcons() []string {
	if c == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(c.HarnessEmojis))
	icons := make([]string, 0, len(c.HarnessEmojis))
	for _, icon := range c.HarnessEmojis {
		if _, ok := seen[icon]; ok || icon == "" {
			continue
		}
		seen[icon] = struct{}{}
		icons = append(icons, icon)
	}
	sort.Slice(icons, func(i, j int) bool {
		if len(icons[i]) != len(icons[j]) {
			return len(icons[i]) > len(icons[j])
		}
		return icons[i] < icons[j]
	})
	return icons
}

// HarnessColor returns the configured UI color for the named harness, or ""
// if none is set. Normalizes the harness name so callers can pass raw or
// effective harness names interchangeably.
func (c *Config) HarnessColor(name string) string {
	if c == nil {
		return ""
	}
	return c.HarnessColors[harness.Normalize(name)]
}

// ProfileColor returns the palette color name configured on the matched
// profile. Returns "" when no profile matches; validation guarantees a
// non-empty Color for every matched profile.
func (c *Config) ProfileColor(profileName string) string {
	if c == nil {
		return ""
	}
	for _, p := range c.Profiles {
		if strings.EqualFold(p.Name, profileName) {
			return p.Color
		}
	}
	return ""
}

// DefaultProfileFor returns the configured default profile name for the
// project whose title matches projectTitle, or "" if none matches.
// Override-aware callers use this to look up the project's identity color
// after the in-memory session has been rewritten by sessionWithProfile.
// Matches case-sensitively because project titles are user-authored and used
// as the dedup key elsewhere.
func (c *Config) DefaultProfileFor(projectTitle string) string {
	if c == nil || projectTitle == "" {
		return ""
	}
	for _, p := range c.Projects {
		if p.Title == projectTitle {
			return p.EffectiveProfile()
		}
	}
	return ""
}

// EffectiveHomeDir returns the normalized profile home/config directory.
func (a Account) EffectiveHomeDir() string {
	if a.HomeDir != "" {
		return a.HomeDir
	}
	if a.ConfigDir != "" {
		return a.ConfigDir
	}
	return harness.DefaultHomeDir(a.EffectiveHarness())
}

// EffectiveProfile returns the normalized profile name for the project.
func (s Session) EffectiveProfile() string {
	if s.Profile != "" {
		return s.Profile
	}
	return s.Account
}

// ASLOverseerValue reports whether the project opted in to overseer
// supervision. Unlike the other pointer booleans in this file, an omitted key
// means false: those toggles default to their safe observable behavior, and the
// safe behavior for supervision of someone else's repository is to stay out of
// it. False, omitted, and unconfigured are all "excluded"; callers that must
// tell them apart read the ASLOverseer pointer directly.
func (s Session) ASLOverseerValue() bool {
	return s.ASLOverseer != nil && *s.ASLOverseer
}

// ASLOverseerConfigured reports whether the project stated an answer at all.
// It separates "declined" from "never asked" for diagnostics and enrollment
// surfaces; it does not grant anything on its own.
func (s Session) ASLOverseerConfigured() bool { return s.ASLOverseer != nil }

// EffectiveArgs returns the normalized per-project args, preferring args over
// legacy claude_flags.
func (s Session) EffectiveArgs() []string {
	if len(s.Args) > 0 {
		return s.Args
	}
	return s.ClaudeFlags
}
