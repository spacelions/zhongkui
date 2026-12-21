package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/spacelions/zhongkui/internal/config"
)

// Result is the result of one part of zk verify, as read back from its
// JSON.
type Result struct {
	// Part names the part, one of config.Parts.
	Part string
	// Ran holds the part's commands that ran, as the JSON lists them.
	Ran []string
	// Failed holds the commands that failed, for any part but lint.
	Failed []string
	// Findings holds the findings, for lint.
	Findings []Finding
}

// ResultFile is a file that should hold the result of one part.
type ResultFile struct {
	// Path is the file's path, as its reader gave it.
	Path string
	// Result is the result that the file holds, when Problem is "".
	Result Result
	// Problem says why the file holds no result that zk can read, or is ""
	// when it holds one.
	Problem string
}

// ReadResult reads back the result in data, the content of the file at
// path, as CommandsJSON or LintJSON wrote it. data must hold exactly one
// JSON object, and nothing after it: the result of a part that
// config.Parts lists, with exactly the keys of that part's result, each
// once and spelled as it is, and its lists present, not null, and holding
// no null. Each finding must be an object with exactly a finding's keys,
// each once and spelled as it is, none of them null. Otherwise Problem
// says why not, after the part's name once that is known, and the file
// holds no result.
func ReadResult(path string, data []byte) ResultFile {
	r, err := parse(data)
	if err != nil {
		return ResultFile{Path: path, Problem: err.Error()}
	}
	return ResultFile{Path: path, Result: r}
}

// parse reads back the result in data, or says why data holds none.
func parse(data []byte) (Result, error) {
	top, err := decodeObject(data)
	if err != nil {
		return Result{}, err
	}
	part, err := partOf(top)
	if err != nil {
		return Result{}, err
	}
	r, err := readParts(part, top)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", part, err)
	}
	return r, nil
}

// readParts reads the result of part from top, its keys and values.
func readParts(part string, top map[string]json.RawMessage) (Result, error) {
	list := "failed"
	if part == "lint" {
		list = "findings"
	}
	if err := knownKeys(top, []string{"part", "ran", list}); err != nil {
		return Result{}, err
	}
	ran, err := stringList(top, "ran")
	if err != nil {
		return Result{}, err
	}
	if part == "lint" {
		findings, err := findingList(top)
		return Result{Part: part, Ran: ran, Findings: findings}, err
	}
	failed, err := stringList(top, "failed")
	return Result{Part: part, Ran: ran, Failed: failed}, err
}

// partOf returns the part that top, a result's keys and values, names.
func partOf(top map[string]json.RawMessage) (string, error) {
	raw, ok := top["part"]
	if !ok {
		return "", errors.New(`no "part"`)
	}
	var part *string
	if err := json.Unmarshal(raw, &part); err != nil {
		return "", errors.New(`"part" is not a string`)
	}
	if part == nil {
		return "", errors.New(`no "part"`)
	}
	if !slices.Contains(config.Parts(), *part) {
		return "", fmt.Errorf("unknown part %q", *part)
	}
	return *part, nil
}

// knownKeys fails on the first key of obj, by name, that keys does not
// list. encoding/json would match a key in any case to a field.
func knownKeys(obj map[string]json.RawMessage, keys []string) error {
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(keys, key) {
			return fmt.Errorf("unknown field %q", key)
		}
	}
	return nil
}

// items returns the items of the list under key in obj. A list that is
// missing or null fails, and so does an item that is null, which
// encoding/json would decode as a zero value.
func items(obj map[string]json.RawMessage, key string) (
	[]json.RawMessage, error,
) {
	raw, ok := obj[key]
	if !ok {
		return nil, fmt.Errorf("no %q list", key)
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, fmt.Errorf("%q is not a list", key)
	}
	if list == nil {
		return nil, fmt.Errorf("no %q list", key)
	}
	for i, item := range list {
		if isNull(item) {
			return nil, fmt.Errorf("item %d of %q is null", i+1, key)
		}
	}
	return list, nil
}

// stringList returns the strings in the list under key in obj.
func stringList(obj map[string]json.RawMessage, key string) ([]string, error) {
	list, err := items(obj, key)
	if err != nil {
		return nil, err
	}
	lines := make([]string, len(list))
	for i, item := range list {
		if json.Unmarshal(item, &lines[i]) != nil {
			return nil, fmt.Errorf("item %d of %q is not a string", i+1, key)
		}
	}
	return lines, nil
}

// findingList returns the findings in the list under findings in obj.
func findingList(obj map[string]json.RawMessage) ([]Finding, error) {
	list, err := items(obj, "findings")
	if err != nil {
		return nil, err
	}
	findings := make([]Finding, len(list))
	for i, item := range list {
		if err := readFinding(item, &findings[i]); err != nil {
			return nil, fmt.Errorf("finding %d: %w", i+1, err)
		}
	}
	return findings, nil
}

// readFinding reads the finding in data into f: an object with exactly the
// keys of Finding, each once, and none of them null.
func readFinding(data []byte, f *Finding) error {
	obj, err := decodeObject(data)
	if err != nil {
		return err
	}
	fields := []struct {
		key, kind string
		value     any
	}{
		{"rule", "a string", &f.Rule},
		{"file", "a string", &f.File},
		{"line", "a whole number", &f.Line},
		{"column", "a whole number", &f.Column},
		{"message", "a string", &f.Message},
	}
	var keys []string
	for _, field := range fields {
		keys = append(keys, field.key)
	}
	if err := knownKeys(obj, keys); err != nil {
		return err
	}
	for _, field := range fields {
		raw, ok := obj[field.key]
		if !ok {
			return fmt.Errorf("no %q", field.key)
		}
		if isNull(raw) {
			return fmt.Errorf("%q is null", field.key)
		}
		if json.Unmarshal(raw, field.value) != nil {
			return fmt.Errorf("%q is not %s", field.key, field.kind)
		}
	}
	return nil
}

// isNull reports whether raw, one JSON value, is null.
func isNull(raw json.RawMessage) bool {
	return bytes.Equal(raw, []byte("null"))
}

// decodeObject returns the keys and values of the one JSON object in data,
// and fails when anything but white space follows it. encoding/json lets
// the last of two values under one key win, so it reads the object token
// by token, and a key that comes twice fails.
func decodeObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("the file is empty")
	}
	if err != nil {
		return nil, notJSON(err)
	}
	if start != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	obj := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, notJSON(err)
		}
		// Inside an object, Token gives each key as a string.
		key, _ := token.(string)
		if _, ok := obj[key]; ok {
			return nil, fmt.Errorf("duplicate field %q", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, notJSON(err)
		}
		obj[key] = value
	}
	// The closing brace.
	if _, err := decoder.Token(); err != nil {
		return nil, notJSON(err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("something follows the result")
	}
	return obj, nil
}

// notJSON says that data is not JSON, because of err. encoding/json says
// that input ended too soon in two ways, depending on where; notJSON says
// it in one.
func notJSON(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("not JSON: unexpected end of JSON input")
	}
	return fmt.Errorf("not JSON: %w", err)
}
