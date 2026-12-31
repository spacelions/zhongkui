// report.go defines zk's AI run report type, output size limit, and bounded
// private-file and single-JSON-object reading helpers shared by adapters.

package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
)

// MaxOutputBytes is the shared size limit for AI final output files.
const MaxOutputBytes = 2 << 20

// Report holds what an AI tool reported in its output file, in zk's words.
type Report struct {
	Done    bool
	Failure string
	Result  json.RawMessage
	Session string
}

// ReadPrivateFile reads at most limit bytes of name inside dir via os.OpenRoot.
func ReadPrivateFile(dir, name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(file, limit))
	return data, errors.Join(readErr, file.Close(), root.Close())
}

// DecodeOneObject parses a single JSON object of at most limit bytes into T.
// When strict is true, unknown fields are rejected.
func DecodeOneObject[T any](
	data []byte, limit int, strict bool,
) (T, error) {
	var zero T
	if len(data) > limit {
		return zero, errors.New("exceeds size limit")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return zero, errors.New("not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if strict {
		dec.DisallowUnknownFields()
	}
	var value T
	if err := dec.Decode(&value); err != nil {
		return zero, err
	}
	if !errors.Is(dec.Decode(new(any)), io.EOF) {
		return zero, errors.New("trailing data")
	}
	return value, nil
}
