// This file names the files a session leaves in its output directory and
// reads back the exit record that the session wrapper writes last, once the
// program it ran has finished.

package process

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"
)

// Files written by a session into its output directory.
const (
	OutFile   = "out.json"
	ErrFile   = "err.txt"
	EndedFile = "ended"

	endedPartFile = "ended.part"
	maxEndedBytes = 4096
)

// EndedRecord is the exit metadata atomically recorded by the session wrapper.
type EndedRecord struct {
	RunID    string    `json:"run_id"`
	ExitCode int       `json:"exit_code"`
	EndedAt  time.Time `json:"ended_at"`
}

// ReadEnded reads and validates the wrapper's atomic ended record for
// expectedRunID inside outputDir. When no ended file exists yet, ok is false.
func ReadEnded(outputDir, expectedRunID string) (EndedRecord, bool, error) {
	data, err := readEndedFile(outputDir)
	if errors.Is(err, fs.ErrNotExist) {
		return EndedRecord{}, false, nil
	}
	if err != nil {
		return EndedRecord{}, false, err
	}
	rec, err := decodeEnded(data)
	if err != nil {
		return EndedRecord{}, true, fmt.Errorf("ended record: %w", err)
	}
	if rec.RunID == "" || rec.RunID != expectedRunID || rec.EndedAt.IsZero() {
		return EndedRecord{}, true,
			errors.New("ended record run ID or timestamp is invalid")
	}
	return rec, true, nil
}

// readEndedFile reads one byte past the limit, so that decodeEnded can tell
// an oversized record from one that just fits.
func readEndedFile(outputDir string) ([]byte, error) {
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, err
	}
	f, err := root.Open(EndedFile)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxEndedBytes+1))
	return data, errors.Join(err, f.Close(), root.Close())
}

func decodeEnded(data []byte) (EndedRecord, error) {
	if len(data) > maxEndedBytes {
		return EndedRecord{}, errors.New("exceeds size limit")
	}
	data = bytes.TrimSpace(data)
	if !bytes.HasPrefix(data, []byte("{")) {
		return EndedRecord{}, errors.New("not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var rec EndedRecord
	if err := dec.Decode(&rec); err != nil {
		return EndedRecord{}, err
	}
	if !errors.Is(dec.Decode(new(any)), io.EOF) {
		return EndedRecord{}, errors.New("trailing data")
	}
	return rec, nil
}
