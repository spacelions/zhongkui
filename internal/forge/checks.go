package forge

// CheckOutcome is how a check that main requires stands on a pull request's
// latest commit, as the remote service reports it.
type CheckOutcome string

// The outcomes of a required check.
const (
	// CheckMissing: no run or status of it; CheckRunning: one is queued or
	// running.
	CheckMissing CheckOutcome = "missing"
	CheckRunning CheckOutcome = "running"
	// CheckPassed: the latest one passed; CheckFailed: it failed;
	// CheckFinished: it ended otherwise, as Text says.
	CheckPassed   CheckOutcome = "passed"
	CheckFailed   CheckOutcome = "failed"
	CheckFinished CheckOutcome = "finished"
	// CheckUnclear: no one of them is clearly the latest.
	CheckUnclear CheckOutcome = "unclear"
)

// RequiredCheck names one check that a repository's main branch requires.
type RequiredCheck struct {
	Name     string
	SourceID int64
}

// RequiredCheckOutcome is how one check that main requires stands.
type RequiredCheckOutcome struct {
	Name              string
	Outcome           CheckOutcome
	Text              string
	AllPassed         bool
	AllPassedOrFailed bool
}

// CheckResult is how a check on a commit ended, as zk writes it back.
type CheckResult struct {
	Name    string
	HeadSHA string
	Passed  bool
	Title   string
	Summary string
}
