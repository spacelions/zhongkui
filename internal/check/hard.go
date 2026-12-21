package check

import (
	"slices"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/report"
)

// Hard is the hard-checks check, on the results that CI's parallel jobs
// handed in, one file per part. cmds are the commands that the base
// branch's settings declare: only they decide which parts it judges.
//
// A file that holds no result fails, whatever part it was meant for. So
// does a part whose result more than one file holds, declared or not. A
// declared part fails when no file holds its result, when one of its
// declared commands is not among those its result lists as having run,
// as often as declared, or when its result lists a failed command or a
// lint finding. Without a baseline, any finding fails. A part that the
// settings do not declare is not judged, whatever its one result holds.
func Hard(cmds config.Commands, files []report.ResultFile) report.HardChecks {
	var h report.HardChecks
	byPart := map[string][]report.ResultFile{}
	for _, f := range files {
		if f.Problem != "" {
			h.Unreadable = append(h.Unreadable, f)
			continue
		}
		byPart[f.Result.Part] = append(byPart[f.Result.Part], f)
	}
	for _, part := range config.Parts() {
		declared, results := cmds.Declared(part), byPart[part]
		switch {
		case len(declared) > 0:
			h.Parts = append(h.Parts, judgePart(part, declared, results))
		case len(results) > 1:
			h.Repeated = append(h.Repeated,
				report.Repeat{Part: part, Files: paths(results)})
		}
	}
	return h
}

// judgePart returns how part did, given declared, the commands that the
// settings declare for it, and results, the files that hold its result.
func judgePart(
	part string, declared []string, results []report.ResultFile,
) report.PartCheck {
	switch len(results) {
	case 0:
		return report.PartCheck{Part: part, Missing: true}
	case 1:
		r := results[0].Result
		return report.PartCheck{
			Part:     part,
			NotRan:   notRan(declared, r.Ran),
			Failed:   r.Failed,
			Findings: r.Findings,
		}
	}
	return report.PartCheck{Part: part, Files: paths(results)}
}

// notRan returns the commands in declared that ran does not list, in the
// order declared. Each command in ran counts once, so a command declared
// twice must have run twice.
func notRan(declared, ran []string) []string {
	left := slices.Clone(ran)
	var missing []string
	for _, line := range declared {
		if i := slices.Index(left, line); i >= 0 {
			left = slices.Delete(left, i, i+1)
			continue
		}
		missing = append(missing, line)
	}
	return missing
}

// paths returns the path of each of files, in the order given.
func paths(files []report.ResultFile) []string {
	var list []string
	for _, f := range files {
		list = append(list, f.Path)
	}
	return list
}
