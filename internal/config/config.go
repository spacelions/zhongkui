// Package config parses zk's settings, .zhongkui/config.toml, from the bytes
// it is given; it never opens files. Verification hands it the base
// branch's copy, so a pull request cannot change the settings it is judged
// by.
//
// Decoding is strict: a key the settings do not define is an error, like
// invalid TOML or a value of the wrong type. The error names the file and
// the commit it came from, then quotes the line and marks the spot.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Path is where the settings live, from the repository's top directory.
const Path = ".zhongkui/config.toml"

// The valid fact names in [questions."the security needs a review"].yes_if.
const (
	FactChangedFiles = "changed files"
	FactAddedLines   = "added lines"
)

// Config is the content of .zhongkui/config.toml.
type Config struct {
	Commands  Commands  `toml:"commands"`
	Coverage  Coverage  `toml:"coverage"`
	Protected Protected `toml:"protected"`
	Roles     Roles     `toml:"roles"`
	Questions Questions `toml:"questions"`
}

// Commands are the commands that must pass.
type Commands struct {
	Build    string   `toml:"build"`
	Lint     string   `toml:"lint"`
	Test     string   `toml:"test"`
	Security []string `toml:"security"`
}

// Coverage is the coverage threshold, in percent, and the packages left out.
type Coverage struct {
	Threshold int      `toml:"threshold"`
	Exclude   []string `toml:"exclude"`
}

// Protected lists the protected documents and the other protected files.
type Protected struct {
	Documents []string `toml:"documents"`
	Files     []string `toml:"files"`
}

// Roles names the agent that plays each role.
type Roles struct {
	Coding     Role       `toml:"coding"`
	Fixing     FixingRole `toml:"fixing"`
	Conflicts  Role       `toml:"conflicts"`
	Acceptance Role       `toml:"acceptance"`
	Rules      Role       `toml:"rules"`
}

// Role is the vendor and model of one role.
type Role struct {
	Vendor string `toml:"vendor"`
	Model  string `toml:"model"`
}

// FixingRole is the fixing role: a vendor and model, a stronger model for
// later rounds, and the most rounds before the maintainer takes over.
type FixingRole struct {
	Vendor        string `toml:"vendor"`
	Model         string `toml:"model"`
	StrongerModel string `toml:"stronger_model"`
	MaxRounds     int    `toml:"max_rounds"`
}

// Questions holds optional mechanical scan rules for workflow questions.
type Questions struct {
	SecurityReview *Question `toml:"the security needs a review"`
}

// Question holds the conditions that answer a question yes.
type Question struct {
	YesIf []Rule `toml:"yes_if"`
}

// Rule is one mechanical condition in a question's yes_if list.
type Rule struct {
	Fact     string   `toml:"fact"`
	Matches  []string `toml:"matches"`
	Contains []string `toml:"contains"`
}

type rawRule struct {
	Fact     string    `toml:"fact"`
	Matches  *[]string `toml:"matches"`
	Contains *[]string `toml:"contains"`
}

type rawConfig struct {
	Commands  Commands  `toml:"commands"`
	Coverage  Coverage  `toml:"coverage"`
	Protected Protected `toml:"protected"`
	Roles     struct {
		Coding     *Role       `toml:"coding"`
		Fixing     *FixingRole `toml:"fixing"`
		Conflicts  *Role       `toml:"conflicts"`
		Acceptance *Role       `toml:"acceptance"`
		Rules      *Role       `toml:"rules"`
	} `toml:"roles"`
	Questions struct {
		SecurityReview *struct {
			YesIf []rawRule `toml:"yes_if"`
		} `toml:"the security needs a review"`
	} `toml:"questions"`
}

