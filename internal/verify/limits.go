// The limits on the size of a pull request and of each folder. The flow
// gathers what a limit counts only when that limit's part runs and the base
// branch sets it, and internal/check judges what was gathered.

package verify

import (
	"context"
	"fmt"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/report"
)

// linesFrom returns the SHA of the commit that the pull request line check
// counts added lines from: base's, when name is base's own, or else the commit
// of the branch or commit that name stands for.
func (f Flow) linesFrom(
	ctx context.Context, base git.Branch, name string,
) (string, error) {
	if name == base.Name {
		return base.SHA, nil
	}
	sha, found, err := f.repo.BranchOrCommit(ctx, name)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("lines base %q not found", name)
	}
	return sha, nil
}

// pullRequestLines runs the pull request line check when part is "" or
// pull-request-lines and the settings set a limit. It counts from where the
// current commit forked from the commit from, but the files that product
// leaves out, with the git attributes of base's latest commit. Other
// single-part runs skip it so they need no merge-base.
func (f Flow) pullRequestLines(
	ctx context.Context, base git.Branch, from, part string,
	cfg config.PullRequest, product config.ProductCode,
) (report.LinesReport, error) {
	if (part != "" && part != linesPart) || cfg.MaxAddedLines <= 0 {
		return report.LinesReport{}, nil
	}
	stats, err := f.repo.DiffStats(ctx, base.SHA, from, "HEAD", product.Exclude)
	if err != nil {
		return report.LinesReport{}, err
	}
	files := make([]report.LinesFile, len(stats))
	for i, s := range stats {
		files[i] = report.LinesFile{Path: s.Path, Added: s.Added}
	}
	return check.PullRequestLines(cfg.MaxAddedLines, files), nil
}

// folders runs the folder limit check when part is "" or folder-files and
// the settings set a limit. It counts the files of the current commit, but
// the ones that product leaves out, so it needs no merge-base.
func (f Flow) folders(
	ctx context.Context, part string, cfg config.Folder,
	product config.ProductCode,
) (report.FolderReport, error) {
	if (part != "" && part != foldersPart) || cfg.MaxProductFiles <= 0 {
		return report.FolderReport{}, nil
	}
	paths, err := f.repo.Files(ctx, "HEAD", product.Exclude)
	if err != nil {
		return report.FolderReport{}, err
	}
	return check.FolderFiles(cfg.MaxProductFiles, paths), nil
}
