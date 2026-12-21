package report

import "strings"

// The names of the check runs that zk verdict posts. A ruleset requires a
// check run by its name.
const (
	// ProtectedFilesCheck is the check run on protected files.
	ProtectedFilesCheck = "protected files"
	// HardChecksCheck is the check run on every other hard check.
	HardChecksCheck = "hard checks"
)

// HardChecks is what the hard checks found in the results that CI's
// parallel jobs handed in, one part per file.
type HardChecks struct {
	// Parts holds how each part that the settings declare did, in the order
	// of config.Parts. It is empty when they declare none.
	Parts []PartCheck
	// Unreadable holds the files that hold no result zk can read.
	Unreadable []ResultFile
	// Repeated holds each part that the settings do not declare but whose
	// result more than one file holds.
	Repeated []Repeat
}

// PartCheck is how one part that the settings declare did. The part
// passed when none of the other fields is set.
type PartCheck struct {
	// Part names the part.
	Part string
	// Missing is set when no file holds the part's result.
	Missing bool
	// Files lists the files that hold the part's result when more than one
	// does. Their results are not judged.
	Files []string
	// NotRan lists the commands that the settings declare for the part and
	// that its result does not list as having run.
	NotRan []string
	// Failed lists the commands that the result lists as failed.
	Failed []string
	// Findings lists the lint findings in the result.
	Findings []Finding
}

// Repeat is a part whose result more than one file holds.
type Repeat struct {
	// Part names the part.
	Part string
	// Files lists the files.
	Files []string
}

// Passed reports whether the part passed: it has one result, every
// declared command ran, and nothing failed.
func (p PartCheck) Passed() bool {
	return !p.Missing && len(p.Files) == 0 && len(p.NotRan) == 0 &&
		len(p.Failed) == 0 && len(p.Findings) == 0
}

// Passed reports whether the hard checks passed: every declared part
// passed, and every file holds a result, no two of them for one part.
func (h HardChecks) Passed() bool {
	for _, p := range h.Parts {
		if !p.Passed() {
			return false
		}
	}
	return len(h.Unreadable) == 0 && len(h.Repeated) == 0
}

// NotVerified returns the hard checks that zk does not verify yet. They
// fail nothing: a check result that lists them can still be a success.
func NotVerified() []string {
	return []string{
		"coverage, which CI still checks in a step of its own",
		"an end-to-end test for every acceptance criterion",
		"a test that fails before a bug fix and passes after it",
	}
}

// HardChecksCheckRun returns the text of the hard-checks check result. Its
// summary gives each declared part a line of its own, in order, saying
// whether it passed; under a part that failed, it says why, and lists the
// files, commands or findings in code blocks, findings as the lint
// report writes them, in its order. Then it lists the files that hold no
// result, each with the reason, and each part that the settings do not
// declare but that has more than one result, with its files. Last come
// the checks not verified. The summary stays within GitHub's limit,
// however long the lists: they share the room that the rest leaves, in
// order, and each says how many of its items it could not list.
func HardChecksCheckRun(h HardChecks) CheckRun {
	var f fitted
	if len(h.Parts) == 0 {
		f.text("The base branch declares no commands.")
	}
	for _, p := range h.Parts {
		addPart(&f, p)
	}
	if len(h.Unreadable) > 0 {
		var items []string
		for _, r := range h.Unreadable {
			items = append(items, r.Path+": "+r.Problem)
		}
		f.list("These files hold no result that zk can read:", items)
	}
	for _, r := range h.Repeated {
		f.list(r.Part+", which the base branch does not declare, has a "+
			"result in more than one file:", r.Files)
	}
	f.text("Not verified yet:")
	f.text(bullets(NotVerified()))
	return CheckRun{Title: hardTitle(h), Summary: f.String(summaryLimit)}
}

// addPart adds to f the line that says how p did and, when it failed,
// why.
func addPart(f *fitted, p PartCheck) {
	if p.Passed() {
		f.text(p.Part + ": passed")
		return
	}
	f.text(p.Part + ": failed")
	if p.Missing {
		f.text("No result was handed in.")
	}
	if len(p.Files) > 0 {
		f.list("Its result is in more than one file:", p.Files)
	}
	if len(p.NotRan) > 0 {
		f.list("These declared commands did not run:", p.NotRan)
	}
	if len(p.Failed) > 0 {
		f.list("These commands failed:", p.Failed)
	}
	if len(p.Findings) > 0 {
		var items []string
		for _, finding := range sorted(p.Findings) {
			items = append(items, findingText(finding))
		}
		f.list("Lint found these problems:", items)
	}
}

// hardTitle returns the title of the hard-checks check result.
func hardTitle(h HardChecks) string {
	switch {
	case !h.Passed():
		return "Hard checks failed"
	case len(h.Parts) == 0:
		return "No commands declared"
	default:
		return "Hard checks passed"
	}
}

// bullets returns items as a Markdown list.
func bullets(items []string) string {
	return "- " + strings.Join(items, "\n- ")
}
