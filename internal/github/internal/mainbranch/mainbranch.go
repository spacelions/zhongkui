// Package mainbranch holds zk's summary of a repository's main branch: its
// pinned commit, its settings file and the checks that it requires. The
// client builds it from GitHub's rules; its JSON form is zk's own.
package mainbranch

// SettingsStatus says what GitHub returned for .zhongkui/config.toml on the
// main branch.
type SettingsStatus string

const (
	// SettingsUnknown means GitHub did not supply the main branch or its
	// settings entry.
	SettingsUnknown SettingsStatus = ""
	// SettingsMissing means the main branch has no .zhongkui/config.toml.
	SettingsMissing SettingsStatus = "missing"
	// SettingsPresent means .zhongkui/config.toml came back as readable text.
	SettingsPresent SettingsStatus = "present"
	// SettingsUnreadable means the entry exists on the main branch but is not
	// a readable text blob (for example, a directory, binary or truncated
	// blob).
	SettingsUnreadable SettingsStatus = "unreadable"
)

// RulesStatus says whether the main branch's required checks were read
// completely.
type RulesStatus string

const (
	// RulesUnknown means rules were absent, malformed or could not be read
	// completely, including unreadable classic branch protection.
	RulesUnknown RulesStatus = ""
	// RulesKnown means all active ref rules and classic branch protection were
	// read completely.
	RulesKnown RulesStatus = "known"
	// RulesTruncated means the main branch had more than 100 active ref rules.
	RulesTruncated RulesStatus = "truncated"
)

// RequiredCheck is one status check that the main branch requires. AppID is
// the GitHub App database ID when required from a specific app, or 0 when any
// source counts.
type RequiredCheck struct {
	Name  string `json:"name"`
	AppID int64  `json:"appId,omitempty"`
}

// Summary holds the main branch's pinned commit, settings blob and required
// checks, read on a poll of GitHub.
type Summary struct {
	// SHA is the main branch's target commit OID, or "" when GitHub did not
	// return the branch.
	SHA            string          `json:"sha,omitempty"`
	SettingsStatus SettingsStatus  `json:"settingsStatus,omitempty"`
	SettingsBlobID string          `json:"settingsBlobId,omitempty"`
	SettingsText   string          `json:"settingsText,omitempty"`
	RulesStatus    RulesStatus     `json:"rulesStatus,omitempty"`
	RequiredChecks []RequiredCheck `json:"requiredChecks,omitempty"`
}
