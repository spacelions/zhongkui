package forge

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Settings is whether main's .zhongkui/config.toml was read.
type Settings string

// The states of main's settings.
const (
	SettingsUnknown    Settings = ""
	SettingsMissing    Settings = "missing"
	SettingsPresent    Settings = "present"
	SettingsUnreadable Settings = "unreadable"
)

// Rules is whether main's required checks were read.
type Rules string

// The states of main's rules.
const (
	RulesUnknown   Rules = ""
	RulesKnown     Rules = "known"
	RulesTruncated Rules = "truncated"
)

// MainBranchInput holds the fields used to construct a validated MainBranch.
type MainBranchInput struct {
	SHA            string
	Settings       Settings
	SettingsText   string
	Rules          Rules
	RequiredChecks []RequiredCheck
}

// MainBranch is what zk knows of a followed repository's main branch.
type MainBranch struct {
	data MainBranchInput
}

// NewMainBranch validates in and returns a MainBranch with RequiredChecks
// cloned.
func NewMainBranch(in MainBranchInput) (MainBranch, error) {
	switch in.Settings {
	case SettingsUnknown, SettingsMissing, SettingsPresent, SettingsUnreadable:
	default:
		return MainBranch{}, fmt.Errorf(
			"%w: unknown main settings %q", ErrPullRequest, in.Settings,
		)
	}
	switch in.Rules {
	case RulesUnknown, RulesKnown, RulesTruncated:
	default:
		return MainBranch{}, fmt.Errorf(
			"%w: unknown main rules %q", ErrPullRequest, in.Rules,
		)
	}
	in.RequiredChecks = slices.Clone(in.RequiredChecks)
	return MainBranch{data: in}, nil
}

// SHA returns the main branch's commit hash.
func (m MainBranch) SHA() string { return m.data.SHA }

// Settings returns whether main's config file was read.
func (m MainBranch) Settings() Settings { return m.data.Settings }

// SettingsText returns main's config file text when present.
func (m MainBranch) SettingsText() string { return m.data.SettingsText }

// Rules returns whether main's required checks were read.
func (m MainBranch) Rules() Rules { return m.data.Rules }

// RequiredChecks returns a copy of main's required checks.
func (m MainBranch) RequiredChecks() []RequiredCheck {
	return slices.Clone(m.data.RequiredChecks)
}

// IsZero reports whether m is the zero value.
func (m MainBranch) IsZero() bool {
	return m.data.SHA == "" && m.data.Settings == "" &&
		m.data.SettingsText == "" && m.data.Rules == "" &&
		len(m.data.RequiredChecks) == 0
}

// MainBranches maps each followed repository name, in lower case, to what zk
// knows of its main branch.
type MainBranches struct {
	byRepo map[string]MainBranch
}

// NewMainBranches validates entries, lowercases repository keys, rejects blank
// and case-insensitive duplicate keys, and clones the map.
func NewMainBranches(entries map[string]MainBranch) (MainBranches, error) {
	if len(entries) == 0 {
		return MainBranches{}, nil
	}
	byRepo := make(map[string]MainBranch, len(entries))
	for _, repo := range slices.Sorted(maps.Keys(entries)) {
		if strings.TrimSpace(repo) == "" {
			return MainBranches{}, fmt.Errorf(
				"%w: main branch repository is empty", ErrPullRequest,
			)
		}
		if strings.ContainsRune(repo, 0) {
			return MainBranches{}, fmt.Errorf(
				"%w: main branch repository contains NUL byte", ErrPullRequest,
			)
		}
		key := strings.ToLower(repo)
		if _, dup := byRepo[key]; dup {
			return MainBranches{}, fmt.Errorf(
				"%w: duplicate main branch repository %q", ErrPullRequest, repo,
			)
		}
		byRepo[key] = entries[repo]
	}
	return MainBranches{byRepo: byRepo}, nil
}

// Of returns what m knows of repository's main branch, whatever its case, or
// the zero value when absent.
func (m MainBranches) Of(repository string) MainBranch {
	return m.byRepo[strings.ToLower(repository)]
}

// All returns a cloned map of repository keys to MainBranch values.
func (m MainBranches) All() map[string]MainBranch {
	return maps.Clone(m.byRepo)
}

// IsZero reports whether m holds no entries.
func (m MainBranches) IsZero() bool {
	return len(m.byRepo) == 0
}
