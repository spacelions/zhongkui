package pullrequest

import (
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
)

func basePostInput(t0 time.Time) PostInput {
	return PostInput{
		Now:    t0,
		Input:  assemblepullrequest.Input{Head: "head-1", Detail: "crit-1"},
		Marker: "marker-1",
		ForgePoll: assemblepullrequest.PollHealth{
			Service: "GitHub", Current: true,
		},
		ForgeAnswered:   t0,
		HeadKnown:       true,
		CurrentHead:     "head-1",
		CriteriaKnown:   true,
		CurrentCriteria: "crit-1",
		ReviewsComplete: true,
	}
}

func TestFormatReceiptBodyAndRetryTime(t *testing.T) {
	body := FormatReceiptBody("**Round 1 review (Gemini)**\r\n\n", "tok-99")
	want := "**Round 1 review (Gemini)**\n\n<!-- zk:review-receipt:tok-99 -->"
	if body != want {
		t.Fatalf("FormatReceiptBody = %q, want %q", body, want)
	}
	if got := assemblepullrequest.ExtractReceiptMarker(body); got != "tok-99" {
		t.Fatalf("ExtractReceiptMarker = %q, want tok-99", got)
	}

	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	if got := PostRetryTime(t0, time.Time{}, time.Time{}); !got.Equal(
		t0.Add(PostRetryDelay),
	) {
		t.Fatalf("default PostRetryTime = %v", got)
	}
	longer := t0.Add(15 * time.Minute)
	if got := PostRetryTime(t0, longer, t0.Add(10*time.Minute)); !got.Equal(
		longer,
	) {
		t.Fatalf("longer retryAt PostRetryTime = %v", got)
	}
	rateLimit := t0.Add(30 * time.Minute)
	if got := PostRetryTime(t0, longer, rateLimit); !got.Equal(rateLimit) {
		t.Fatalf("rateLimit PostRetryTime = %v", got)
	}
}

