package agy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

const maxHookJSONDepth = 64

func decodeToolCall(raw json.RawMessage, req *HookRequest) error {
	if len(raw) == 0 {
		return errors.New("missing required key \"toolCall\"")
	}
	var tc struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	}
	fields, err := decodeStruct(raw, []string{"id", "name", "args"}, &tc)
	if err != nil {
		return fmt.Errorf("toolCall: %w", err)
	}
	req.ToolCallID, req.ToolName = tc.ID, tc.Name
	if strings.TrimSpace(tc.Name) == "" {
		return errors.New("toolCall: name must not be empty")
	}
	if _, ok := fields["args"]; !ok {
		return errors.New("toolCall: missing required key \"args\"")
	}
	return decodeToolArgs(tc.Name, tc.Args, req)
}

func decodeToolArgs(name string, raw json.RawMessage, req *HookRequest) error {
	switch name {
	case ToolReadFile:
		var a struct {
			Path                           string `json:"Path"`
			StartLine, EndLine, ByteOffset int
		}
		if _, err := decodeStruct(raw, []string{
			"Path", "StartLine", "EndLine", "ByteOffset",
		}, &a); err != nil {
			return fmt.Errorf("read_file args: %w", err)
		}
		if strings.TrimSpace(a.Path) == "" {
			return errors.New("read_file args: Path must not be empty")
		}
		req.Path = a.Path
	case ToolRunCommand:
		return decodeCommandArgs(raw, req)
	case ToolManageTask:
		var a struct {
			Action string `json:"Action"`
			TaskID string `json:"TaskId"`
			Input  string `json:"Input"`
		}
		if _, err := decodeStruct(raw, []string{
			"Action", "TaskId", "Input",
		}, &a); err != nil {
			return fmt.Errorf("manage_task args: %w", err)
		}
		if strings.TrimSpace(a.Action) == "" {
			return errors.New("manage_task args: Action must not be empty")
		}
		req.TaskAction, req.TaskID, req.TaskInput = a.Action, a.TaskID, a.Input
	case ToolWriteFile:
		return decodeWriteArgs(raw, req)
	default:
		if err := checkUniqueObject(raw); err != nil {
			return fmt.Errorf("toolCall.args: %w", err)
		}
		return fmt.Errorf("tool %q is not permitted", name)
	}
	return nil
}

func decodeCommandArgs(raw json.RawMessage, req *HookRequest) error {
	var a struct {
		CommandLine                string `json:"CommandLine"`
		WaitMsBeforeAsync          int    `json:"WaitMsBeforeAsync"`
		ToolSummary                string `json:"toolSummary"`
		BypassSandbox              bool   `json:"BypassSandbox"`
		IsDaemon                   bool   `json:"IsDaemon"`
		NotificationTimeoutSeconds int    `json:"NotificationTimeoutSeconds"`
	}
	if _, err := decodeStruct(raw, []string{
		"CommandLine", "WaitMsBeforeAsync", "toolSummary",
		"BypassSandbox", "IsDaemon", "NotificationTimeoutSeconds",
	}, &a); err != nil {
		return fmt.Errorf("run_command args: %w", err)
	}
	if strings.TrimSpace(a.CommandLine) == "" {
		return errors.New("run_command args: CommandLine must not be empty")
	}
	req.CommandLine = a.CommandLine
	req.BypassSandbox, req.IsDaemon = a.BypassSandbox, a.IsDaemon
	return nil
}

func decodeWriteArgs(raw json.RawMessage, req *HookRequest) error {
	var a struct {
		Path             string          `json:"Path"`
		Content          string          `json:"Content"`
		Overwrite        bool            `json:"Overwrite"`
		Append           bool            `json:"Append"`
		ArtifactMetadata json.RawMessage `json:"ArtifactMetadata"`
	}
	fields, err := decodeStruct(raw, []string{
		"Path", "Content", "Overwrite", "Append", "ArtifactMetadata",
	}, &a)
	if err != nil {
		return fmt.Errorf("write_file args: %w", err)
	}
	if strings.TrimSpace(a.Path) == "" {
		return errors.New("write_file args: Path must not be empty")
	}
	if _, ok := fields["Content"]; !ok {
		return errors.New("write_file args: missing required key \"Content\"")
	}
	req.Path, req.Content = a.Path, a.Content
	req.Overwrite, req.Append = a.Overwrite, a.Append
	req.HasArtifactMetadata = len(a.ArtifactMetadata) > 0
	return nil
}

func decodeStruct(
	raw []byte, allowed []string, dst any,
) (map[string]json.RawMessage, error) {
	if err := checkUniqueObject(raw); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err := json.Unmarshal(raw, &fields)
	for k, v := range fields {
		if !slices.Contains(allowed, k) {
			return nil, fmt.Errorf("unknown key %q", k)
		}
		if string(bytes.TrimSpace(v)) == "null" {
			return nil, fmt.Errorf("key %q must not be null", k)
		}
	}
	if err == nil {
		err = json.Unmarshal(raw, dst)
	}
	return fields, err
}

func checkUniqueObject(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return errors.New("expected a JSON object")
	}
	if err := walkObject(dec, 1); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON object")
	}
	return nil
}

func walkObject(dec *json.Decoder, depth int) error {
	if depth > maxHookJSONDepth {
		return errors.New("JSON nesting too deep")
	}
	seen := map[string]struct{}{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("invalid JSON: %w", err)
		}
		key, _ := tok.(string)
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = struct{}{}
		if err := walkValue(dec, depth+1); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func walkValue(dec *json.Decoder, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if delim == '{' {
		return walkObject(dec, depth)
	}
	if depth > maxHookJSONDepth {
		return errors.New("JSON nesting too deep")
	}
	for dec.More() {
		if err := walkValue(dec, depth+1); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}
