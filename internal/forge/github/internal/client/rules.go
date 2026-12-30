// This file reads the main branch's settings and rules from GitHub's response
// into zk's summary of the main branch.

package client

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
)

// mainRef is the GraphQL wire form of the main branch:
// ref(qualifiedName: ...).
type mainRef struct {
	Target *struct {
		OID      string          `json:"oid"`
		Settings json.RawMessage `json:"settings"`
	} `json:"target"`
	Rules                *rulesPage            `json:"rules"`
	BranchProtectionRule *branchProtectionRule `json:"branchProtectionRule"`
	RefUpdateRule        *refUpdateRule        `json:"refUpdateRule"`
}

type rulesPage struct {
	TotalCount int `json:"totalCount"`
	PageInfo   struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pageInfo"`
	Nodes []*refRule `json:"nodes"`
}

type refRule struct {
	Type       string `json:"type"`
	Parameters *struct {
		RequiredStatusChecks *[]struct {
			Context       string `json:"context"`
			IntegrationID *int64 `json:"integrationId"`
		} `json:"requiredStatusChecks"`
	} `json:"parameters"`
}

type classicCheck struct {
	Context string `json:"context"`
	App     *struct {
		DatabaseID int64 `json:"databaseId"`
	} `json:"app"`
}

type branchProtectionRule struct {
	RequiresStatusChecks bool            `json:"requiresStatusChecks"`
	RequiredStatusChecks *[]classicCheck `json:"requiredStatusChecks"`
	Contexts             *[]string       `json:"requiredStatusCheckContexts"`
}

type refUpdateRule struct {
	RequiredStatusCheckContexts []string `json:"requiredStatusCheckContexts"`
}

// parse turns the GraphQL ref of the main branch into its summary. Missing,
// malformed or truncated evidence never produces a known empty rule set.
func (r *mainRef) parse() mainbranch.Summary {
	if r == nil || r.Target == nil || r.Target.OID == "" {
		return mainbranch.Summary{}
	}
	status, blobID, text := parseSettings(r.Target.Settings)
	rulesStatus, checks := parseRules(r)
	return mainbranch.Summary{
		SHA:            r.Target.OID,
		SettingsStatus: status,
		SettingsBlobID: blobID,
		SettingsText:   text,
		RulesStatus:    rulesStatus,
		RequiredChecks: checks,
	}
}

// parseRules extracts sorted required status checks from active ref rules and
// classic branch protection.
func parseRules(
	r *mainRef,
) (mainbranch.RulesStatus, []mainbranch.RequiredCheck) {
	if r.Rules == nil || r.Rules.Nodes == nil {
		return mainbranch.RulesUnknown, nil
	}
	if r.Rules.PageInfo.HasNextPage ||
		r.Rules.TotalCount > len(r.Rules.Nodes) {
		return mainbranch.RulesTruncated, nil
	}
	checks, ok := extractRefChecks(r.Rules.Nodes)
	if !ok {
		return mainbranch.RulesUnknown, nil
	}
	checks, ok = mergeBranchProtection(
		checks, r.BranchProtectionRule, r.RefUpdateRule,
	)
	if !ok {
		return mainbranch.RulesUnknown, nil
	}
	slices.SortFunc(checks, func(a, b mainbranch.RequiredCheck) int {
		return cmp.Or(
			cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.AppID, b.AppID),
		)
	})
	return mainbranch.RulesKnown, slices.Compact(checks)
}

// parseSettings decodes the .zhongkui/config.toml tree entry of the main
// branch.
func parseSettings(
	raw json.RawMessage,
) (mainbranch.SettingsStatus, string, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return mainbranch.SettingsUnknown, "", ""
	}
	if string(trimmed) == "null" {
		return mainbranch.SettingsMissing, "", ""
	}
	var entry struct {
		Type   string `json:"type"`
		OID    string `json:"oid"`
		Object *struct {
			OID         string  `json:"oid"`
			Text        *string `json:"text"`
			IsBinary    bool    `json:"isBinary"`
			IsTruncated bool    `json:"isTruncated"`
		} `json:"object"`
	}
	if err := json.Unmarshal(trimmed, &entry); err != nil ||
		entry.Type != "blob" || entry.Object == nil ||
		entry.Object.IsBinary || entry.Object.IsTruncated ||
		entry.Object.Text == nil {
		return mainbranch.SettingsUnreadable, "", ""
	}
	blobID := cmp.Or(entry.Object.OID, entry.OID)
	if blobID == "" {
		return mainbranch.SettingsUnreadable, "", ""
	}
	return mainbranch.SettingsPresent, blobID, *entry.Object.Text
}

// extractRefChecks collects required status checks from active ruleset rules.
func extractRefChecks(nodes []*refRule) ([]mainbranch.RequiredCheck, bool) {
	var checks []mainbranch.RequiredCheck
	for _, n := range nodes {
		if n == nil {
			return nil, false
		}
		if n.Type != "REQUIRED_STATUS_CHECKS" {
			continue
		}
		if n.Parameters == nil || n.Parameters.RequiredStatusChecks == nil {
			return nil, false
		}
		for _, sc := range *n.Parameters.RequiredStatusChecks {
			if sc.Context == "" {
				return nil, false
			}
			var appID int64
			if sc.IntegrationID != nil && *sc.IntegrationID > 0 {
				appID = *sc.IntegrationID
			}
			checks = append(checks, mainbranch.RequiredCheck{
				Name: sc.Context, AppID: appID,
			})
		}
	}
	return checks, true
}

// mergeBranchProtection adds classic branch protection checks when readable,
// or reports false if classic protection could add unreadable checks.
func mergeBranchProtection(
	checks []mainbranch.RequiredCheck, bp *branchProtectionRule,
	ref *refUpdateRule,
) ([]mainbranch.RequiredCheck, bool) {
	if bp == nil {
		return checks, ref == nil || len(ref.RequiredStatusCheckContexts) == 0
	}
	if !bp.RequiresStatusChecks {
		return checks, true
	}
	if bp.RequiredStatusChecks == nil && bp.Contexts == nil {
		return nil, false
	}
	checks, seen, ok := appendClassicChecks(checks, bp.RequiredStatusChecks)
	if !ok {
		return nil, false
	}
	return appendClassicContexts(checks, seen, bp.Contexts)
}

func appendClassicChecks(
	checks []mainbranch.RequiredCheck, list *[]classicCheck,
) ([]mainbranch.RequiredCheck, map[string]bool, bool) {
	seen := map[string]bool{}
	if list == nil {
		return checks, seen, true
	}
	for _, sc := range *list {
		if sc.Context == "" {
			return nil, nil, false
		}
		var appID int64
		if sc.App != nil && sc.App.DatabaseID > 0 {
			appID = sc.App.DatabaseID
		}
		checks = append(checks, mainbranch.RequiredCheck{
			Name: sc.Context, AppID: appID,
		})
		seen[sc.Context] = true
	}
	return checks, seen, true
}

func appendClassicContexts(
	checks []mainbranch.RequiredCheck, seen map[string]bool,
	contexts *[]string,
) ([]mainbranch.RequiredCheck, bool) {
	if contexts == nil {
		return checks, true
	}
	for _, name := range *contexts {
		if name == "" {
			return nil, false
		}
		if !seen[name] {
			checks = append(checks, mainbranch.RequiredCheck{Name: name})
		}
	}
	return checks, true
}