func TestDecidePostReconciliationAndPending(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	// Reconciles lost reply matching viewer, submitted state, head and marker,
	// ignoring non-viewer, pending state, wrong head, or wrong marker.
	in := basePostInput(t0)
	in.PostSentAt = t0.Add(-time.Minute)
	mustRev := func(in forge.ReviewInput) forge.Review {
		t.Helper()
		r, err := forge.NewReview(in)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	in.Reviews = []forge.Review{
		mustRev(forge.ReviewInput{
			StateText: "COMMENTED", Ours: false, Commit: "head-1",
			Body: FormatReceiptBody("text", "marker-1"), URL: "https://wrong/1",
		}),
		mustRev(forge.ReviewInput{
			StateText: "PENDING", Ours: false, Commit: "head-1",
			Body: FormatReceiptBody("text", "marker-1"), URL: "https://wrong/2",
		}),
		mustRev(forge.ReviewInput{
			StateText: "COMMENTED", Ours: true, Commit: "head-other",
			Body: FormatReceiptBody("text", "marker-1"), URL: "https://wrong/3",
		}),
		mustRev(forge.ReviewInput{
			StateText: "COMMENTED", Ours: true, Commit: "head-1",
			Body: FormatReceiptBody("text", "marker-other"),
			URL:  "https://wrong/4",
		}),
		mustRev(forge.ReviewInput{
			StateText: "COMMENTED", Ours: true, Commit: "head-1",
			Body: FormatReceiptBody("text", "marker-1"), URL: "https://ok/5",
		}),
	}
	got := DecidePost(in)
	if got.Action != PostComplete || got.Link != "https://ok/5" ||
		got.Reason != "reconciled review receipt from GitHub" {
		t.Fatalf("reconcile = %+v", got)
	}

	// Pending send waits when no fresh complete poll happened since send.
	pending := basePostInput(t0)
	pending.PostSentAt = t0
	pending.ForgeAnswered = t0.Add(-time.Second)
	pending.ForgeUntil = t0.Add(time.Minute)
	got = DecidePost(pending)
	if got.Action != PostWait || got.ClearPending ||
		!got.Due.Equal(pending.ForgeUntil) || got.Reason !=
		"waiting for fresh GitHub review list to confirm post" {
		t.Fatalf("unchecked pending = %+v", got)
	}

	// Pending send confirmed absent on stale input cancels and clears pending.
	pendingStale := basePostInput(t0)
	pendingStale.PostSentAt = t0.Add(-time.Minute)
	pendingStale.ForgeAnswered = t0
	pendingStale.Ended = true
	got = DecidePost(pendingStale)
	if got.Action != PostCancel || !got.ClearPending ||
		got.Reason != "work has ended" {
		t.Fatalf("stale pending = %+v", got)
	}

	// Pending send confirmed absent before 5m retry clears pending and waits.
	pendingWait := basePostInput(t0)
	pendingWait.PostSentAt = t0.Add(-time.Minute)
	pendingWait.ForgeAnswered = t0
	got = DecidePost(pendingWait)
	wantDue := pendingWait.PostSentAt.Add(PostRetryDelay)
	if got.Action != PostWait || !got.ClearPending || !got.Due.Equal(wantDue) ||
		got.Reason != "post not found on GitHub; waiting to retry" {
		t.Fatalf("pending retry wait = %+v, want due %v", got, wantDue)
	}

	// Pending send confirmed absent after 5m retry clears pending and sends.
	pendingSend := basePostInput(t0)
	pendingSend.PostSentAt = t0.Add(-PostRetryDelay)
	pendingSend.ForgeAnswered = t0
	got = DecidePost(pendingSend)
	if got.Action != PostSend || !got.ClearPending {
		t.Fatalf("pending ready to resend = %+v", got)
	}
}

func TestDecidePostUnsentStates(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	// Clean unsent post authorizes sending.
	ready := basePostInput(t0)
	if got := DecidePost(ready); got.Action != PostSend || got.ClearPending {
		t.Fatalf("ready unsent = %+v", got)
	}

	// Stale head, criteria, or ended pull request cancels unsent post.
	staleHead := basePostInput(t0)
	staleHead.CurrentHead = "head-2"
	if got := DecidePost(staleHead); got.Action != PostCancel ||
		got.Reason != "head commit changed before posting" {
		t.Fatalf("stale head = %+v", got)
	}
	staleCrit := basePostInput(t0)
	staleCrit.CurrentCriteria = "crit-2"
	if got := DecidePost(staleCrit); got.Action != PostCancel ||
		got.Reason != "acceptance criteria changed before posting" {
		t.Fatalf("stale criteria = %+v", got)
	}
	ended := basePostInput(t0)
	ended.Ended = true
	ended.EndReason = "pull request is merged"
	if got := DecidePost(ended); got.Action != PostCancel ||
		got.Reason != "pull request is merged" {
		t.Fatalf("ended = %+v", got)
	}

	// Retry backoff vs GitHub rate limit wait.
	retryWait := basePostInput(t0)
	retryWait.NextPostAt = t0.Add(PostRetryDelay)
	if got := DecidePost(retryWait); got.Action != PostWait ||
		got.Reason != "waiting to retry posting review" ||
		!got.Due.Equal(retryWait.NextPostAt) {
		t.Fatalf("retry wait = %+v", got)
	}
	rateWait := basePostInput(t0)
	rateWait.NextPostAt = t0.Add(PostRetryDelay)
	rateWait.ForgeUntil = t0.Add(15 * time.Minute)
	if got := DecidePost(rateWait); got.Action != PostWait ||
		got.Reason != "waiting for GitHub rate limit" ||
		!got.Due.Equal(rateWait.ForgeUntil) {
		t.Fatalf("rate wait = %+v", got)
	}

	// Stale GitHub poll waits with failure or default reason.
	stalePoll := basePostInput(t0)
	stalePoll.ForgePoll = assemblepullrequest.PollHealth{
		Service: "GitHub", Current: false,
	}
	if got := DecidePost(stalePoll); got.Action != PostWait ||
		got.Reason != "waiting for current GitHub poll" {
		t.Fatalf("stale poll = %+v", got)
	}

	// Unknown head or criteria holds sending.
	noHead := basePostInput(t0)
	noHead.HeadKnown = false
	if got := DecidePost(noHead); got.Action != PostWait ||
		got.Reason != "waiting for current pull request input" {
		t.Fatalf("unknown head = %+v", got)
	}
	noCrit := basePostInput(t0)
	noCrit.CriteriaKnown = false
	if got := DecidePost(noCrit); got.Action != PostWait ||
		got.Reason != "waiting for current pull request input" {
		t.Fatalf("unknown criteria = %+v", got)
	}
}
