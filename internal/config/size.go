// Product code size limit settings for .zhongkui/config.toml: validates the
// optional [size] table, requiring a positive line limit and well-formed
// exclusion patterns whenever the table is present.

package config

import (
	"errors"
	"fmt"
	"slices"
)

// Size holds the optional product code size limit and the path patterns left
// out of the line count. When [size] is omitted, MaxAddedLines is 0 and the
// check does not run.
type Size struct {
	MaxAddedLines int      `toml:"max_added_lines"`
	Exclude       []string `toml:"exclude"`
}

type rawSize struct {
	MaxAddedLines int      `toml:"max_added_lines"`
	Exclude       []string `toml:"exclude"`
}

func validateSize(r *rawSize) (Size, error) {
	if r == nil {
		return Size{}, nil
	}
	if r.MaxAddedLines < 1 {
		return Size{}, errors.New("size.max_added_lines must be at least 1")
	}
	if i := slices.IndexFunc(r.Exclude, invalidPattern); i >= 0 {
		return Size{}, fmt.Errorf(
			"size.exclude has malformed pattern %q", r.Exclude[i],
		)
	}
	return Size{MaxAddedLines: r.MaxAddedLines, Exclude: r.Exclude}, nil
}
