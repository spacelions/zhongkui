// Folder limit check report formatting: lists each folder over the limit
// with its count of files.

package report

import (
	"strconv"
	"strings"
)

// Folder is a folder and how many files of product code it holds.
type Folder struct {
	Path  string
	Files int
}

// FolderReport is the outcome of the folder limit check.
type FolderReport struct {
	Limit int
	// Over lists the folders that hold more than Limit files.
	Over []Folder
}

// Folders returns the folder limit check's report on a limit that folders
// exceed. Its first line gives the limit, followed by every folder over it,
// in the order given and indented by two spaces, and a closing instruction.
func Folders(r FolderReport) string {
	var b strings.Builder
	b.WriteString("folders over the product file limit (limit " +
		strconv.Itoa(r.Limit) + "):\n")
	for _, f := range r.Over {
		b.WriteString("  " + f.Path + ": " + strconv.Itoa(f.Files) + " files\n")
	}
	b.WriteString("split each folder by what its parts belong to.\n")
	return b.String()
}
