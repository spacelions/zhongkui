// The size limit settings of .zhongkui/config.toml, each named by what it
// limits: [pull_request] and [folder], and [product_code], the list of paths
// that both leave out. Each table is optional.

package config

import (
	"errors"
	"fmt"
	"slices"
)

// PullRequest is the [pull_request] table, the limit on one pull request.
// When [pull_request] is omitted, MaxAddedLines is 0 and the check does not
// run.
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
	pullRequest PullRequest
	folder      Folder
	product     ProductCode
}

// validateLimits validates the size limit tables of raw: [product_code],
// [pull_request] and [folder].
func validateLimits(raw rawConfig) (limits, error) {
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
	return limits{pullRequest: pull, folder: folder, product: product}, nil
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
