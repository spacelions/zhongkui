// Machine-local settings parser for zk's optional per-user config.toml: reads
// only the bytes it is given, applies defaults when the file or a key is
// omitted, rejects unknown keys or malformed TOML, and checks value bounds.

package config

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/pelletier/go-toml/v2"
)

// DefaultMaxConcurrentReviews is the default limit on reviews running at once
// when the machine-local settings file is absent or omits max_concurrent.
const DefaultMaxConcurrentReviews = 10

// LocalConfig is the content of the optional machine-local zk config.toml.
type LocalConfig struct {
	Reviews LocalReviews `toml:"reviews"`
}

// LocalReviews holds machine-local settings for automated pull request
// reviews.
type LocalReviews struct {
	MaxConcurrent int `toml:"max_concurrent"`
}

type rawLocalConfig struct {
	Reviews *rawLocalReviews `toml:"reviews"`
}

type rawLocalReviews struct {
	MaxConcurrent *int `toml:"max_concurrent"`
}

// ParseLocal decodes and validates the optional machine-local settings in
// data. Empty or whitespace-only input, or an omitted [reviews] table or
// max_concurrent key, uses DefaultMaxConcurrentReviews.
func ParseLocal(data []byte) (LocalConfig, error) {
	cfg := LocalConfig{
		Reviews: LocalReviews{MaxConcurrent: DefaultMaxConcurrentReviews},
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return cfg, nil
	}
	var raw rawLocalConfig
	decoder := toml.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		return LocalConfig{}, fmt.Errorf("local config.toml:\n%w", quoted(err))
	}
	if raw.Reviews != nil && raw.Reviews.MaxConcurrent != nil {
		n := *raw.Reviews.MaxConcurrent
		if n < 1 {
			return LocalConfig{}, errors.New(
				"local config.toml:\nreviews.max_concurrent must be at least 1",
			)
		}
		cfg.Reviews.MaxConcurrent = n
	}
	return cfg, nil
}
