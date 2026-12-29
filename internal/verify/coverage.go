// The coverage part: it reads the coverage data that the tests already wrote,
// and hands it to internal/check with the base branch's settings.

package verify

import (
	"context"
	"fmt"
	"os"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/lang/golang"
	"github.com/spacelions/zhongkui/internal/report"
)

// coverage runs the coverage check on the data in the files that names lists,
// with cfg, the settings on base's latest commit. The module's name, which
// tells where the data's files are, comes from go.mod on that commit too. Its
// result has a report whether the check passes or not.
func (f Flow) coverage(
	ctx context.Context, base git.Branch, cfg config.Coverage, names []string,
) (Result, error) {
	gomod, err := f.repo.BaseFile(ctx, base, golang.ModFile)
	if err != nil {
		return Result{}, err
	}
	module, err := golang.ModulePath(gomod)
	if err != nil {
		return Result{}, fmt.Errorf("%s on %s: %w",
			golang.ModFile, base.Name, err)
	}
	files := make([]golang.CoverageFile, len(names))
	for i, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return Result{}, fmt.Errorf("cannot read coverage data: %w", err)
		}
		files[i] = golang.CoverageFile{Name: name, Data: data}
	}
	blocks, err := golang.CoverageBlocks(module, files)
	if err != nil {
		return Result{}, fmt.Errorf("cannot read coverage data: %w", err)
	}
	judged, err := check.Coverage(cfg, blocks)
	if err != nil {
		return Result{}, err
	}
	return Result{Report: report.Coverage(judged), Failed: judged.TooLow}, nil
}