// Parse decodes and validates the settings in data, the content of Path on
// the commit that rev names, which its error names too.
func Parse(data []byte, rev string) (Config, error) {
	var raw rawConfig
	decoder := toml.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("%s on %s:\n%w", Path, rev, quoted(err))
	}
	roles, err := validateRoles(raw)
	var questions Questions
	if err == nil && raw.Questions.SecurityReview != nil {
		questions.SecurityReview, err = validateSecurityQuestion(
			raw.Questions.SecurityReview.YesIf,
		)
	}
	if err != nil {
		return Config{}, fmt.Errorf("%s on %s:\n%w", Path, rev, err)
	}
	return Config{
		Commands: raw.Commands, Coverage: raw.Coverage,
		Protected: raw.Protected, Roles: roles, Questions: questions,
	}, nil
}

func validateRoles(raw rawConfig) (Roles, error) {
	var roles Roles
	var err error
	if roles.Coding, err = validateRole("coding", raw.Roles.Coding); err != nil {
		return Roles{}, err
	}
	if roles.Fixing, err = validateFixing(raw.Roles.Fixing); err != nil {
		return Roles{}, err
	}
	roles.Conflicts, err = validateRole("conflicts", raw.Roles.Conflicts)
	if err != nil {
		return Roles{}, err
	}
	if roles.Rules, err = validateRole("rules", raw.Roles.Rules); err != nil {
		return Roles{}, err
	}
	roles.Acceptance, err = validateAcceptance(raw.Roles.Acceptance, roles)
	return roles, err
}

func validateRole(name string, r *Role) (Role, error) {
	if r == nil {
		return Role{}, nil
	}
	if !validToken(r.Vendor) {
		return Role{}, fmt.Errorf("roles.%s.vendor must be set", name)
	}
	if !validToken(r.Model) {
		return Role{}, fmt.Errorf("roles.%s.model must be set", name)
	}
	return *r, nil
}

func validateFixing(r *FixingRole) (FixingRole, error) {
	if r == nil {
		return FixingRole{}, nil
	}
	base := Role{Vendor: r.Vendor, Model: r.Model}
	if _, err := validateRole("fixing", &base); err != nil {
		return FixingRole{}, err
	}
	if r.StrongerModel != "" && !validToken(r.StrongerModel) {
		return FixingRole{}, errors.New("roles.fixing.stronger_model is bad")
	}
	if r.MaxRounds < 0 {
		return FixingRole{}, errors.New("roles.fixing.max_rounds must be >= 0")
	}
	return *r, nil
}

func validateAcceptance(r *Role, roles Roles) (Role, error) {
	acc, err := validateRole("acceptance", r)
	if err != nil || r == nil {
		return acc, err
	}
	if acc.Vendor != "gemini" {
		return Role{}, fmt.Errorf(
			"roles.acceptance.vendor %q is not gemini", acc.Vendor,
		)
	}
	suffix, ok := strings.CutPrefix(acc.Model, "gemini-")
	if !ok || suffix == "" ||
		strings.Contains(strings.ToLower(acc.Model), "claude") {
		return Role{}, fmt.Errorf(
			"roles.acceptance.model %q must be in the gemini- family",
			acc.Model,
		)
	}
	for _, other := range []struct{ name, vendor string }{
		{"coding", roles.Coding.Vendor},
		{"fixing", roles.Fixing.Vendor},
		{"conflicts", roles.Conflicts.Vendor},
	} {
		if strings.EqualFold(acc.Vendor, other.vendor) {
			return Role{}, fmt.Errorf(
				"roles.acceptance.vendor matches roles.%s.vendor", other.name,
			)
		}
	}
	return acc, nil
}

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

func validToken(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r == 0x7f
	})
}

func invalidPattern(pattern string) bool {
	if strings.TrimSpace(pattern) == "" || strings.Contains(pattern, `\`) ||
		strings.ContainsFunc(pattern, func(r rune) bool {
			return r < ' ' || r == 0x7f
		}) {
		return true
	}
	for seg := range strings.SplitSeq(pattern, "/") {
		if seg == "" || seg == "." || seg == ".." ||
			(strings.Contains(seg, "**") && seg != "**") {
			return true
		}
	}
	return false
}

func quoted(err error) error {
	var detail fmt.Stringer
	if errors.As(err, &detail) {
		err = errors.New(detail.String())
	}
	return err
}
