// Package config parses zk's settings, .zhongkui/config.toml, from the bytes
// it is given; it never opens files. Verification hands it the base
// branch's copy, so a pull request cannot change the settings it is judged
// by.
//
// Decoding is strict: a key the settings do not define is an error, like
// invalid TOML or a value of the wrong type. The error names the file and
// the commit it came from, then quotes the line and marks the spot. Values
// are not checked yet: each check comes with the first code that reads the
// value.
//
// The keys of the [commands] table name the parts of the checks, build,
// lint, test and security, which Parts lists in the table's order, the
// one place that list is written. Commands.Declared gives the commands
// that one part declares: an empty command is not declared, so a part
// whose commands are all missing or empty declares none.
package config

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/pelletier/go-toml/v2"
)

// Path is where the settings live, from the repository's top directory.
const Path = ".zhongkui/config.toml"

// Config is the content of .zhongkui/config.toml.
type Config struct {
	Commands  Commands  `toml:"commands"`
	Coverage  Coverage  `toml:"coverage"`
	Protected Protected `toml:"protected"`
	Roles     Roles     `toml:"roles"`
}

// Commands are the commands that must pass.
type Commands struct {
	Build    string   `toml:"build"`
	Lint     string   `toml:"lint"`
	Test     string   `toml:"test"`
	Security []string `toml:"security"`
}

// part is one key of the [commands] table, with its commands as written.
type part struct {
	name  string
	lines []string
}

// parts returns the parts of c, one per key of the [commands] table, in
// the table's order.
func (c Commands) parts() []part {
	return []part{
		{name: "build", lines: []string{c.Build}},
		{name: "lint", lines: []string{c.Lint}},
		{name: "test", lines: []string{c.Test}},
		{name: "security", lines: c.Security},
	}
}

// Parts returns the names of the parts of the checks: the keys of the
// [commands] table, in the table's order.
func Parts() []string {
	var names []string
	for _, p := range (Commands{}).parts() {
		names = append(names, p.name)
	}
	return names
}

// Declared returns the commands that c declares for part, one of Parts,
// each as written, in the order listed. An empty command is not declared,
// so the list can be empty. A name that Parts does not list declares
// nothing.
func (c Commands) Declared(part string) []string {
	var lines []string
	for _, p := range c.parts() {
		if p.name != part {
			continue
		}
		for _, line := range p.lines {
			if line != "" {
				lines = append(lines, line)
			}
		}
	}
	return lines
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

// Parse decodes the settings in data, the content of Path on the commit
// that rev names, which its error names too.
func Parse(data []byte, rev string) (Config, error) {
	var c Config
	decoder := toml.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("%s on %s:\n%w", Path, rev, quoted(err))
	}
	return c, nil
}

// quoted returns go-toml's error with the offending line quoted and the
// spot marked. go-toml's errors give that in String; Error says only what
// went wrong, and for an unknown key not even which key.
func quoted(err error) error {
	var detail fmt.Stringer
	if errors.As(err, &detail) {
		err = errors.New(detail.String())
	}
	return err
}
