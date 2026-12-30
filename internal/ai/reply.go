// reply.go holds Reply, the front-door entry that translates one incoming tool
// request into zk's words, asks the caller's decision callback, and encodes
// the reply in the vendor's wire format in one call.

package ai

import (
	"errors"

	"github.com/spacelions/zhongkui/internal/ai/internal/agy"
)

// Reply decodes raw for vendor, invokes decide with the translated ToolUse,
// and returns the encoded vendor reply. An unknown vendor fails with ErrVendor
// before raw is decoded or decide is called.
func Reply(
	vendor, home string, raw []byte, decide func(ToolUse) Decision,
) ([]byte, error) {
	if err := checkVendor(vendor); err != nil {
		return nil, err
	}
	if decide == nil {
		return nil, errors.New("decision callback is required")
	}
	return agy.Reply(home, raw, func(u agy.ToolUse) agy.Decision {
		return toAgyDecision(decide(fromAgyToolUse(u)))
	})
}

func fromAgyToolUse(u agy.ToolUse) ToolUse {
	return ToolUse{
		Kind:       ToolKind(u.Kind),
		Name:       u.Name,
		Path:       u.Path,
		Content:    u.Content,
		Append:     u.Append,
		Extras:     u.Extras,
		Command:    u.Command,
		Unconfined: u.Unconfined,
		Detached:   u.Detached,
		Task:       TaskAction(u.Task),
		TaskID:     u.TaskID,
		OwnTask:    u.OwnTask,
		OwnOutput:  u.OwnOutput,
		Problem:    u.Problem,
	}
}

func toAgyDecision(d Decision) agy.Decision {
	return agy.Decision{
		Kind:    agy.DecisionKind(d.Kind),
		Reason:  d.Reason,
		Command: d.Command,
	}
}
