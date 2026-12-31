package response

import "time"

// LinearHistoryEntry is one entry of an issue's history: who changed what,
// and when. A field of a thing that it did not change is zero.
type LinearHistoryEntry struct {
	CreatedAt time.Time   `json:"createdAt"`
	Actor     LinearNamed `json:"actor"`
	BotActor  LinearNamed `json:"botActor"`
	// SourceActor is the program that the change came through, or nil.
	SourceActor        *LinearNamed `json:"sourceActor"`
	ToTitle            string       `json:"toTitle"`
	UpdatedDescription bool         `json:"updatedDescription"`
	// ToPriority is nil when the priority did not change; 0 is no priority.
	ToPriority *float64    `json:"toPriority"`
	ToState    LinearNamed `json:"toState"`
	ToProject  struct {
		ID string `json:"id"`
	} `json:"toProject"`
	FromProjectMilestone *LinearMilestone `json:"fromProjectMilestone"`
	ToProjectMilestone   *LinearMilestone `json:"toProjectMilestone"`
	// AttachmentID is the ID of a link that was added.
	AttachmentID string `json:"attachmentId"`
	// RelationChanges says for another issue what became of its relation: ax
	// and rx that this issue blocks it or no longer does, ab and rb that it
	// blocks this one or no longer does.
	RelationChanges []struct {
		Type       string `json:"type"`
		Identifier string `json:"identifier"`
	} `json:"relationChanges"`
}
