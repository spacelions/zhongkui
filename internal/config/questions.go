// Validation of mechanical workflow question rules and glob path patterns
// shared across .zhongkui/config.toml settings.

package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

func validateSecurityQuestion(raw []rawRule) (*Question, error) {
	if len(raw) == 0 {
		return nil, errors.New("security review yes_if must not be empty")
	}
	rules := make([]Rule, 0, len(raw))
	for _, r := range raw {
		rule, err := validateRule(r)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return &Question{YesIf: rules}, nil
}

func validateRule(r rawRule) (Rule, error) {
	if r.Matches != nil && r.Contains != nil {
		return Rule{}, errors.New("yes_if entry cannot mix matches and contains")
	}
	switch r.Fact {
	case FactChangedFiles:
		if r.Matches == nil || len(*r.Matches) == 0 {
			return Rule{}, errors.New("changed files requires non-empty matches")
		}
		if i := slices.IndexFunc(*r.Matches, invalidPattern); i >= 0 {
			return Rule{}, fmt.Errorf("malformed pattern %q", (*r.Matches)[i])
		}
		return Rule{Fact: r.Fact, Matches: *r.Matches}, nil
	case FactAddedLines:
		if r.Contains == nil || len(*r.Contains) == 0 {
			return Rule{}, errors.New("added lines requires non-empty contains")
		}
		if slices.Contains(*r.Contains, "") {
			return Rule{}, errors.New("contains must not include empty text")
		}
		return Rule{Fact: r.Fact, Contains: *r.Contains}, nil
	default:
		return Rule{}, fmt.Errorf("unknown yes_if fact %q", r.Fact)
	}
}

func invalidPattern(p string) bool {
	if strings.TrimSpace(p) == "" || strings.ContainsAny(p, `\?[]{}`) ||
		strings.ContainsFunc(p, func(r rune) bool {
			return r < ' ' || r == 0x7f
		}) {
		return true
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." ||
			(strings.Contains(seg, "**") && seg != "**") {
			return true
		}
	}
	return false
}
