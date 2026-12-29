# Hand over to the maintainer

You write the maintainer's page at the top of the pull request description, or bring it up to date when the pull request was handed over before.

## The page

[Include: the maintainer's page](shared/the-maintainers-page.md)

A pull request's page is a compact card:

- the "Latest" line names the commit the page is about, marked "local output", because it was made on a local machine and not by CI; the review rounds and must-change items; "No tech spec" when the issue has no tech spec; and what the maintainer needs to do: a normal merge or an admin merge, and whether there is evidence to confirm after the merge;
- for an `[SPA-0]` pull request that the maintainer asked for directly, the maintainer's own words come right below the "Latest" line, quoted exactly, so that the maintainer sees the request they approved without opening the comments or the chat;
- "What you type and see" and "What it goes through" show the code as it was built, the second as a compact bullet list or a short file table of what changed, with no flowchart;
- the exceptions include the important problems that the reviews found and fixed, what was not changed and why, what was not verified, and, for every pull request except one that changes only protected documents, whether it made any line of a protected document untrue, and whether its edits to protected documents only bring lines up to date without changing a rule. The protected documents are `AGENTS.md` and the sheets in `docs/workflow/`;
- Decisions for the maintainer includes the review findings that were declined and the merge conflicts that were resolved;
- after the parts, a list of the acceptance criteria, each with a link to its actual evidence, such as the test and its result;
- the folded details below the page say which agents ran, with each one's vendor and model, and which reviews were skipped and why, such as the feature reviewer's scan matching no rule.

When the writer rewrites a pull request's description, it keeps what is still true in the handoff note: the trade-offs, the approaches tried and given up, the pitfalls, and the local deviations from the tech spec.

Before saving the page, scan it for secrets.

## The walk-through video

Where someone clicks or types their way through the change, such as a web page, an app or an interactive screen in the terminal, a short walk-through video comes with the page:

- it runs the program built from the pull request's latest commit;
- it shows each acceptance criterion in turn;
- it is recorded with VHS, from the flake's `record` shell;
- it is attached to the pull request in a comment.

The video is not evidence; the tests are. It shows no secrets or personal data.
