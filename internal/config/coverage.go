// The coverage settings of .zhongkui/config.toml: the default threshold, the
// folders left out, and the folders with a threshold of their own.

package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Coverage is the [coverage] table. It is optional, and so is everything in
// it.
type Coverage struct {
	// Threshold is the default, in percent, or nil when it is not set.
	Threshold *int
	// Exclude lists the folders left out.
	Exclude []Area
	// Overrides lists the folders with a threshold of their own, sorted by
	// name. No two have the same name.
	Overrides []Override
}

// Area is a folder, alone or with everything below it.
type Area struct {
	// Name is the entry as written, such as ./internal/check/...
	Name string
	// Folder is the folder's path from the top directory, ending in a slash,
	// or "" for the top directory itself.
	Folder string
	// Below is whether the area takes in what is below the folder too.
	Below bool
}

// Override is an area and the threshold it has instead of the default, in
// percent.
type Override struct {
	Area
	Threshold int
}

type rawCoverage struct {
	Threshold *int           `toml:"threshold"`
	Exclude   []string       `toml:"exclude"`
	Overrides map[string]int `toml:"overrides"`
}

// validateCoverage validates the [coverage] table. Strict decoding has
// already refused an override given twice and a threshold that is not a whole
// number.
func validateCoverage(raw rawCoverage) (Coverage, error) {
	if raw.Threshold != nil {
		err := validateThreshold("coverage.threshold", *raw.Threshold)
		if err != nil {
			return Coverage{}, err
		}
	}
	cfg := Coverage{Threshold: raw.Threshold}
	for _, entry := range raw.Exclude {
		area, err := parseArea("coverage.exclude", entry)
		if err != nil {
			return Coverage{}, err
		}
		cfg.Exclude = append(cfg.Exclude, area)
	}
	for _, entry := range slices.Sorted(maps.Keys(raw.Overrides)) {
		area, err := parseArea("coverage.overrides", entry)
		if err != nil {
			return Coverage{}, err
		}
		percent := raw.Overrides[entry]
		name := fmt.Sprintf("coverage.overrides.%q", entry)
		if err := validateThreshold(name, percent); err != nil {
			return Coverage{}, err
		}
		cfg.Overrides = append(cfg.Overrides,
			Override{Area: area, Threshold: percent})
	}
	return cfg, nil
}

// validateThreshold checks percent, the threshold that the setting name
// holds.
func validateThreshold(name string, percent int) error {
	if percent < 0 || percent > 100 {
		return fmt.Errorf("%s must be from 0 to 100, not %d", name, percent)
	}
	return nil
}

// parseArea reads entry, a folder in the list that setting names. It is
// written as the go command takes packages: ./folder is that folder alone,
// ./folder/... is that folder and everything below it, and . and ./... are the
// same for the top directory. No other pattern counts, so an area has only one
// name.
func parseArea(setting, entry string) (Area, error) {
	path, below := strings.CutSuffix(entry, "/...")
	if path == "." {
		return Area{Name: entry, Below: below}, nil
	}
	folder, ok := strings.CutPrefix(path, "./")
	if !ok || invalidPattern(folder) || strings.Contains(folder, "*") ||
		strings.Contains(folder, "...") {
		return Area{}, fmt.Errorf("%s has malformed folder %q: "+
			"write ., ./..., ./folder/... or ./folder", setting, entry)
	}
	return Area{Name: entry, Folder: folder + "/", Below: below}, nil
}
