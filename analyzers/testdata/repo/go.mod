module example.com/repo

go 1.27.5

require github.com/uptrace/bun v0.0.0

// The stand-in for the database library, so the test needs no network.
replace github.com/uptrace/bun => ./bun
