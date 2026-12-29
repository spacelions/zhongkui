package issue

import (
	"testing"

	"github.com/spacelions/zhongkui/internal/linear/internal/response"
)

// TestSince checks that an issue without a status history has the zero time.
func TestSince(t *testing.T) {
	if since := Since(response.LinearIssue{}); !since.IsZero() {
		t.Error(since)
	}
}

// TestAuthor checks that a comment that names a user and a bot is the user's.
func TestAuthor(t *testing.T) {
	c := response.LinearComment{
		User:     response.LinearNamed{Name: "Ada"},
		BotActor: response.LinearNamed{Name: "bot"},
	}
	if author := Author(c); author != "Ada" {
		t.Error(author)
	}
}
