package forge

import (
	"errors"
	"fmt"
	"strings"
)

// ErrMainBranches is wrapped by errors for damaged stored main-branch data.
var ErrMainBranches = errors.New("invalid main branch data")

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

// MainBranch is what zk knows of a followed repository's main branch.
type MainBranch struct {
	SHA            string
	Settings       Settings
	SettingsText   string
	Rules          Rules
	RequiredChecks []RequiredCheck
}

// Validate checks m's invariants and nested required checks.
func (m MainBranch) Validate() error {
	switch m.Settings {
	case SettingsUnknown, SettingsMissing, SettingsPresent, SettingsUnreadable:
	default:
		return fmt.Errorf(
			"%w: unknown main settings %q", ErrPullRequest, m.Settings,
		)
	}
	switch m.Rules {
	case RulesUnknown, RulesKnown, RulesTruncated:
	default:
		return fmt.Errorf(
			"%w: unknown main rules %q", ErrPullRequest, m.Rules,
		)
	}
	for _, rc := range m.RequiredChecks {
		if err := rc.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// IsZero reports whether m is the zero value.
func (m MainBranch) IsZero() bool {
	return m.SHA == "" && m.Settings == "" && m.SettingsText == "" &&
		m.Rules == "" && len(m.RequiredChecks) == 0
}

// MainBranches maps each followed repository name, in lower case, to what zk
// knows of its main branch.
type MainBranches map[string]MainBranch

// NewMainBranches validates entries, lowercases repository keys, and rejects
// blank, NUL-containing, or case-insensitive duplicate keys.
func NewMainBranches(entries map[string]MainBranch) (MainBranches, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	out := make(MainBranches, len(entries))
	for repo, branch := range entries {
		if strings.TrimSpace(repo) == "" || strings.ContainsRune(repo, 0) {
			return nil, fmt.Errorf(
				"%w: invalid main branch repository %q", ErrRepository, repo,
			)
		}
		key := strings.ToLower(repo)
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf(
				"%w: duplicate main branch repository %q", ErrRepository, repo,
			)
		}
		if err := branch.Validate(); err != nil {
			return nil, fmt.Errorf("main branch %q: %w", repo, err)
		}
		out[key] = branch
	}
	return out, nil
}

// Of returns what m knows of repository's main branch, whatever its case, or
// the zero value when absent.
func (m MainBranches) Of(repository string) MainBranch {
	return m[strings.ToLower(repository)]
}
