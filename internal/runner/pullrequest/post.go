// post.go holds the publication rules for finished pull request reviews:
// reconciles lost replies from complete GitHub review lists by hidden receipt
// marker, cancels stale unsent posts, respects GitHub rate-limit waits and
// schedules five-minute retries.

package pullrequest

import (
	"cmp"
	"slices"
	"strings"
	"time"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
)

// PostRetryDelay is the minimum wait before retrying review delivery.
const PostRetryDelay = 5 * time.Minute

const receiptTagSuffix = "-->"

var submittedReviewStates = []string{
	"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED",
}

// PostAction is the pure publication decision for one posting run.
type PostAction string

const (
	// PostWait holds delivery until a fresh GitHub review list, retry time or
	// GitHub wait deadline arrives.
	PostWait PostAction = "wait"
	// PostSend authorizes one GitHub review creation call with the recorded
	// commit SHA, validated text and unique final hidden marker.
	PostSend PostAction = "send"
	// PostComplete confirms delivery from a fresh complete GitHub review list.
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
	GitHubUntil     time.Time
	GitHubLook      assemblepullrequest.LookHealth
	GitHubAnswered  time.Time
	Ended           bool
	EndReason       string
	HeadKnown       bool
	CurrentHead     string
	CriteriaKnown   bool
	CurrentCriteria string
	ReviewsComplete bool
	Reviews         []assemblepullrequest.SubmittedReview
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
// after now, or later when retryAt or githubUntil asks to wait longer.
func PostRetryTime(now, retryAt, githubUntil time.Time) time.Time {
	return latestTime(now.Add(PostRetryDelay), retryAt, githubUntil)
}

// DecidePost reconciles lost replies against fresh complete GitHub review
// lists, cancels unsent posts when work ends or inputs change, keeps sent but
// unconfirmed posts pending until checked, respects GitHub's shared wait, and
// authorizes one send when preconditions hold.
func DecidePost(in PostInput) PostDecision {
	if in.ReviewsComplete && in.Marker != "" {
		if link, ok := findReceiptLink(
			in.Reviews, in.Marker, in.Input.Head,
		); ok {
			return PostDecision{
				Action: PostComplete, Link: link,
				Reason: "reconciled review receipt from GitHub",
			}
		}
	}
	if !in.PostSentAt.IsZero() {
		return decidePendingSend(in)
	}
	return decideUnsent(in, false)
}

func decidePendingSend(in PostInput) PostDecision {
	checked := in.GitHubLook.Current && in.ReviewsComplete &&
		!in.GitHubAnswered.Before(in.PostSentAt)
	if !checked {
		return PostDecision{
			Action: PostWait,
			Reason: "waiting for fresh GitHub review list to confirm post",
			Due:    in.GitHubUntil,
		}
	}
	if reason, stale := postStaleReason(in); stale {
		return PostDecision{
			Action: PostCancel, Reason: reason, ClearPending: true,
		}
	}
	due := latestTime(
		in.PostSentAt.Add(PostRetryDelay), in.NextPostAt, in.GitHubUntil,
	)
	if in.Now.Before(due) {
		return PostDecision{
			Action: PostWait, ClearPending: true, Due: due,
			Reason: "post not found on GitHub; waiting to retry",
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
	due := latestTime(in.NextPostAt, in.GitHubUntil)
	if !due.IsZero() && in.Now.Before(due) {
		reason := "waiting to retry posting review"
		if in.GitHubUntil.After(in.NextPostAt) {
			reason = "waiting for GitHub rate limit"
		}
		return PostDecision{
			Action: PostWait, Reason: reason,
			ClearPending: clearPending, Due: due,
		}
	}
	if !in.GitHubLook.Current {
		return PostDecision{
			Action: PostWait, ClearPending: clearPending, Due: in.GitHubUntil,
			Reason: cmp.Or(in.GitHubLook.Failure,
				"waiting for current GitHub poll"),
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
	reviews []assemblepullrequest.SubmittedReview, marker, headSHA string,
) (string, bool) {
	for _, rev := range reviews {
		if !rev.ViewerDidAuthor ||
			!slices.Contains(
				submittedReviewStates, strings.ToUpper(rev.State),
			) {
			continue
		}
		if headSHA != "" && rev.CommitOID != headSHA {
			continue
		}
		if got := assemblepullrequest.ExtractReceiptMarker(rev.Body); got == marker {
			return rev.URL, true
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
