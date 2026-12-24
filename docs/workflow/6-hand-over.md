# Hand over to the maintainer

You write the maintainer's page at the top of the pull request description, or bring it up to date when the pull request was handed over before.

## The page

What the maintainer approves, an issue, a tech spec or a pull request, is one short page at the top of the issue's or the pull request's description. The maintainer judges the work from this page alone, without reading the code or the comments. It is in plain English and has four parts:

- **Worth doing** on an issue's page: first a clear yes or no, then the problem the work solves, what happens without it, and whether something that exists already covers it. **Problem** on a tech spec's or a pull request's page: what is wrong or missing.
- **Consensus**: what the writer and the reviewer agreed: what will and will not be done, the important choices and why. A choice that overturns or changes an earlier decision of the maintainer is always said here.
- **Cost and risk**: what it costs, and what could go wrong, with how likely and how bad, in plain words.
- **Decisions for the maintainer**: each point that only the maintainer can decide, including anything the writer and the reviewer still disagree on, each with a recommendation; or "None".

A "Latest" line above the page says where the work is, what the maintainer has to do now, and how many review rounds there were with how many must-change items each. Below the page, folded away, come the details for agents. After every discussion, such as each review round or each answer from the maintainer, the writer rewrites the page and the "Latest" line so that they are current. Each thing is said once.

On a pull request's page, besides the four parts, kept short:

- the "Latest" line names the commit the page is about, marked "local output", because it was made on a local machine and not by CI; the review rounds and must-change items; "No tech spec" when the issue has no tech spec; and what the maintainer needs to do: a normal merge or an admin merge, and whether there is evidence to confirm after the merge;
- Consensus includes the important problems that the reviews found and fixed, and what was not changed, and why;
- Cost and risk includes what was not verified and, for every pull request except one that changes only protected documents, whether it made any line of a protected document untrue, and whether its edits to protected documents only bring lines up to date without changing a rule. The protected documents are `AGENTS.md` and the sheets in `docs/workflow/`;
- Decisions for the maintainer includes the review findings that were declined and the merge conflicts that were resolved;
- after the four parts, a list of the acceptance criteria, each with its actual evidence, such as a link to the test and its result;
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
