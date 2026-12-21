# Step 5: Hand-over

What the maintainer is shown when a pull request is handed over.

## Highlighted, not failed

The items below need judgment, so they never fail a check on their own. Each report lists its own items at the top, under "needs your eyes".

The CI verdict comment lists:

- files changed outside the modules that the issue expects to touch (the issue lists them);
- edits to existing end-to-end tests;
- new skips, sleeps and retries in tests, and deleted tests;
- new `//nolint` comments and similar suppressions, always with their reason;
- new dependencies;
- new or changed Go files that contain the text `DO NOT EDIT`. Every generated-code marker contains this text, and tools skip checks on a file with a marker (see `docs/rules/README.md`). Before merging, the maintainer confirms, for each file, that it really is generated or that it only mentions the text;
- acceptance criteria edited in Linear after the issue was picked.

The local acceptance report lists:

- acceptance findings that the fix agent declined;
- merge conflicts that were resolved.

Blocking a pull request on judgment calls would push agents to work around the checks. Highlighting these items keeps the maintainer's attention where it is needed.
