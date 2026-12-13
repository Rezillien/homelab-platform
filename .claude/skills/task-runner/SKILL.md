---
name: task-runner
description: >
  How to pick up, work and report on a task from the backlog: check its
  dependencies, settle open decisions, work on a branch, verify, and report
  what was done and what is left for a person. Use before starting any
  task, or when asked for "the next task".
---

# Working a task

## Before starting

1. **Read the whole task**, its acceptance criteria and what it depends on.
   A dependency that isn't done blocks the task: say so and stop.
2. **Find who applies it.** Anything that reaches production through git
   (code, charts, the Flux tree) the assistant can prepare. Anything
   applied by hand (router, hypervisor, cloud, DNS, cluster-scoped objects)
   the assistant writes as steps for a person, and doesn't run.
3. **Open decisions?** Run the `grill-me` interview first. Decisions go
   into the task, not just the chat.

## While working

- One branch per task (`branch-workflow`).
- Facts come from the code, the manifests and the docs; look them up
  rather than ask.
- Keep the task's status current, so anyone can see what's moving.

## Finishing

1. Verify for real: the checks, and where possible the running thing
   (a render, a test against a real API server, a request to a dev
   deployment). Say how it was verified.
2. Open the pull request (`branch-workflow`).
3. Report in the task:
   - what was done, with the pull request;
   - how it was verified, and what wasn't;
   - what a person still has to apply by hand, as numbered steps;
   - anything found on the way that deserves its own task.
