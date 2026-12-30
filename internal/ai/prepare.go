// prepare.go holds Prepare, the front-door entry that tells the runner what
// program, flags, environment, and pre-run files start one AI step.

package ai

import "github.com/spacelions/zhongkui/internal/ai/internal/agy"

// Prepare validates a, locates the vendor's tool, and returns what to run in
// zk's words without writing to disk or starting any process. An unknown
// vendor fails with ErrVendor before anything runs.
func Prepare(a Assignment) (Program, error) {
	if err := checkVendor(a.Vendor); err != nil {
		return Program{}, err
	}
	got, err := agy.Program(agy.Assignment{
		Model:         a.Model,
		Instructions:  a.Instructions,
		RunDir:        a.RunDir,
		WorkDir:       a.WorkDir,
		Home:          a.Home,
		TmpDir:        a.TmpDir,
		ExtraPathDirs: a.ExtraPathDirs,
		Gate:          a.Gate,
		Form:          a.Form,
	})
	if err != nil {
		return Program{}, err
	}
	files := make([]File, len(got.Files))
	for i, f := range got.Files {
		files[i] = File{Path: f.Path, Data: f.Data, Executable: f.Executable}
	}
	return Program{
		Path:  got.Path,
		Args:  got.Args,
		Dir:   got.Dir,
		Env:   got.Env,
		Files: files,
	}, nil
}
