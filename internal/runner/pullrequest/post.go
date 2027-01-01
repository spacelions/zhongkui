// post.go holds the publication rules for finished pull request reviews:
// reconciles lost replies from the forge's complete review lists by hidden
// receipt marker, cancels stale unsent posts, respects the forge's rate-limit
// waits and schedules five-minute retries.

package pullrequest

import (
	"cmp"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
)

// PostRetryDelay is the minimum wait before retrying review delivery.
const PostRetryDelay = 5 * time.Minute

const receiptTagSuffix = "-->"

// PostAction is the pure publication decision for one posting run.
type PostAction string

const (
	// PostWait holds delivery until a fresh review list of the forge, retry
	// time or the forge's wait deadline arrives.
	PostWait PostAction = "wait"
	// PostSend authorizes one review creation call to the forge with the
	// recorded commit SHA, validated text and unique final hidden marker.
	PostSend PostAction = "send"
	// PostComplete confirms delivery from a fresh complete review list of the
	// forge.
	PostComplete PostAction = "complete"
	// PostCancel cancels an unsent (or confirmed-absent) post because the pull
	// request closed, merged, was unfollowed or its input changed.
	PostCancel PostAction = "cancel"
)

// PostInput holds every pure observation needed to decide one posting run.
type PostInput struct {
	Now             time.Time
	Input           assemblepullrequest.Input
	Marker          string
	PostSentAt      time.Time
	NextPostAt      time.Time
	ForgeUntil      time.Time
	ForgePoll       assemblepullrequest.PollHealth
	ForgeAnswered   time.Time
	Ended           bool
	EndReason       string
	HeadKnown       bool
	CurrentHead     string
	CriteriaKnown   bool
	CurrentCriteria string
	ReviewsComplete bool
	Reviews         []forge.Review
}

// PostDecision is the pure publication outcome returned by DecidePost.
type PostDecision struct {
	Action       PostAction
	Reason       string
	Link         string
	ClearPending bool
	Due          time.Time
}

// FormatReceiptBody appends the unique hidden receipt marker to text.
func FormatReceiptBody(text, marker string) string {
	return strings.TrimRight(text, "\r\n") + "\n\n" +
		form.ReceiptMarkerPrefix + marker + " " + receiptTagSuffix
}

// PostRetryTime returns the earliest next retry time: at least PostRetryDelay
// after now, or later when retryAt or forgeUntil asks to wait longer.
func PostRetryTime(now, retryAt, forgeUntil time.Time) time.Time {
	return latestTime(now.Add(PostRetryDelay), retryAt, forgeUntil)
}

// DecidePost reconciles lost replies against the forge's fresh complete
// review lists, cancels unsent posts when work ends or inputs change, keeps
// sent but unconfirmed posts pending until checked, respects the forge's
// shared wait, and authorizes one send when preconditions hold. Its reasons
// name the forge as in.ForgePoll does.
func DecidePost(in PostInput) PostDecision {
	if in.ReviewsComplete && in.Marker != "" {
		if link, ok := findReceiptLink(
			in.Reviews, in.Marker, in.Input.Head,
		); ok {
			return PostDecision{
				Action: PostComplete, Link: link,
				Reason: "reconciled review receipt from " + in.ForgePoll.Service,
			}
		}
	}
	if !in.PostSentAt.IsZero() {
		return decidePendingSend(in)
	}
	return decideUnsent(in, false)
}

func decidePendingSend(in PostInput) PostDecision {
	checked := in.ForgePoll.Current && in.ReviewsComplete &&
		!in.ForgeAnswered.Before(in.PostSentAt)
	if !checked {
		return PostDecision{
			Action: PostWait,
			Reason: "waiting for fresh " + in.ForgePoll.Service +
				" review list to confirm post",
			Due: in.ForgeUntil,
		}
	}
	if reason, stale := postStaleReason(in); stale {
		return PostDecision{
			Action: PostCancel, Reason: reason, ClearPending: true,
		}
	}
	due := latestTime(
		in.PostSentAt.Add(PostRetryDelay), in.NextPostAt, in.ForgeUntil,
	)
	if in.Now.Before(due) {
		return PostDecision{
			Action: PostWait, ClearPending: true, Due: due,
			Reason: "post not found on " + in.ForgePoll.Service +
				"; waiting to retry",
		}
	}
	return decideUnsent(in, true)
}

func decideUnsent(in PostInput, clearPending bool) PostDecision {
	if reason, stale := postStaleReason(in); stale {
		return PostDecision{
			Action: PostCancel, Reason: reason, ClearPending: clearPending,
		}
	}
	due := latestTime(in.NextPostAt, in.ForgeUntil)
	if !due.IsZero() && in.Now.Before(due) {
		reason := "waiting to retry posting review"
		if in.ForgeUntil.After(in.NextPostAt) {
			reason = "waiting for " + in.ForgePoll.Service + " rate limit"
		}
		return PostDecision{
			Action: PostWait, Reason: reason,
			ClearPending: clearPending, Due: due,
		}
	}
	if !in.ForgePoll.Current {
		return PostDecision{
			Action: PostWait, ClearPending: clearPending, Due: in.ForgeUntil,
			Reason: cmp.Or(in.ForgePoll.Failure,
				"waiting for current "+in.ForgePoll.Service+" poll"),
		}
	}
	if !in.HeadKnown || !in.CriteriaKnown {
		return PostDecision{
			Action: PostWait, ClearPending: clearPending,
			Reason: "waiting for current pull request input",
		}
	}
	return PostDecision{
		Action: PostSend, Reason: "ready to post review",
		ClearPending: clearPending,
	}
}

func postStaleReason(in PostInput) (string, bool) {
	if in.Ended {
		return cmp.Or(in.EndReason, "work has ended"), true
	}
	if in.HeadKnown && in.CurrentHead != in.Input.Head {
		return "head commit changed before posting", true
	}
	if in.CriteriaKnown && in.CurrentCriteria != in.Input.Detail {
		return "acceptance criteria changed before posting", true
	}
	return "", false
}

func findReceiptLink(
	reviews []forge.Review, marker, headSHA string,
) (string, bool) {
	for _, rev := range reviews {
		if !rev.Ours() || (headSHA != "" && rev.Commit() != headSHA) {
			continue
		}
		if got := assemblepullrequest.ExtractReceiptMarker(rev.Body()); got == marker {
			return rev.URL(), true
		}
	}
	return "", false
}

func latestTime(times ...time.Time) time.Time {
	var best time.Time
	for _, t := range times {
		if t.After(best) {
			best = t
		}
	}
	return best
}
