// Package following is zk's one place for what zk follows: each repository
// on the forge that zk dashboard add made zk follow, with its projects of the
// tracker. It changes what is followed, and tells what is followed now.
//
// Behind it, internal/following/internal/storage is its one room, which
// keeps what is followed through the store. In front of it, zk sees only the
// pieces, each in a command_ or query_ file, and the types of this file.
// Only the pieces' constructors take the store, which they hand to storage;
// cmd/zk hands each piece only to the part that needs it.
package following

// Followed is a repository that zk follows, with one project of the tracker.
type Followed struct {
	Repository string
	// Project is the tracker's ID of the project, and Name its name.
	Project string
	Name    string
}

// Following is all that zk follows, in the order of the repositories, or nil
// when it follows nothing.
type Following []Followed
