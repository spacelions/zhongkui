# Step 4: Push and CI

This document is for agents that change files in the repository, when they commit and push. What CI checks is in `docs/done.md`, "Hard checks in CI".

## Entry

The coding agent, or a fixing round, has committed its work and is ready to push.

## Work

### Before you push

- Before you push, run the tests and checks with `nix develop -c ...`. Do not push to let CI find your errors.

### Commits

Commit messages and pull request titles follow `<type>(<component>)[SPA-<number>]: title`.

- `<type>` is one of `feat`, `chore`, `build`, `fix`, `style`, `docs` or `refactor`.
- `<component>` is the module you changed. For a change outside the modules, it is the document or the area, such as `workflow`, `ci` or `nix`.
- `SPA-0` is only for work with no issue.

### Git hooks and conflicts

- When a git hook fails, fix what it found and push again; never skip it (see `AGENTS.md`, "Never do these").
- When the hook itself is broken, stop and ask the maintainer.
- When the branch conflicts with `main`, merge `main` into it.

## Done

CI passes every check, and the driver moves the work on to step 5. A failing protected-files check does not hold this up in two cases, as long as every other check passes: a code pull request whose only protected files are protected documents that it brought up to date (see `docs/workflow/README.md`, "Keeping documents current"), and a planned pull request that changes protected files.

## Going back

When CI fails, first tell whether the tests never started or really failed:

- A job whose tests ran and failed goes to fixing (see `docs/workflow/README.md`, "Fixing"), and the fix comes back through this step.
- A job that failed before its tests started, for example while setting up the environment or because GitHub had an outage, or a job that already passed on the same commit, is run again once, without an agent. If it fails again, a job whose tests never started goes to the maintainer, and a job whose tests ran and failed goes to fixing.

A failing protected-files check is never fixed by an agent:

- A code pull request that only brought protected documents up to date goes on to step 5.
- A code pull request that changed any other protected file, which was not planned, stops: the driver hands it to the maintainer as a clarification.
- Planned changes to protected files come in a pull request of their own. It goes on to step 5, and the maintainer admin-merges it.
