package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/config"
)

// CommandsResult is the result of one part of zk verify whose commands
// pass or fail by their exit codes: build, test or security.
type CommandsResult struct {
	// Part names the part.
	Part string `json:"part"`
	// Ran holds the part's commands that ran, each as declared, in the
	// order they ran. It is an empty list, never null, when none ran.
	Ran []string `json:"ran"`
	// Failed holds the part's commands that failed, each as declared, in
	// the order they ran. It is an empty list, never null, when every
	// command passed.
	Failed []string `json:"failed"`
}

// LintResult is the result of the lint part of zk verify.
type LintResult struct {
	// Part is lint.
	Part string `json:"part"`
	// Ran holds the lint command, as declared, when it ran: one line, or
	// an empty list, never null, when it did not.
	Ran []string `json:"ran"`
	// Findings holds the problems that the linter found, in the order that
	// reports list findings. It is an empty list, never null, when there
	// are none.
	Findings []Finding `json:"findings"`
}

// CommandsJSON returns part's result as JSON, given ran, the part's
// commands that ran, and failed, those of them that failed, each in the
// order they ran.
func CommandsJSON(part string, ran, failed []Command) string {
	return encode(CommandsResult{
		Part: part, Ran: lines(ran), Failed: lines(failed),
	})
}

// lines returns the command line of each of cmds, as declared: an empty
// list, never nil, for no commands.
func lines(cmds []Command) []string {
	list := make([]string, 0, len(cmds))
	for _, c := range cmds {
		list = append(list, c.Line)
	}
	return list
}

// LintJSON returns the lint part's result as JSON, given ran, the lint
// command as declared once it ran, and findings, the problems that the
// linter found.
func LintJSON(ran []string, findings []Finding) string {
	// sorted gives nil for no findings, and ran can be nil: either would
	// encode as null.
	return encode(LintResult{
		Part:     "lint",
		Ran:      append([]string{}, ran...),
		Findings: append([]Finding{}, sorted(findings)...),
	})
}

// encode returns v as JSON, each level indented by two more spaces, ending
// with a newline. <, > and & stay as they are: the JSON goes to a program,
// not into HTML.
func encode(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	// v holds only strings, integers and lists of them, which always
	// encode, and a strings.Builder takes every write, so Encode cannot
	// fail.
	_ = enc.Encode(v)
	return b.String()
}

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
// config.Parts lists, with exactly the keys of that part's result, spelled
// as they are, and its lists present and not null. Otherwise Problem says
// why not, after the part's name once that is known, and the file holds
// no result.
func ReadResult(path string, data []byte) ResultFile {
	r, err := parse(data)
	if err != nil {
		return ResultFile{Path: path, Problem: err.Error()}
	}
	return ResultFile{Path: path, Result: r}
}

// parse reads back the result in data, or says why data holds none.
func parse(data []byte) (Result, error) {
	var top map[string]json.RawMessage
	if err := decodeOne(data, &top, false); err != nil {
		return Result{}, err
	}
	if top == nil {
		return Result{}, errors.New("not a JSON object")
	}
	part, err := partOf(top)
	if err != nil {
		return Result{}, err
	}
	if part == "lint" {
		var r LintResult
		if err := decodeResult(data, top, &r, "findings"); err != nil {
			return Result{}, fmt.Errorf("%s: %w", part, err)
		}
		return Result{Part: part, Ran: r.Ran, Findings: r.Findings}, nil
	}
	var r CommandsResult
	if err := decodeResult(data, top, &r, "failed"); err != nil {
		return Result{}, fmt.Errorf("%s: %w", part, err)
	}
	return Result{Part: part, Ran: r.Ran, Failed: r.Failed}, nil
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

// decodeResult decodes data, whose keys and values top holds, into r, a
// part's result whose keys are part, ran and list. encoding/json matches
// keys in any case, so top's keys are checked first, spelled exactly.
func decodeResult(
	data []byte, top map[string]json.RawMessage, r any, list string,
) error {
	keys := []string{"part", "ran", list}
	for _, key := range slices.Sorted(maps.Keys(top)) {
		if !slices.Contains(keys, key) {
			return fmt.Errorf("unknown field %q", key)
		}
	}
	if err := decodeOne(data, r, true); err != nil {
		return err
	}
	// A list that is missing or null decodes as nil.
	for _, key := range keys[1:] {
		raw, ok := top[key]
		if !ok {
			return fmt.Errorf("no %q list", key)
		}
		if bytes.Equal(raw, []byte("null")) {
			return fmt.Errorf("no %q list", key)
		}
	}
	return nil
}

// decodeOne decodes the one JSON value in data into v, and fails when
// anything but white space follows it. With strict, a key that v does not
// define, at any depth, fails too.
func decodeOne(data []byte, v any, strict bool) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if strict {
		decoder.DisallowUnknownFields()
	}
	err := decoder.Decode(v)
	var wrongType *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return errors.New("the file is empty")
	case errors.As(err, &wrongType) && wrongType.Field == "":
		return errors.New("not a JSON object")
	case errors.As(err, &wrongType):
		return fmt.Errorf("%q is a JSON %s, the wrong type",
			wrongType.Field, wrongType.Value)
	case err != nil && strict:
		return errors.New(strings.TrimPrefix(err.Error(), "json: "))
	case err != nil:
		return fmt.Errorf("not JSON: %w", err)
	}
	if !errors.Is(decoder.Decode(new(json.RawMessage)), io.EOF) {
		return errors.New("something follows the result")
	}
	return nil
}
