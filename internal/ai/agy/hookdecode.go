// hookdecode.go reads the JSON request that agy sends to the hook before a
// reviewer tool runs. It enforces a 1 MiB size limit, rejects unknown keys,
// and checks that the tool's own arguments object uses exact key names with
// no repeated keys so zk and agy cannot read different values for a path,
// command, or file body.

package agy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
)

type hookEnvelope struct {
	ConversationID        string        `json:"conversationId"`
	WorkspacePaths        []string      `json:"workspacePaths"`
	TranscriptPath        string        `json:"transcriptPath"`
	ArtifactDirectoryPath string        `json:"artifactDirectoryPath"`
	ModelName             string        `json:"modelName"`
	LastUserInput         string        `json:"lastUserInput"`
	HookEventName         string        `json:"hookEventName"`
	CWD                   string        `json:"cwd"`
	StepIdx               int           `json:"stepIdx"`
	ToolCall              *hookToolCall `json:"toolCall"`
}

type hookToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

var (
	readFileKeys = []string{"Path", "StartLine", "EndLine", "ByteOffset"}
	commandKeys  = []string{
		"CommandLine", "toolSummary", "WaitMsBeforeAsync",
		"NotificationTimeoutSeconds", "BypassSandbox", "IsDaemon",
	}
	manageTaskKeys = []string{"Action", "Input", "TaskId"}
	writeFileKeys  = []string{
		"Path", "Content", "Overwrite", "Append", "ArtifactMetadata",
	}
)

// DecodeHookRequest strictly decodes an agy PreToolUse hook JSON payload into
// the shared ai.HookRequest format. Even on error, HookRequest.ToolName is
// populated when a valid tool name was present.
func (Client) DecodeHookRequest(raw []byte) (ai.HookRequest, error) {
	if len(raw) > ai.MaxHookBytes {
		return ai.HookRequest{}, errors.New("tool request exceeds 1 MiB limit")
	}
	var env hookEnvelope
	if err := decodeStrictJSON(raw, &env); err != nil {
		return ai.HookRequest{}, err
	}
	if env.HookEventName != hookEventPreToolUse || env.StepIdx < 0 ||
		env.ToolCall == nil {
		return ai.HookRequest{}, errors.New("invalid PreToolUse hook envelope")
	}
	req := ai.HookRequest{
		ConversationID:        env.ConversationID,
		ArtifactDirectoryPath: env.ArtifactDirectoryPath,
		ToolName:              env.ToolCall.Name,
	}
	err := decodeToolArgs(env.ToolCall, &req)
	return req, err
}

func decodeToolArgs(tc *hookToolCall, req *ai.HookRequest) error {
	if strings.TrimSpace(tc.Name) == "" {
		return errors.New("toolCall: name must not be empty")
	}
	if len(tc.Args) == 0 ||
		bytes.Equal(bytes.TrimSpace(tc.Args), []byte("null")) {
		return errors.New(`toolCall: missing required key "args"`)
	}
	switch tc.Name {
	case ToolReadFile:
		return decodeReadArgs(tc.Args, req)
	case ToolRunCommand:
		return decodeCommandArgs(tc.Args, req)
	case ToolManageTask:
		return decodeTaskArgs(tc.Args, req)
	case ToolWriteFile:
		return decodeWriteArgs(tc.Args, req)
	default:
		return fmt.Errorf("tool %q is not permitted", tc.Name)
	}
}

func decodeReadArgs(raw json.RawMessage, req *ai.HookRequest) error {
	var a struct {
		Path                           string
		StartLine, EndLine, ByteOffset int
	}
	if err := decodeArgs(raw, readFileKeys, &a); err != nil {
		return fmt.Errorf("read_file args: %w", err)
	}
	if strings.TrimSpace(a.Path) == "" {
		return errors.New("read_file args: Path must not be empty")
	}
	req.Tool, req.Path = ai.HookToolRead, a.Path
	return nil
}

func decodeCommandArgs(raw json.RawMessage, req *ai.HookRequest) error {
	var a struct {
		CommandLine                                   string
		ToolSummary                                   string `json:"toolSummary"`
		WaitMsBeforeAsync, NotificationTimeoutSeconds int
		BypassSandbox, IsDaemon                       bool
	}
	if err := decodeArgs(raw, commandKeys, &a); err != nil {
		return fmt.Errorf("run_command args: %w", err)
	}
	if strings.TrimSpace(a.CommandLine) == "" {
		return errors.New("run_command args: CommandLine must not be empty")
	}
	req.Tool, req.CommandLine = ai.HookToolCommand, a.CommandLine
	req.BypassSandbox, req.IsDaemon = a.BypassSandbox, a.IsDaemon
	return nil
}

func decodeTaskArgs(raw json.RawMessage, req *ai.HookRequest) error {
	var a struct {
		Action, Input string
		TaskID        string `json:"TaskId"`
	}
	if err := decodeArgs(raw, manageTaskKeys, &a); err != nil {
		return fmt.Errorf("manage_task args: %w", err)
	}
	if strings.TrimSpace(a.Action) == "" {
		return errors.New("manage_task args: Action must not be empty")
	}
	req.Tool = ai.HookToolTask
	req.TaskAction, req.TaskID = a.Action, a.TaskID
	return nil
}

func decodeWriteArgs(raw json.RawMessage, req *ai.HookRequest) error {
	var a struct {
		Path              string
		Content           *string
		Overwrite, Append bool
		ArtifactMetadata  json.RawMessage
	}
	if err := decodeArgs(raw, writeFileKeys, &a); err != nil {
		return fmt.Errorf("write_file args: %w", err)
	}
	if strings.TrimSpace(a.Path) == "" {
		return errors.New("write_file args: Path must not be empty")
	}
	if a.Content == nil {
		return errors.New(`write_file args: missing required key "Content"`)
	}
	req.Tool = ai.HookToolWrite
	req.Path, req.Content, req.Append = a.Path, *a.Content, a.Append
	req.HasArtifactMetadata = len(a.ArtifactMetadata) > 0
	return nil
}

func decodeArgs(raw json.RawMessage, allowed []string, dst any) error {
	if err := checkExactObjectKeys(raw, allowed); err != nil {
		return err
	}
	return decodeStrictJSON(raw, dst)
}

func checkExactObjectKeys(raw []byte, allowed []string) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return errors.New("args must be a JSON object")
	}
	seen := make(map[string]struct{}, len(allowed))
	for dec.More() {
		tok, err = dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return errors.New("args must be a JSON object")
		}
		if !slices.Contains(allowed, key) {
			return fmt.Errorf("unknown or misspelled key %q", key)
		}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = struct{}{}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

func decodeStrictJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON object")
	}
	return nil
}
