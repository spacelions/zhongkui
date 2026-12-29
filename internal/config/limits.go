// The size limit settings of .zhongkui/config.toml, each named by what it
// limits: [pull_request] and [folder], and [product_code], the list of paths
// that both leave out. The old [size] table still stands for [pull_request]
// and [product_code], in a file that has none of the three.

package config

import (
	"errors"
	"fmt"
	"slices"
)

// PullRequest is the [pull_request] table, the limit on one pull request.
type PullRequest struct {
	// MaxAddedLines is the most lines of product code it may add.
	MaxAddedLines int `toml:"max_added_lines"`
}

// Folder is the [folder] table, the limit on each folder. When [folder] is
// omitted, MaxProductFiles is 0 and the check does not run.
type Folder struct {
	// MaxProductFiles is the most files of product code one folder may hold.
	MaxProductFiles int `toml:"max_product_files"`
}

// ProductCode is the [product_code] table: what is not product code.
type ProductCode struct {
	// Exclude lists the path patterns that both limits leave out.
	Exclude []string `toml:"exclude"`
}

// limits are the size limit settings, as Config holds them.
type limits struct {
	size    Size
	folder  Folder
	product ProductCode
}

// validateLimits validates the size limit tables of raw: [pull_request],
// [folder] and [product_code], or else [size], never both kinds. Either way,
// size holds the limit on a pull request and what it leaves out.
func validateLimits(raw rawConfig) (limits, error) {
	if raw.PullRequest == nil && raw.Folder == nil && raw.ProductCode == nil {
		size, err := validateSize(raw.Size)
		return limits{size: size}, err
	}
	if raw.Size != nil {
		return limits{}, errors.New("[size] cannot be set together with " +
			"[pull_request], [folder] or [product_code]")
	}
	product, err := validateProductCode(raw.ProductCode)
	if err != nil {
		return limits{}, err
	}
	pull, err := validatePullRequest(raw.PullRequest)
	if err != nil {
		return limits{}, err
	}
	folder, err := validateFolder(raw.Folder)
	if err != nil {
		return limits{}, err
	}
	return limits{
		size:    Size{MaxAddedLines: pull.MaxAddedLines, Exclude: product.Exclude},
		folder:  folder,
		product: product,
	}, nil
}

func validateProductCode(r *ProductCode) (ProductCode, error) {
	if r == nil {
		return ProductCode{}, nil
	}
	if i := slices.IndexFunc(r.Exclude, invalidPattern); i >= 0 {
		return ProductCode{}, fmt.Errorf(
			"product_code.exclude has malformed pattern %q", r.Exclude[i],
		)
	}
	return *r, nil
}

func validatePullRequest(r *PullRequest) (PullRequest, error) {
	if r == nil {
		return PullRequest{}, nil
	}
	if r.MaxAddedLines < 1 {
		return PullRequest{},
			errors.New("pull_request.max_added_lines must be at least 1")
	}
	return *r, nil
}

func validateFolder(r *Folder) (Folder, error) {
	if r == nil {
		return Folder{}, nil
	}
	if r.MaxProductFiles < 1 {
		return Folder{}, errors.New("folder.max_product_files must be at least 1")
	}
	return *r, nil
}
