package forge

import "strings"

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

// MainBranches maps each followed repository name, in lower case, to what zk
// knows of its main branch.
type MainBranches map[string]MainBranch

// Of returns what m knows of repository's main branch, whatever its case, or
// the zero value when absent.
func (m MainBranches) Of(repository string) MainBranch {
	return m[strings.ToLower(repository)]
}
