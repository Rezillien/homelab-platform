---
name: branch-workflow
description: >
  Git discipline for this repository. Never commit or push to main. Every
  unit of work gets its own topic branch off origin/main and a pull request
  as soon as its work is finished and checked, without waiting to be asked.
  The assistant never merges one. Use whenever making changes, pushing,
  opening a pull request or rebasing.
---

# Branches and pull requests

## The flow

1. `git fetch origin`, then a topic branch off `origin/main`, named for the
   change: `infinimap-gpu-budget`, `fix-agentview-log-cap`.
2. Small commits, each with a message that says why, not only what.
3. Run the checks for what you touched (see AGENTS.md, "Checks").
4. Push the branch and open a pull request as soon as the work is finished
   and checked. Say in it what changed, how it was verified, and anything
   the reviewer must do by hand.
5. A person reviews and merges. Never merge, never push to `main`, never
   force-push someone else's branch.

## Rules that are easy to break

- **Never put a token in a URL or an argument.** Arguments are visible to
  every process on the host. Pass credentials through the environment or a
  credential helper, and never list processes with their arguments while
  git runs.
- **Never skip the hooks** (`--no-verify`) and never change
  `core.hooksPath` away from `.githooks`: the pre-commit hook is the
  plaintext-secret check.
- **Never push every branch at once** (`--all`, `--mirror`).
- **One topic per branch.** A second change found on the way gets its own
  branch, or a note in the pull request.
- **Rebase your own branch** onto `origin/main` when it falls behind;
  `--force-with-lease` only on a branch only you push to.

## Finished means

- The checks pass locally for what changed, and in CI.
- The docs that describe the change are updated in the same branch.
- The pull request exists. A finished branch without one is not finished.
