// hookdecode.go reads the JSON request that agy sends to the hook before a
// reviewer tool runs and translates it into zk's ToolUse without deciding
// permission. It enforces a 1 MiB size limit, rejects unknown keys, and
// checks that the tool's own arguments object uses exact key names with no
// repeated keys so zk and agy cannot read different values for a path,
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

// decodeToolUse strictly decodes an agy PreToolUse hook JSON payload into
// zk's ToolUse. Unknown tools translate to ToolOther and malformed requests to
// ToolUnreadable so zk's permission check alone decides.
func decodeToolUse(home string, raw []byte) ai.ToolUse {
	if len(raw) > ai.MaxHookBytes {
		return unreadable("", "tool request exceeds 1 MiB limit")
	}
	var env hookEnvelope
	if err := decodeStrictJSON(raw, &env); err != nil {
		return unreadable("", err.Error())
	}
	if env.HookEventName != hookEventPreToolUse || env.StepIdx < 0 ||
		env.ToolCall == nil {
		return unreadable("", "invalid PreToolUse hook envelope")
	}
	return decodeToolArgs(home, env)
}

func decodeToolArgs(home string, env hookEnvelope) ai.ToolUse {
	tc := env.ToolCall
	if strings.TrimSpace(tc.Name) == "" {
		return unreadable("", "toolCall: name must not be empty")
	}
	if len(tc.Args) == 0 ||
		bytes.Equal(bytes.TrimSpace(tc.Args), []byte("null")) {
		return unreadable(tc.Name, `toolCall: missing required key "args"`)
	}
	switch tc.Name {
	case ToolReadFile:
		return decodeReadArgs(home, env)
	case ToolRunCommand:
		return decodeCommandArgs(tc)
	case ToolManageTask:
		return decodeTaskArgs(env)
	case ToolWriteFile:
		return decodeWriteArgs(tc)
	default:
		return ai.ToolUse{Kind: ai.ToolOther, Name: tc.Name}
	}
}

func decodeReadArgs(home string, env hookEnvelope) ai.ToolUse {
	var a struct {
		Path                           string
		StartLine, EndLine, ByteOffset int
	}
	if err := decodeArgs(env.ToolCall.Args, readFileKeys, &a); err != nil {
		return unreadable(ToolReadFile, fmt.Sprintf("read_file args: %v", err))
	}
	if strings.TrimSpace(a.Path) == "" {
		return unreadable(ToolReadFile, "read_file args: Path must not be empty")
	}
	return ai.ToolUse{
		Kind:      ai.ToolRead,
		Name:      ToolReadFile,
		Path:      a.Path,
		OwnOutput: ownOutputDirs(home, env.ConversationID, env.ArtifactDirectoryPath),
	}
}

func decodeCommandArgs(tc *hookToolCall) ai.ToolUse {
	var a struct {
		CommandLine                                   string
		ToolSummary                                   string `json:"toolSummary"`
		WaitMsBeforeAsync, NotificationTimeoutSeconds int
		BypassSandbox, IsDaemon                       bool
	}
	if err := decodeArgs(tc.Args, commandKeys, &a); err != nil {
		return unreadable(ToolRunCommand, fmt.Sprintf("run_command args: %v", err))
	}
	if strings.TrimSpace(a.CommandLine) == "" {
		return unreadable(
			ToolRunCommand, "run_command args: CommandLine must not be empty",
		)
	}
	return ai.ToolUse{
		Kind:       ai.ToolCommand,
		Name:       ToolRunCommand,
		Command:    a.CommandLine,
		Unconfined: a.BypassSandbox,
		Detached:   a.IsDaemon,
	}
}

func decodeTaskArgs(env hookEnvelope) ai.ToolUse {
	var a struct {
		Action, Input string
		TaskID        string `json:"TaskId"`
	}
	if err := decodeArgs(env.ToolCall.Args, manageTaskKeys, &a); err != nil {
		return unreadable(ToolManageTask, fmt.Sprintf("manage_task args: %v", err))
	}
	if strings.TrimSpace(a.Action) == "" {
		return unreadable(
			ToolManageTask, "manage_task args: Action must not be empty",
		)
	}
	action := translateTaskAction(a.Action)
	return ai.ToolUse{
		Kind:    ai.ToolTask,
		Name:    ToolManageTask,
		Task:    action,
		TaskID:  a.TaskID,
		OwnTask: ownTask(env.ConversationID, action, a.TaskID),
	}
}

func decodeWriteArgs(tc *hookToolCall) ai.ToolUse {
	var a struct {
		Path              string
		Content           *string
		Overwrite, Append bool
		ArtifactMetadata  json.RawMessage
	}
	if err := decodeArgs(tc.Args, writeFileKeys, &a); err != nil {
		return unreadable(ToolWriteFile, fmt.Sprintf("write_file args: %v", err))
	}
	if strings.TrimSpace(a.Path) == "" {
		return unreadable(ToolWriteFile, "write_file args: Path must not be empty")
	}
	if a.Content == nil {
		return unreadable(
			ToolWriteFile, `write_file args: missing required key "Content"`,
		)
	}
	return ai.ToolUse{
		Kind:    ai.ToolWrite,
		Name:    ToolWriteFile,
		Path:    a.Path,
		Content: *a.Content,
		Append:  a.Append,
		Extras:  len(a.ArtifactMetadata) > 0,
	}
}

func translateTaskAction(raw string) ai.TaskAction {
	switch raw {
	case "list":
		return ai.TaskList
	case "status":
		return ai.TaskInspect
	case "kill":
		return ai.TaskStop
	case "send_input":
		return ai.TaskAnswer
	default:
		return ai.TaskOther
	}
}

func unreadable(name, problem string) ai.ToolUse {
	return ai.ToolUse{Kind: ai.ToolUnreadable, Name: name, Problem: problem}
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
