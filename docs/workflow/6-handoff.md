# Step 6: Hand-over

What the maintainer is shown when a pull request is handed over.

## Entry

Step 5 is done. A documentation-only pull request that changes no protected file skips the page check: the driver moves it to Code Awaiting Approval once CI passes, and "Done" and "Going back" below still apply to it. A planned pull request that got the protected-document review enters here too.

## Work

The writer brings the page at the top of the pull request description up to date (see `docs/workflow/README.md`, "The maintainer's page"), and the driver links the pull request from the Linear issue. The page is the acceptance report that `docs/done.md`, "Ready for review", asks for. Besides its four parts, kept short:

- the "Latest" line names the commit the page is about, marked "local output", because it was made on a local machine and not by CI; the review rounds and must-change items; "No tech spec" when the issue skipped step 2; and what the maintainer needs to do: a normal merge or an admin merge, and whether there is evidence to confirm after the merge;
- Consensus includes the important problems that the reviews found and fixed, and what was not changed, and why;
- Cost and risk includes what was not verified (see `docs/done.md`, "Not verified") and, for every pull request other than a planned protected-document pull request, whether it made any statement in a protected document out of date, and whether its edits to protected documents only bring statements up to date without changing a rule;
- Decisions for the maintainer includes the items that "Highlighted, not failed" below lists, such as declined findings and resolved conflicts;
- the folded details below the page say which agents ran, with each one's vendor and model, and which reviews were skipped and why, such as the feature reviewer's scan matching no rule.

Before saving the page, the writer scans it for secrets.

Then comes the page check (see `docs/workflow/README.md`, "The maintainer's page"): the checking session reads the page, the discussion and the pull request's current state, and posts one new comment on the pull request that names the commit it checked. Once the check is done, the driver moves the Linear issue to Code Awaiting Approval.

## Done

The maintainer merges the pull request, with a normal merge or an admin merge, and Linear's GitHub automation moves the issue to Done. For a change that only GitHub can run or enforce, the work is done once the maintainer confirms the evidence (see `docs/done.md`, "Evidence").

## Going back

When the maintainer comments instead of merging, the comments are handled like review items (see `docs/workflow/README.md`, "Handling review comments"): the driver moves the issue back to Code In Progress, the work goes back to fixing, and then through steps 4, 5 and 6 again.

## Highlighted, not failed

The items below need judgment, so they never fail a check on their own. The CI verdict comment lists its items at its top, and the page lists its own under "Decisions for the maintainer".

The CI verdict comment lists:

- files changed outside the modules that the approved tech spec lists (not compared when the issue skipped step 2);
- edits to existing end-to-end tests;
- new skips, sleeps and retries in tests, and deleted tests;
- new `//nolint` comments and similar suppressions, always with their reason;
- new dependencies;
- new or changed Go files that contain the text `DO NOT EDIT`. Every generated-code marker contains this text, and tools skip checks on a file with a marker (see `docs/rules/README.md`). Before merging, the maintainer confirms, for each file, that it really is generated or that it only mentions the text;
- acceptance criteria edited in Linear after the issue was picked. Edits to the tech spec section, the maintainer's page and the "Latest" line do not count.

The local acceptance report lists:

- acceptance findings that the fix agent declined;
- merge conflicts that were resolved.

Blocking a pull request on judgment calls would push agents to work around the checks. Highlighting these items keeps the maintainer's attention where it is needed.
