# Step 6: Hand-over

What the maintainer is shown when a pull request is handed over.

## Entry

Step 5 is done. A documentation-only pull request that changes no protected file skips the summary and its check: the driver moves it to Code Awaiting Approval once CI passes, and "Done" and "Going back" below still apply to it. A planned pull request that got the protected-document review enters with that review's summary, which follows this step: the parts below that apply, and the summary check.

## Work

The writer posts the summary as one comment on the pull request, opening with who wrote it, once in Chinese and once in English, and the driver links it from the Linear issue. Each time the work comes back to this step, the writer updates that comment instead of posting a new one. This comment is the acceptance report that `docs/done.md`, "Ready for review", asks for. It says:

- which commit it is about, marked "local output", because it was made on a local machine and not by CI;
- what the pull request does;
- the important problems that the reviews found and that were fixed;
- how many review rounds there were, and how many must-change items each round had;
- "免技术方案" ("no tech spec") when the issue skipped step 2;
- what was not changed, and why;
- "needs your eyes": the items that "Highlighted, not failed" below lists, such as declined findings and resolved conflicts;
- what was not verified (see `docs/done.md`, "Not verified");
- for every pull request other than a planned protected-document pull request, whether it made any statement in a protected document out of date, and, when it edited protected documents, whether those edits only bring statements up to date without changing a rule (see `docs/done.md`, "Ready for review");
- what the maintainer needs to decide, each with a recommendation;
- what the maintainer needs to do: a normal merge or an admin merge, and whether there is evidence to confirm after the merge;
- which agents ran, with each one's vendor and model, and which reviews were skipped and why, such as the feature reviewer's scan matching no rule.

Before posting, the writer scans the summary for secrets.

Then comes the summary check (see `docs/workflow/README.md`, "Summaries"). A GitHub comment cannot have replies under it, so the checking session reads the summary, the whole discussion and the pull request's current state (its latest commit, the files it changed and its checks), and posts a new comment on the pull request that names the commit it checked and links the summary. Once the check is done, the driver moves the Linear issue to Code Awaiting Approval.

The pull request description stays short and current (see `docs/workflow/README.md`, "The description is the short current version"): the summary lives in its comment, and the description keeps the "Latest" line and what is still true in the handoff note.

## Done

The maintainer merges the pull request, with a normal merge or an admin merge. For a change that only GitHub can run or enforce, the work is done once the maintainer confirms the evidence (see `docs/done.md`, "Evidence").

## Going back

When the maintainer comments instead of merging, the comments are handled like review items (see `docs/workflow/README.md`, "Handling review comments"): the driver moves the issue back to Code In Progress, the work goes back to fixing, and then through steps 4, 5 and 6 again. After the merge, Linear's GitHub automation moves the issue to Done.

## Highlighted, not failed

The items below need judgment, so they never fail a check on their own. Each report lists its own items at the top, under "needs your eyes".

The CI verdict comment lists:

- files changed outside the modules that the approved tech spec lists (not compared when the issue skipped step 2);
- edits to existing end-to-end tests;
- new skips, sleeps and retries in tests, and deleted tests;
- new `//nolint` comments and similar suppressions, always with their reason;
- new dependencies;
- new or changed Go files that contain the text `DO NOT EDIT`. Every generated-code marker contains this text, and tools skip checks on a file with a marker (see `docs/rules/README.md`). Before merging, the maintainer confirms, for each file, that it really is generated or that it only mentions the text;
- acceptance criteria edited in Linear after the issue was picked. Edits to the tech spec section and to the "Latest" line do not count.

The local acceptance report lists:

- acceptance findings that the fix agent declined;
- merge conflicts that were resolved.

Blocking a pull request on judgment calls would push agents to work around the checks. Highlighting these items keeps the maintainer's attention where it is needed.
